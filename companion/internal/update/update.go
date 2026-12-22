// Package update replaces the companion with a newer release from GitHub.
//
// A release carries, next to the archives, SHA256SUMS and SHA256SUMS.sig: an Ed25519
// signature of SHA256SUMS made with the project's release key. The public half of that key
// is built into the companion, so an update is installed only if the project signed it,
// whatever the server or the network says. The companion never installs an older version.
package update

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"releasemakercommunity/companion/internal/version"
)

// Repository the releases come from. Not configurable: the server cannot point the companion
// elsewhere.
const Repository = "WikiZell/releaseMakerCommunity"

// PublicKey verifies SHA256SUMS.sig (base64 of a 32-byte Ed25519 public key).
const PublicKey = "dCbqqmtPO3j+A7M5OhsaKWLe+z5FwpigcWmdOJ+SOo4="

const (
	maxArchive = 256 << 20
	maxSmall   = 1 << 20
)

// Overridable in tests. RMC_COMPANION_UPDATE_URL points at a mirror of the releases (the
// signature check against the built-in key still applies).
var (
	baseURL     = releasesURL()
	publicKey   = PublicKey
	httpClient  = &http.Client{Timeout: 10 * time.Minute}
	executable  = os.Executable
	inContainer = func() bool {
		_, err := os.Stat("/.dockerenv")
		return err == nil
	}
)

func releasesURL() string {
	u := strings.TrimRight(os.Getenv("RMC_COMPANION_UPDATE_URL"), "/")
	if strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://127.0.0.1:") {
		return u
	}
	return "https://github.com/" + Repository + "/releases"
}

// ErrNotSigned means the release was not signed with the project's key.
var ErrNotSigned = errors.New("the update is not signed by the ReleaseMaker Community release key")

// Newer reports whether version a is newer than b ("1.2.10" > "1.2.9"; "v" prefix ignored).
func Newer(a, b string) bool {
	pa, pb := parse(a), parse(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func parse(v string) [3]int {
	var out [3]int
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	for i, part := range strings.SplitN(v, ".", 3) {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return [3]int{}
		}
		out[i] = n
	}
	return out
}

// Valid reports whether v looks like a release version (1.2.3).
func Valid(v string) bool {
	p := parse(v)
	return p != [3]int{} || strings.TrimPrefix(strings.TrimSpace(v), "v") == "0.0.0"
}

// AssetName is this computer's archive in a release.
func AssetName() string {
	arch := runtime.GOARCH
	if arch == "arm" {
		arch = "armv7"
	}
	ext := ".tar.gz"
	if runtime.GOOS == "windows" {
		ext = ".zip"
	}
	return "rmc-companion-" + runtime.GOOS + "-" + arch + ext
}

// Latest is the newest published release's version.
func Latest(ctx context.Context) (string, error) {
	data, err := get(ctx, baseURL+"/latest/download/VERSION", maxSmall)
	if err != nil {
		return "", fmt.Errorf("checking the latest version: %w", err)
	}
	v := strings.TrimPrefix(strings.TrimSpace(string(data)), "v")
	if !Valid(v) {
		return "", fmt.Errorf("the latest release has no valid version (%q)", v)
	}
	return v, nil
}

// Blocked says why this copy of the companion cannot replace itself, or "".
func Blocked() string {
	if os.Getenv("RMC_COMPANION_NO_UPDATE") != "" {
		return "updates are turned off (RMC_COMPANION_NO_UPDATE)"
	}
	if inContainer() {
		return "running in a container: update the image instead"
	}
	exe, err := installedExe()
	if err != nil {
		return "the companion's own file cannot be found"
	}
	probe, err := os.CreateTemp(filepath.Dir(exe), ".rmc-update-probe-*")
	if err != nil {
		return "no write access to " + filepath.Dir(exe)
	}
	probe.Close()
	os.Remove(probe.Name())
	return ""
}

// Progress reports bytes downloaded of total (total may be 0 when unknown).
type Progress func(done, total int64)

// Install downloads version v, checks its signature and checksum and puts its programs in
// place of the running ones. The running process keeps working; restart it to use the new
// version. Files replaced are kept as <name>.old until the next start (see Cleanup).
func Install(ctx context.Context, v string, progress Progress) error {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if !Valid(v) {
		return fmt.Errorf("%q is not a release version", v)
	}
	if !Newer(v, version.Version) {
		return fmt.Errorf("version %s is not newer than %s", v, version.Version)
	}
	if why := Blocked(); why != "" {
		return errors.New(why)
	}
	key, err := base64.StdEncoding.DecodeString(publicKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("this build has no release key, so it cannot update itself")
	}
	tag := baseURL + "/download/v" + v + "/"
	sums, err := get(ctx, tag+"SHA256SUMS", maxSmall)
	if err != nil {
		return fmt.Errorf("downloading SHA256SUMS: %w", err)
	}
	sig, err := get(ctx, tag+"SHA256SUMS.sig", maxSmall)
	if err != nil {
		return fmt.Errorf("downloading SHA256SUMS.sig: %w", err)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil || !ed25519.Verify(ed25519.PublicKey(key), sums, raw) {
		return ErrNotSigned
	}
	asset := AssetName()
	want := checksum(sums, asset)
	if want == "" {
		return fmt.Errorf("release %s has no build for this computer (%s)", v, asset)
	}

	exe, err := installedExe()
	if err != nil {
		return err
	}
	dir := filepath.Dir(exe)
	archive, err := os.CreateTemp(dir, ".rmc-update-*")
	if err != nil {
		return err
	}
	defer os.Remove(archive.Name())
	defer archive.Close()
	sum, err := download(ctx, tag+asset, archive, progress)
	if err != nil {
		return fmt.Errorf("downloading %s: %w", asset, err)
	}
	if sum != want {
		return fmt.Errorf("%s does not match its checksum", asset)
	}
	staged, err := extract(archive, dir)
	defer func() {
		for _, p := range staged {
			os.Remove(p)
		}
	}()
	if err != nil {
		return err
	}
	return swap(dir, staged)
}

func installedExe() (string, error) {
	exe, err := executable()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return exe, nil
}

// programs are the files an update replaces, by their name in the archive.
func programs() []string {
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	return []string{"rmc-companion" + ext, "rmc-companion-tray" + ext}
}

func checksum(sums []byte, name string) string {
	sc := bufio.NewScanner(strings.NewReader(string(sums)))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name && len(fields[0]) == 64 {
			return strings.ToLower(fields[0])
		}
	}
	return ""
}

func get(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "rmc-companion/"+version.Version)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is too large", url)
	}
	return data, nil
}

