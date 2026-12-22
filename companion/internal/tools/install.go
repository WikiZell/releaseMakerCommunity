package tools

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/ulikunitz/xz"
)

//go:embed manifest.json
var manifestJSON []byte

// File is one program taken out of an archive.
type File struct {
	Match    string `json:"match"`              // path.Match pattern on the member, "/" separated
	As       string `json:"as,omitempty"`       // name in the tools folder; "" keeps the member's name
	Optional bool   `json:"optional,omitempty"` // e.g. a DLL some builds ship and others do not
}

// Package is one archive to download for some platforms.
type Package struct {
	ID        string   `json:"id"`
	Tools     []string `json:"tools"`
	Platforms []string `json:"platforms"` // GOOS/GOARCH
	Version   string   `json:"version"`
	URL       string   `json:"url"`
	SHA256    string   `json:"sha256"`
	Size      int64    `json:"size"`
	Format    string   `json:"format"` // zip | tar.xz | tar.gz | dmg
	Files     []File   `json:"files"`
	License   string   `json:"license"`
}

// Manifest lists the pinned builds.
type Manifest struct {
	Packages []Package `json:"packages"`
}

// LoadManifest returns the manifest built into this companion.
func LoadManifest() (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(manifestJSON, &m); err != nil {
		return nil, fmt.Errorf("tools manifest: %w", err)
	}
	return &m, nil
}

// Platform is GOOS/GOARCH of this build.
func Platform() string { return runtime.GOOS + "/" + runtime.GOARCH }

// ForPlatform returns the packages that apply to platform.
func (m *Manifest) ForPlatform(platform string) []Package {
	var out []Package
	for _, p := range m.Packages {
		for _, want := range p.Platforms {
			if want == platform {
				out = append(out, p)
				break
			}
		}
	}
	return out
}

// Progress is reported while installing.
type Progress func(pkg Package, done, total int64)

// HTTPClient is replaceable in tests.
var HTTPClient = &http.Client{Timeout: 30 * time.Minute}

// ErrNotPinned means this build has no checksum for a package, so nothing is downloaded.
var ErrNotPinned = errors.New("no pinned checksum for this download")

