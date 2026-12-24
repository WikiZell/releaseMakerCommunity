// Package app holds the actions shared by the command line and the tray: linking this
// computer to an account, unlinking it, connecting, installing the local tools.
package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"releasemakercommunity/companion/internal/agent"
	"releasemakercommunity/companion/internal/client"
	"releasemakercommunity/companion/internal/config"
	"releasemakercommunity/companion/internal/jobs"
	"releasemakercommunity/companion/internal/roots"
	"releasemakercommunity/companion/internal/secret"
	"releasemakercommunity/companion/internal/tools"
	"releasemakercommunity/companion/internal/update"
	"releasemakercommunity/companion/internal/version"
)

// DefaultDeviceName is the computer's name.
func DefaultDeviceName() string {
	if h, err := os.Hostname(); err == nil && h != "" {
		return h
	}
	return "Companion"
}

// DevicesPage is where the user types the pairing code.
func DevicesPage(server string) string { return server + "/?page=devices" }

// Pair links this computer to an account: show(code, url) is called once the server gives
// a code; Pair returns when the user entered it on the web (or the code expired).
func Pair(ctx context.Context, rawServer, name string, show func(code, url string)) (*config.Config, error) {
	server, err := config.NormalizeServer(rawServer)
	if err != nil {
		return nil, err
	}
	if name == "" {
		name = DefaultDeviceName()
	}
	platform := runtime.GOOS + "/" + runtime.GOARCH
	pairing, err := client.StartPairing(ctx, server, name, platform, version.Version)
	if err != nil {
		return nil, fmt.Errorf("cannot reach %s: %w", server, err)
	}
	show(pairing.Code, DevicesPage(server))
	linked, err := client.WaitForApproval(ctx, server, pairing)
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	if cfg.Server != "" && cfg.Server != server {
		_ = secret.Delete(cfg.Server)
	}
	if err := secret.Store(server, linked.Token); err != nil {
		return nil, fmt.Errorf("could not store the device token: %w", err)
	}
	cfg.ExportChanged = cfg.ExportPath != "" // the server does not know it for the new link
	cfg.Server, cfg.DeviceID, cfg.DeviceName, cfg.Username = server, linked.DeviceID, linked.DeviceName, linked.Username
	if err := config.Save(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Unpair forgets the token and the link; the approved folders stay.
func Unpair() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.Server != "" {
		if err := secret.Delete(cfg.Server); err != nil {
			return err
		}
	}
	cfg.Server, cfg.DeviceID, cfg.DeviceName, cfg.Username = "", "", "", ""
	cfg.ExportChanged = cfg.ExportPath != "" // tell the next account's server
	return config.Save(cfg)
}

// ErrNotLinked means "pair" was never run (or "unpair" was).
var ErrNotLinked = errors.New("this companion is not linked to an account: run `rmc-companion pair <server-url>`")

// NewAgent builds the connection loop for the linked account.
func NewAgent(logf func(string, ...any), onState func(agent.State, string)) (*agent.Agent, *config.Config, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Linked() {
		return nil, cfg, ErrNotLinked
	}
	token, err := secret.Load(cfg.Server)
	if err != nil {
		return nil, cfg, err
	}
	if token == "" {
		return nil, cfg, ErrNotLinked
	}
	a := &agent.Agent{
		Server: cfg.Server,
		Token:  token,
		LoadRoots: func() []config.Root {
			if c, err := config.Load(); err == nil {
				return c.Roots
			}
			return nil
		},
		ExportFolder:    ExportFolder,
		SetExportFolder: setExportFolder,
		Manage:          Manager{},
		Logf:            logf,
		OnState:         onState,
		AutoUpdate: func() bool {
			c, err := config.Load()
			return err != nil || c.AutoUpdates()
		},
	}
	update.Cleanup() // what the previous update left behind
	return a, cfg, nil
}

// ExportFolder is this computer's export folder and whether the server must still be told.
func ExportFolder() (path string, changed bool) {
	cfg, err := config.Load()
	if err != nil {
		return "", false
	}
	return cfg.ExportPath, cfg.ExportChanged
}

// ChooseExportFolder makes dir the export folder ("" for none), approving it when it is not
// inside an approved folder yet. It is only called for a choice made on this computer.
func ChooseExportFolder(dir string) (*config.Config, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	if dir != "" {
		if dir, err = filepath.Abs(dir); err != nil {
			return nil, err
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			return nil, fmt.Errorf("not a folder: %s", dir)
		}
		if !roots.New(cfg.Roots).Contains(dir) {
			if _, err := roots.Add(cfg, dir, ""); err != nil {
				return nil, err
			}
		}
	}
	cfg.ExportPath, cfg.ExportChanged = dir, true
	return cfg, config.Save(cfg)
}

// setExportFolder keeps what the server says is the export folder (it may have been chosen on
// the website). It never approves a folder.
func setExportFolder(path string) {
	cfg, err := config.Load()
	if err != nil || (cfg.ExportPath == path && !cfg.ExportChanged) {
		return
	}
	cfg.ExportPath, cfg.ExportChanged = path, false
	_ = config.Save(cfg)
}

// Manager applies the changes the web app may make to this companion's own settings.
type Manager struct{}

// Remote reports whether the web app may remove approved folders.
func (Manager) Remote() bool {
	cfg, err := config.Load()
	return err == nil && !cfg.LocalOnly
}

// RemoveRoot stops sharing a folder (by id only: the web app never matches by path).
func (Manager) RemoveRoot(id string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	for i, r := range cfg.Roots {
		if r.ID == id {
			cfg.Roots = append(cfg.Roots[:i], cfg.Roots[i+1:]...)
			return config.Save(cfg)
		}
	}
	return fmt.Errorf("no approved folder %q", id)
}

// InstallTools downloads the missing tools, reporting progress by package.
func (Manager) InstallTools(ctx context.Context, progress jobs.Progress) ([]string, error) {
	return InstallTools(ctx, false, func(pkg tools.Package, done, total int64) {
		if progress != nil {
			const mb = 1 << 20
			progress(int(done/mb), int(total/mb), pkg.ID)
		}
	})
}

// InstallTools downloads the pinned ffmpeg, ffprobe and MediaInfo builds for this computer.
func InstallTools(ctx context.Context, force bool, progress tools.Progress) ([]string, error) {
	m, err := tools.LoadManifest()
	if err != nil {
		return nil, err
	}
	dir, err := tools.ManagedDir()
	if err != nil {
		return nil, err
	}
	return tools.Install(ctx, m, tools.Platform(), dir, force, progress)
}

// MissingTools lists the tools not found anywhere.
func MissingTools() []string {
	var missing []string
	for _, name := range tools.All {
		if p, _ := tools.Find(name); p == "" {
			missing = append(missing, name)
		}
	}
	return missing
}
