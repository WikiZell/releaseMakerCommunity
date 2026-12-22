package jobs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"releasemakercommunity/companion/internal/config"
	"releasemakercommunity/companion/internal/roots"
)

// Manager is what the web app may change on this companion: the approved folders and the
// downloaded tools. It never runs a command of the server's choosing.
type Manager interface {
	// Remote reports whether the user allows the web app to choose the approved folders.
	Remote() bool
	AddRoot(path, name string) (config.Root, error)
	RemoveRoot(id string) error
	InstallTools(ctx context.Context, progress Progress) ([]string, error)
}

func manager(env Env) (Manager, error) {
	if env.Manage == nil || !env.Manage.Remote() {
		return nil, fail("local_only",
			"this companion only accepts folder changes made on the computer itself (rmc-companion roots unlock)")
	}
	return env.Manage, nil
}

// host.browse -----------------------------------------------------------------

func startPoints() []map[string]any {
	entries := []map[string]any{}
	if home, err := os.UserHomeDir(); err == nil {
		entries = append(entries, map[string]any{"name": "Home", "path": home, "kind": "dir"})
	}
	if runtime.GOOS == "windows" {
		for c := 'A'; c <= 'Z'; c++ {
			d := string(c) + `:\`
			if info, err := os.Stat(d); err == nil && info.IsDir() {
				entries = append(entries, map[string]any{"name": d, "path": d, "kind": "dir"})
			}
		}
		return entries
	}
	for _, d := range []string{"/", "/mnt", "/media", "/srv", "/Volumes", "/data"} {
		if info, err := os.Stat(d); err == nil && info.IsDir() {
			entries = append(entries, map[string]any{"name": d, "path": d, "kind": "dir"})
		}
	}
	return entries
}

// HostBrowse lists the sub-folders of a folder anywhere on this computer (no files), so the
// web app can pick a folder to approve. System folders and secret stores are left out.
func HostBrowse(_ context.Context, env Env, params map[string]any) (map[string]any, error) {
	if _, err := manager(env); err != nil {
		return nil, err
	}
	p, err := str(params, "path")
	if err != nil {
		return nil, err
	}
	if p == "" {
		return map[string]any{"path": "", "parent": nil, "entries": startPoints()}, nil
	}
	if !filepath.IsAbs(p) {
		return nil, fail("bad_params", "path must be absolute")
	}
	real, err := filepath.EvalSymlinks(filepath.Clean(p))
	if err != nil {
		return nil, fail("not_found", "not found on this computer: %s", p)
	}
	if !roots.Browsable(real) {
		return nil, fail("protected", "%s", roots.ErrProtected.Error())
	}
	dirents, err := os.ReadDir(real)
	if err != nil {
		return nil, fail("unreadable", "cannot read %s: %v", p, err)
	}
	entries := []map[string]any{}
	for _, d := range dirents {
		if len(entries) >= MaxListEntries {
			break
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "$") {
			continue
		}
		full := filepath.Join(real, name)
		info, err := os.Stat(full) // follows links
		if err != nil || !info.IsDir() {
			continue
		}
		target, err := filepath.EvalSymlinks(full)
		if err != nil || !roots.Browsable(target) {
			continue
		}
		entries = append(entries, map[string]any{"name": name, "path": full, "kind": "dir"})
	}
	sort.Slice(entries, func(i, j int) bool {
		return strings.ToLower(entries[i]["name"].(string)) < strings.ToLower(entries[j]["name"].(string))
	})
	var parent any
	if dir := filepath.Dir(real); dir != real {
		parent = dir
	}
	return map[string]any{"path": real, "parent": parent, "entries": entries}, nil
}

// roots.add / roots.remove ----------------------------------------------------

// RootsAdd approves a folder.
func RootsAdd(_ context.Context, env Env, params map[string]any) (map[string]any, error) {
	m, err := manager(env)
	if err != nil {
		return nil, err
	}
	p, err := str(params, "path")
	if err != nil {
		return nil, err
	}
	name, err := str(params, "name")
	if err != nil {
		return nil, err
	}
	if p == "" || !filepath.IsAbs(p) {
		return nil, fail("bad_params", "path must be absolute")
	}
	if len(name) > 120 {
		name = name[:120]
	}
	root, err := m.AddRoot(p, name)
	if errors.Is(err, roots.ErrProtected) {
		return nil, fail("protected", "%s", err.Error())
	}
	if err != nil {
		return nil, fail("not_a_folder", "%s", err.Error())
	}
	return map[string]any{"root": root}, nil
}

// RootsRemove stops sharing a folder.
func RootsRemove(_ context.Context, env Env, params map[string]any) (map[string]any, error) {
	m, err := manager(env)
	if err != nil {
		return nil, err
	}
	id, err := str(params, "id")
	if err != nil {
		return nil, err
	}
	if id == "" {
		return nil, fail("bad_params", "id is required")
	}
	if err := m.RemoveRoot(id); err != nil {
		return nil, fail("not_found", "%s", err.Error())
	}
	return map[string]any{"removed": id}, nil
}

// tools.install ---------------------------------------------------------------

// ToolsInstall downloads the pinned ffmpeg, ffprobe and MediaInfo builds (checksum-verified).
// It is allowed even for a local-only companion: it never touches the user's files.
func ToolsInstall(ctx context.Context, env Env, _ map[string]any, progress Progress) (map[string]any, error) {
	if env.Manage == nil {
		return nil, fail("unsupported", "this companion cannot install tools from the web")
	}
	installed, err := env.Manage.InstallTools(ctx, progress)
	if err != nil {
		return nil, fail("install_failed", "%s", err.Error())
	}
	if installed == nil {
		installed = []string{}
	}
	return map[string]any{"installed": installed}, nil
}
