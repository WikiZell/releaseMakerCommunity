package roots

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"releasemakercommunity/companion/internal/config"
)

func setup(t *testing.T) (root, outside string, set *Set) {
	t.Helper()
	base := t.TempDir()
	root = filepath.Join(base, "media")
	outside = filepath.Join(base, "private")
	for _, d := range []string{filepath.Join(root, "Movie"), outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{filepath.Join(root, "Movie", "a.mkv"), filepath.Join(outside, "secret.txt")} {
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root, outside, New([]config.Root{{ID: "r1", Name: "media", Path: root}})
}

func TestInsideAndOutside(t *testing.T) {
	root, outside, set := setup(t)
	if _, r, err := set.Check(filepath.Join(root, "Movie", "a.mkv")); err != nil || r.ID != "r1" {
		t.Fatalf("file inside root: %v", err)
	}
	if _, _, err := set.Check(root); err != nil {
		t.Fatalf("the root itself: %v", err)
	}
	for _, p := range []string{
		filepath.Join(outside, "secret.txt"),
		filepath.Join(root, "..", "private", "secret.txt"), // dot-dot escape
		root + "-other",
		"relative/path",
	} {
		if _, _, err := set.Check(p); err == nil {
			t.Errorf("%s must be refused", p)
		}
	}
	if _, _, err := set.Check(filepath.Join(root, "missing.mkv")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: got %v", err)
	}
}

func TestSymlinkOutIsRefused(t *testing.T) {
	root, outside, set := setup(t)
	link := filepath.Join(root, "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	if _, _, err := set.Check(filepath.Join(link, "secret.txt")); !errors.Is(err, ErrOutside) {
		t.Fatalf("link out of the root must be refused, got %v", err)
	}
}

func TestAddAndRemove(t *testing.T) {
	root, _, _ := setup(t)
	cfg := &config.Config{}
	r, err := Add(cfg, root, "")
	if err != nil || r.Name != "media" || len(cfg.Roots) != 1 {
		t.Fatalf("add: %v %+v", err, cfg.Roots)
	}
	if _, err := Add(cfg, root, "again"); err != nil || len(cfg.Roots) != 1 {
		t.Fatal("adding the same folder twice must not duplicate it")
	}
	if _, err := Add(cfg, filepath.Join(root, "Movie", "a.mkv"), ""); err == nil {
		t.Fatal("a file is not a folder")
	}
	if !Remove(cfg, r.ID) || len(cfg.Roots) != 0 {
		t.Fatal("remove by id")
	}
}
