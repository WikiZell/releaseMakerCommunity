package jobs

import (
	"context"
)

// Manager is what the web app may change on this companion: it can stop sharing a folder and
// install the tools. It can neither approve a folder nor see one that is not approved.
type Manager interface {
	// Remote reports whether the user allows the web app to remove approved folders.
	Remote() bool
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

// roots.remove ----------------------------------------------------------------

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
