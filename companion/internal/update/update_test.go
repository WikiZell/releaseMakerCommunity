package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"releasemakercommunity/companion/internal/version"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"0.4.0", "0.3.0", true},
		{"0.10.0", "0.9.9", true},
		{"v1.0.0", "0.99.0", true},
		{"0.3.0", "0.3.0", false},
		{"0.2.9", "0.3.0", false},
		{"garbage", "0.1.0", false},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

type release struct {
	sums, sig, archive []byte
}

func archiveWith(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	if runtime.GOOS == "windows" {
		zw := zip.NewWriter(&buf)
		for name, body := range files {
			w, _ := zw.Create("rmc-companion-windows-amd64/" + name)
			w.Write([]byte(body))
		}
		zw.Close()
		return buf.Bytes()
	}
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		tw.WriteHeader(&tar.Header{Name: "dir/" + name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func exe(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// setup serves release v0.9.0 signed with a test key and installs the companion in a temp dir.
func setup(t *testing.T, sign bool, tamper bool) (dir string, priv ed25519.PrivateKey) {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	archive := archiveWith(t, map[string]string{exe("rmc-companion"): "NEW-CLI", exe("rmc-companion-tray"): "NEW-TRAY", "README.md": "x"})
	sum := sha256.Sum256(archive)
	sums := []byte(hex.EncodeToString(sum[:]) + "  " + AssetName() + "\n")
	sigKey := priv
	if !sign {
		_, sigKey, _ = ed25519.GenerateKey(rand.Reader)
	}
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(sigKey, sums))
	if tamper {
		archive = append(archive, 0)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest/download/VERSION":
			w.Write([]byte("v0.9.0\n"))
		case "/download/v0.9.0/SHA256SUMS":
			w.Write(sums)
		case "/download/v0.9.0/SHA256SUMS.sig":
			w.Write([]byte(sig))
		case "/download/v0.9.0/" + AssetName():
			w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	dir = t.TempDir()
	for _, name := range []string{"rmc-companion", "rmc-companion-tray"} {
		os.WriteFile(filepath.Join(dir, exe(name)), []byte("OLD"), 0o755)
	}
	oldBase, oldKey, oldExe, oldVersion, oldContainer := baseURL, publicKey, executable, version.Version, inContainer
	inContainer = func() bool { return false }
	baseURL = srv.URL
	publicKey = base64.StdEncoding.EncodeToString(pub)
	executable = func() (string, error) { return filepath.Join(dir, exe("rmc-companion")), nil }
	version.Version = "0.3.0"
	t.Cleanup(func() {
		baseURL, publicKey, executable, version.Version, inContainer = oldBase, oldKey, oldExe, oldVersion, oldContainer
	})
	return dir, priv
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, _ := os.ReadFile(path)
	return string(data)
}

func TestInstallReplacesBothProgramsAndCleansUp(t *testing.T) {
	dir, _ := setup(t, true, false)
	if v, err := Latest(context.Background()); err != nil || v != "0.9.0" {
		t.Fatalf("latest: %q %v", v, err)
	}
	if err := Install(context.Background(), "0.9.0", nil); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(dir, exe("rmc-companion"))); got != "NEW-CLI" {
		t.Fatalf("cli: %q", got)
	}
	if got := read(t, filepath.Join(dir, exe("rmc-companion-tray"))); got != "NEW-TRAY" {
		t.Fatalf("tray: %q", got)
	}
	if got := read(t, filepath.Join(dir, exe("rmc-companion")+".old")); got != "OLD" {
		t.Fatalf("old copy kept until restart: %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "README.md")); err == nil {
		t.Fatal("only the programs are written")
	}
	Cleanup()
	if _, err := os.Stat(filepath.Join(dir, exe("rmc-companion")+".old")); err == nil {
		t.Fatal("cleanup leaves the old copy")
	}
}

func TestUnsignedUpdateIsRefused(t *testing.T) {
	dir, _ := setup(t, false, false)
	if err := Install(context.Background(), "0.9.0", nil); !errors.Is(err, ErrNotSigned) {
		t.Fatalf("got %v", err)
	}
	if got := read(t, filepath.Join(dir, exe("rmc-companion"))); got != "OLD" {
		t.Fatal("an unsigned update must change nothing")
	}
}

func TestTamperedArchiveIsRefused(t *testing.T) {
	dir, _ := setup(t, true, true)
	err := Install(context.Background(), "0.9.0", nil)
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("got %v", err)
	}
	if got := read(t, filepath.Join(dir, exe("rmc-companion"))); got != "OLD" {
		t.Fatal("a tampered update must change nothing")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Fatalf("temporary files left: %v", entries)
	}
}

func TestNeverDowngrades(t *testing.T) {
	setup(t, true, false)
	version.Version = "1.0.0"
	if err := Install(context.Background(), "0.9.0", nil); err == nil {
		t.Fatal("an older version must be refused")
	}
}

func TestMissingTrayIsNotInstalled(t *testing.T) {
	dir, _ := setup(t, true, false)
	os.Remove(filepath.Join(dir, exe("rmc-companion-tray")))
	if err := Install(context.Background(), "0.9.0", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, exe("rmc-companion-tray"))); err == nil {
		t.Fatal("a headless install stays headless")
	}
}