// Install downloads, verifies and extracts every package for this platform into dir.
// Packages whose files are all present already are skipped unless force is set.
func Install(ctx context.Context, m *Manifest, platform, dir string, force bool, progress Progress) ([]string, error) {
	pkgs := m.ForPlatform(platform)
	if len(pkgs) == 0 {
		return nil, fmt.Errorf("no downloadable tools for %s: install ffmpeg and MediaInfo with your package manager", platform)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	var installed []string
	for _, pkg := range pkgs {
		if !force && allPresent(dir, pkg) {
			continue
		}
		if err := installPackage(ctx, pkg, dir, progress); err != nil {
			return installed, fmt.Errorf("%s: %w", pkg.ID, err)
		}
		installed = append(installed, pkg.ID)
	}
	return installed, nil
}

func allPresent(dir string, pkg Package) bool {
	for _, f := range pkg.Files {
		if f.Optional || f.As == "" {
			continue
		}
		if !isFile(filepath.Join(dir, f.As)) {
			return false
		}
	}
	return true
}

func installPackage(ctx context.Context, pkg Package, dir string, progress Progress) error {
	if len(pkg.SHA256) != 64 {
		return ErrNotPinned
	}
	if !strings.HasPrefix(pkg.URL, "https://") {
		return fmt.Errorf("refusing a non-https download: %s", pkg.URL)
	}
	tmp, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return err
	}
	defer func() {
		tmp.Close()
		os.Remove(tmp.Name())
	}()
	if err := download(ctx, pkg, tmp, progress); err != nil {
		return err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return extract(pkg, tmp, dir)
}

func download(ctx context.Context, pkg Package, out *os.File, progress Progress) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pkg.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "rmc-companion")
	resp, err := HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed: HTTP %d (the pinned build may have been removed; update the companion)", resp.StatusCode)
	}
	limit := pkg.Size + 1
	if pkg.Size <= 0 {
		limit = 1 << 30
	}
	hash := sha256.New()
	var done int64
	buf := make([]byte, 256*1024)
	body := io.LimitReader(resp.Body, limit)
	for {
		n, rerr := body.Read(buf)
		if n > 0 {
			if _, err := out.Write(buf[:n]); err != nil {
				return err
			}
			hash.Write(buf[:n])
			done += int64(n)
			if progress != nil {
				progress(pkg, done, pkg.Size)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if pkg.Size > 0 && done != pkg.Size {
		return fmt.Errorf("download has %d bytes, expected %d", done, pkg.Size)
	}
	if got := hex.EncodeToString(hash.Sum(nil)); !strings.EqualFold(got, pkg.SHA256) {
		return fmt.Errorf("checksum mismatch (got %s): download rejected", got)
	}
	return nil
}

// target returns the "as" name for an archive member, or "".
func target(pkg Package, member string) string {
	member = strings.TrimPrefix(path.Clean(strings.ReplaceAll(member, "\\", "/")), "./")
	for _, f := range pkg.Files {
		if ok, _ := path.Match(f.Match, member); ok {
			if f.As == "" {
				return path.Base(member)
			}
			return f.As
		}
	}
	return ""
}

func writeTool(dir, name string, r io.Reader) error {
	if name != filepath.Base(name) || name == "." || name == ".." {
		return fmt.Errorf("bad target name %q", name)
	}
	dst := filepath.Join(dir, name)
	tmp := dst + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, io.LimitReader(r, 1<<30)); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func extract(pkg Package, f *os.File, dir string) error {
	found := map[string]bool{}
	var err error
	switch pkg.Format {
	case "zip":
		err = extractZip(pkg, f, dir, found)
	case "tar.xz", "tar.gz":
		err = extractTar(pkg, f, dir, found)
	case "dmg":
		err = extractDmg(pkg, f, dir, found)
	default:
		err = fmt.Errorf("unknown archive format %q", pkg.Format)
	}
	if err != nil {
		return err
	}
	for _, want := range pkg.Files {
		if want.Optional || want.As == "" {
			continue
		}
		if !found[want.As] {
			return fmt.Errorf("%s not found in the archive", want.As)
		}
	}
	return nil
}

func extractZip(pkg Package, f *os.File, dir string, found map[string]bool) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	zr, err := zip.NewReader(f, info.Size())
	if err != nil {
		return err
	}
	for _, zf := range zr.File {
		name := target(pkg, zf.Name)
		if name == "" || zf.FileInfo().IsDir() {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		err = writeTool(dir, name, rc)
		rc.Close()
		if err != nil {
			return err
		}
		found[name] = true
	}
	return nil
}

func extractTar(pkg Package, f *os.File, dir string, found map[string]bool) error {
	var r io.Reader
	if pkg.Format == "tar.xz" {
		xr, err := xz.NewReader(f)
		if err != nil {
			return err
		}
		r = xr
	} else {
		gr, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		defer gr.Close()
		r = gr
	}
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if name := target(pkg, hdr.Name); name != "" {
			if err := writeTool(dir, name, tr); err != nil {
				return err
			}
			found[name] = true
		}
	}
}

// extractDmg mounts a macOS disk image read-only with hdiutil and copies the tools out.
func extractDmg(pkg Package, f *os.File, dir string, found map[string]bool) error {
	if runtime.GOOS != "darwin" {
		return errors.New("disk images can only be opened on macOS")
	}
	mount, err := os.MkdirTemp("", "rmc-dmg-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(mount)
	if out, err := exec.Command("hdiutil", "attach", "-nobrowse", "-readonly", "-noautoopen",
		"-mountpoint", mount, f.Name()).CombinedOutput(); err != nil {
		return fmt.Errorf("hdiutil attach: %v: %s", err, strings.TrimSpace(string(out)))
	}
	defer exec.Command("hdiutil", "detach", mount, "-force").Run() //nolint:errcheck
	return filepath.WalkDir(mount, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		rel, _ := filepath.Rel(mount, p)
		name := target(pkg, filepath.ToSlash(rel))
		if name == "" {
			return nil
		}
		src, err := os.Open(p)
		if err != nil {
			return err
		}
		defer src.Close()
		if err := writeTool(dir, name, src); err != nil {
			return err
		}
		found[name] = true
		return nil
	})
}
