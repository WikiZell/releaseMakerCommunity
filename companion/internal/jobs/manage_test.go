package jobs

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"releasemakercommunity/companion/internal/config"
	"releasemakercommunity/companion/internal/roots"
)

type fakeManager struct {
	remote  bool
	added   []string
	removed []string
}

func (f *fakeManager) Remote() bool { return f.remote }
func (f *fakeManager) AddRoot(path, name string) (config.Root, error) {
	cfg := &config.Config{}
	r, err := roots.Add(cfg, path, name)
	if err == nil {
		f.added = append(f.added, r.Path)
	}
	return r, err
}
func (f *fakeManager) RemoveRoot(id string) error { f.removed = append(f.removed, id); return nil }
func (f *fakeManager) InstallTools(context.Context, Progress) ([]string, error) {
	return []string{"pkg"}, nil
}

func TestManagementNeedsPermission(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	for _, env := range []Env{{}, {Manage: &fakeManager{remote: false}}} {
		if _, err := HostBrowse(ctx, env, map[string]any{"path": dir}); errCode(err) != "local_only" {
			t.Fatalf("browse: %v", err)
		}
		if _, err := RootsAdd(ctx, env, map[string]any{"path": dir}); errCode(err) != "local_only" {
			t.Fatalf("add: %v", err)
		}
		if _, err := RootsRemove(ctx, env, map[string]any{"id": "x"}); errCode(err) != "local_only" {
			t.Fatalf("remove: %v", err)
		}
	}
}

func errCode(err error) string {
	if e, ok := err.(*Error); ok {
		return e.Code
	}
	return ""
}

func TestHostBrowseListsFoldersOnly(t *testing.T) {
	roots.SetExtraProtected()
	dir := t.TempDir()
	for _, d := range []string{"Movies", ".hidden", "secret"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "file.mkv"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	roots.SetExtraProtected(filepath.Join(dir, "secret"))
	t.Cleanup(func() { roots.SetExtraProtected() })

	env := Env{Manage: &fakeManager{remote: true}}
	out, err := HostBrowse(context.Background(), env, map[string]any{"path": dir})
	if err != nil {
		t.Fatal(err)
	}
	entries := out["entries"].([]map[string]any)
	if len(entries) != 1 || entries[0]["name"] != "Movies" {
		t.Fatalf("only the visible, unprotected folder: %v", entries)
	}
	if _, err := HostBrowse(context.Background(), env, map[string]any{"path": filepath.Join(dir, "secret")}); errCode(err) != "protected" {
		t.Fatalf("protected folder: %v", err)
	}
	start, err := HostBrowse(context.Background(), env, map[string]any{"path": ""})
	if err != nil || len(start["entries"].([]map[string]any)) == 0 {
		t.Fatalf("start points: %v %v", start, err)
	}
}

func TestRootsAddAndRemove(t *testing.T) {
	roots.SetExtraProtected()
	m := &fakeManager{remote: true}
	env := Env{Manage: m}
	dir := t.TempDir()
	if _, err := RootsAdd(context.Background(), env, map[string]any{"path": dir, "name": "Media"}); err != nil {
		t.Fatal(err)
	}
	if len(m.added) != 1 {
		t.Fatal("folder not added")
	}
	if _, err := RootsAdd(context.Background(), env, map[string]any{"path": "relative"}); errCode(err) != "bad_params" {
		t.Fatalf("relative path: %v", err)
	}
	roots.SetExtraProtected(dir)
	t.Cleanup(func() { roots.SetExtraProtected() })
	if _, err := RootsAdd(context.Background(), env, map[string]any{"path": dir}); errCode(err) != "protected" {
		t.Fatalf("protected: %v", err)
	}
	if _, err := RootsRemove(context.Background(), env, map[string]any{"id": "r1"}); err != nil || len(m.removed) != 1 {
		t.Fatalf("remove: %v", err)
	}
	out, err := ToolsInstall(context.Background(), env, nil, nil)
	if err != nil || len(out["installed"].([]string)) != 1 {
		t.Fatalf("install: %v %v", out, err)
	}
}