func download(ctx context.Context, url string, out *os.File, progress Progress) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "rmc-companion/"+version.Version)
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	h := sha256.New()
	var done int64
	buf := make([]byte, 256<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			done += int64(n)
			if done > maxArchive {
				return "", errors.New("the download is too large")
			}
			if _, err := out.Write(buf[:n]); err != nil {
				return "", err
			}
			h.Write(buf[:n])
			if progress != nil {
				progress(done, resp.ContentLength)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return "", rerr
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// extract writes the archive's programs next to the running ones as <name>.new.
func extract(f *os.File, dir string) ([]string, error) {
	wanted := map[string]bool{}
	for _, p := range programs() {
		wanted[p] = true
	}
	var staged []string
	write := func(name string, r io.Reader) error {
		base := filepath.Base(filepath.ToSlash(name))
		if !wanted[base] {
			return nil
		}
		wanted[base] = false
		dst := filepath.Join(dir, base+".new")
		w, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			return err
		}
		staged = append(staged, dst)
		if _, err := io.Copy(w, io.LimitReader(r, maxArchive)); err != nil {
			w.Close()
			return err
		}
		return w.Close()
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return staged, err
	}
	if runtime.GOOS == "windows" {
		info, err := f.Stat()
		if err != nil {
			return staged, err
		}
		zr, err := zip.NewReader(f, info.Size())
		if err != nil {
			return staged, err
		}
		for _, entry := range zr.File {
			if entry.FileInfo().IsDir() {
				continue
			}
			rc, err := entry.Open()
			if err != nil {
				return staged, err
			}
			err = write(entry.Name, rc)
			rc.Close()
			if err != nil {
				return staged, err
			}
		}
	} else {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return staged, err
		}
		tr := tar.NewReader(gz)
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return staged, err
			}
			if hdr.Typeflag == tar.TypeReg {
				if err := write(hdr.Name, tr); err != nil {
					return staged, err
				}
			}
		}
	}
	if !wanted[programs()[0]] {
		return staged, nil
	}
	return staged, errors.New("the update does not contain the companion program")
}

// swap moves each staged program in place; a running program is renamed to <name>.old
// first, which every system allows.
func swap(dir string, staged []string) error {
	var done [][2]string
	for _, src := range staged {
		dst := strings.TrimSuffix(src, ".new")
		if _, err := os.Stat(dst); err != nil {
			// Only replace what is installed (a headless install has no tray program).
			continue
		}
		old := dst + ".old"
		os.Remove(old)
		if err := os.Rename(dst, old); err != nil {
			rollback(done)
			return fmt.Errorf("replacing %s: %w", filepath.Base(dst), err)
		}
		if err := os.Rename(src, dst); err != nil {
			_ = os.Rename(old, dst)
			rollback(done)
			return fmt.Errorf("replacing %s: %w", filepath.Base(dst), err)
		}
		done = append(done, [2]string{dst, old})
	}
	if len(done) == 0 {
		return errors.New("nothing to replace")
	}
	return nil
}

func rollback(done [][2]string) {
	for _, d := range done {
		os.Remove(d[0])
		_ = os.Rename(d[1], d[0])
	}
}

// Cleanup removes what an earlier update left behind (<name>.old, <name>.new).
func Cleanup() {
	exe, err := installedExe()
	if err != nil {
		return
	}
	dir := filepath.Dir(exe)
	for _, p := range programs() {
		os.Remove(filepath.Join(dir, p+".old"))
		os.Remove(filepath.Join(dir, p+".new"))
	}
}
