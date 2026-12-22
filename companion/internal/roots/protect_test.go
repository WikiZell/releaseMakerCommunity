package roots

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"releasemakercommunity/companion/internal/config"
)

func TestProtectedFolderIsNeverReachableInsideARoot(t *testing.T) {
	base := t.TempDir()
	secretDir := filepath.Join(base, "companion-home")
	if err := os.MkdirAll(secretDir, 0o700); err != nil {
		t.Fatal(err)
	}
	token := filepath.Join(secretDir, "token")
	if err := os.WriteFile(token, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	SetExtraProtected(secretDir)
	t.Cleanup(func() { SetExtraProtected() })

	set := New([]config.Root{{ID: "r1", Name: "all", Path: base}})
	if _, _, err := set.Check(token); !errors.Is(err, ErrOutside) {
		t.Fatalf("a protected file inside an approved folder must be refused, got %v", err)
	}
	if _, _, err := set.Check(base); err != nil {
		t.Fatalf("the approved folder itself: %v", err)
	}
	realSecret, err := resolve(secretDir) // Shareable takes resolved paths (short names, symlinks)
	if err != nil {
		t.Fatal(err)
	}
	if err := Shareable(realSecret); !errors.Is(err, ErrProtected) {
		t.Fatalf("a protected folder cannot be shared, got %v", err)
	}
	if Browsable(realSecret) {
		t.Fatal("a protected folder must not be listed")
	}
}

func TestSystemFoldersCannotBeShared(t *testing.T) {
	SetExtraProtected()
	var system string
	if runtime.GOOS == "windows" {
		system = os.Getenv("SystemRoot")
		if err := Shareable(os.Getenv("SystemDrive") + `\`); !errors.Is(err, ErrProtected) {
			t.Fatalf("the system drive's root cannot be shared, got %v", err)
		}
	} else {
		system = "/etc"
		if err := Shareable("/"); !errors.Is(err, ErrProtected) {
			t.Fatalf("/ cannot be shared, got %v", err)
		}
	}
	real, err := filepath.EvalSymlinks(system)
	if err != nil {
		t.Skip("no system folder here")
	}
	if err := Shareable(real); !errors.Is(err, ErrProtected) {
		t.Fatalf("%s cannot be shared, got %v", real, err)
	}
	if err := Shareable(t.TempDir()); err != nil {
		t.Fatalf("an ordinary folder can be shared: %v", err)
	}
}

func TestAddRefusesProtectedFolder(t *testing.T) {
	dir := t.TempDir()
	SetExtraProtected(dir)
	t.Cleanup(func() { SetExtraProtected() })
	cfg := &config.Config{}
	if _, err := Add(cfg, dir, ""); !errors.Is(err, ErrProtected) {
		t.Fatalf("got %v", err)
	}
	if len(cfg.Roots) != 0 {
		t.Fatal("nothing must be added")
	}
}
