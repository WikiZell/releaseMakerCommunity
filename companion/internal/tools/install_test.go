package tools

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulikunitz/xz"
)

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, body := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(body))
	}
	_ = w.Close()
	return buf.Bytes()
}

func tarXzOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	xw, err := xz.NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(xw)
	for name, body := range files {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = xw.Close()
	return buf.Bytes()
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func serve(t *testing.T, files map[string][]byte) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(body)
	}))
	orig := HTTPClient
	HTTPClient = srv.Client()
	t.Cleanup(func() { HTTPClient = orig; srv.Close() })
	return srv
}

func TestInstallVerifiesAndExtracts(t *testing.T) {
	ffmpeg := tarXzOf(t, map[string]string{
		"ffmpeg-9/bin/ffmpeg":  "FF",
		"ffmpeg-9/bin/ffprobe": "FP",
		"ffmpeg-9/doc/x.html":  "doc",
	})
	mi := zipOf(t, map[string]string{"MediaInfo.exe": "MI", "LIBCURL.DLL": "dll", "ReadMe.txt": "r"})
	srv := serve(t, map[string][]byte{"/ffmpeg.tar.xz": ffmpeg, "/mi.zip": mi})
	m := &Manifest{Packages: []Package{
		{ID: "ff", Platforms: []string{"test/x"}, URL: srv.URL + "/ffmpeg.tar.xz", SHA256: sum(ffmpeg),
			Size: int64(len(ffmpeg)), Format: "tar.xz",
			Files: []File{{Match: "*/bin/ffmpeg", As: "ffmpeg"}, {Match: "*/bin/ffprobe", As: "ffprobe"}}},
		{ID: "mi", Platforms: []string{"test/x"}, URL: srv.URL + "/mi.zip", SHA256: sum(mi),
			Size: int64(len(mi)), Format: "zip",
			Files: []File{{Match: "MediaInfo.exe", As: "mediainfo.exe"}, {Match: "*.DLL", Optional: true}}},
		{ID: "other", Platforms: []string{"other/y"}, URL: srv.URL + "/none", Format: "zip"},
	}}
	dir := t.TempDir()
	got, err := Install(context.Background(), m, "test/x", dir, false, nil)
	if err != nil || strings.Join(got, ",") != "ff,mi" {
		t.Fatalf("install: %v %v", got, err)
	}
	for name, body := range map[string]string{"ffmpeg": "FF", "ffprobe": "FP", "mediainfo.exe": "MI", "LIBCURL.DLL": "dll"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(data) != body {
			t.Fatalf("%s: %q %v", name, data, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "ReadMe.txt")); err == nil {
		t.Fatal("only the listed files are extracted")
	}
	again, _ := Install(context.Background(), m, "test/x", dir, false, nil)
	if len(again) != 0 {
		t.Fatalf("already installed: %v", again)
	}
}

func TestInstallRejectsBadChecksumAndUnpinned(t *testing.T) {
	body := zipOf(t, map[string]string{"MediaInfo.exe": "MI"})
	srv := serve(t, map[string][]byte{"/mi.zip": body})
	bad := Package{ID: "mi", Platforms: []string{"t/x"}, URL: srv.URL + "/mi.zip",
		SHA256: strings.Repeat("0", 64), Format: "zip", Files: []File{{Match: "MediaInfo.exe", As: "mi"}}}
	dir := t.TempDir()
	if _, err := Install(context.Background(), &Manifest{Packages: []Package{bad}}, "t/x", dir, false, nil); err == nil ||
		!strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("bad checksum: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "mi")); err == nil {
		t.Fatal("nothing is extracted from a rejected download")
	}
	bad.SHA256 = ""
	if _, err := Install(context.Background(), &Manifest{Packages: []Package{bad}}, "t/x", dir, false, nil); err == nil ||
		!strings.Contains(err.Error(), ErrNotPinned.Error()) {
		t.Fatalf("unpinned: %v", err)
	}
	bad.SHA256, bad.URL = sum(body), "http://example.com/mi.zip"
	if _, err := Install(context.Background(), &Manifest{Packages: []Package{bad}}, "t/x", dir, false, nil); err == nil {
		t.Fatal("plain http is refused")
	}
}

func TestMemberNamesCannotEscape(t *testing.T) {
	pkg := Package{Files: []File{{Match: "*", As: ""}}}
	if target(pkg, "../evil") == "../evil" {
		t.Fatal("unsafe name")
	}
	if err := writeTool(t.TempDir(), "../evil", strings.NewReader("x")); err == nil {
		t.Fatal("writeTool must refuse paths")
	}
}

func TestEmbeddedManifestIsValid(t *testing.T) {
	m, err := LoadManifest()
	if err != nil {
		t.Fatal(err)
	}
	for _, platform := range []string{"windows/amd64", "linux/amd64", "linux/arm64"} {
		have := map[string]bool{}
		for _, p := range m.ForPlatform(platform) {
			if !strings.HasPrefix(p.URL, "https://") || p.Size <= 0 {
				t.Errorf("%s: bad url or size", p.ID)
			}
			for _, tool := range p.Tools {
				have[tool] = true
			}
		}
		for _, tool := range All {
			if !have[tool] {
				t.Errorf("%s has no download for %s", platform, tool)
			}
		}
	}
}
