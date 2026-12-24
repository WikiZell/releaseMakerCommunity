package jobs

import (
	"context"
	"testing"
)

type fakeManager struct {
	remote  bool
	removed []string
}

func (f *fakeManager) Remote() bool               { return f.remote }
func (f *fakeManager) RemoveRoot(id string) error { f.removed = append(f.removed, id); return nil }
func (f *fakeManager) InstallTools(context.Context, Progress) ([]string, error) {
	return []string{"pkg"}, nil
}

func errCode(err error) string {
	if e, ok := err.(*Error); ok {
		return e.Code
	}
	return ""
}

func TestManagementNeedsPermission(t *testing.T) {
	for _, env := range []Env{{}, {Manage: &fakeManager{remote: false}}} {
		if _, err := RootsRemove(context.Background(), env, map[string]any{"id": "x"}); errCode(err) != "local_only" {
			t.Fatalf("remove: %v", err)
		}
	}
}

func TestRootsRemoveAndToolsInstall(t *testing.T) {
	m := &fakeManager{remote: true}
	env := Env{Manage: m}
	if _, err := RootsRemove(context.Background(), env, map[string]any{"id": "r1"}); err != nil || len(m.removed) != 1 {
		t.Fatalf("remove: %v", err)
	}
	out, err := ToolsInstall(context.Background(), env, nil, nil)
	if err != nil || len(out["installed"].([]string)) != 1 {
		t.Fatalf("install: %v %v", out, err)
	}
}
