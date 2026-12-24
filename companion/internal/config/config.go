// Package config stores the companion's settings: the linked server, the device identity and
// the folders the user approved. The device token itself is kept by package secret.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// AppDirName is the folder created under the user's config and data directories.
const AppDirName = "ReleaseMakerCommunity"

// Root is a folder on this computer that the web app may read.
type Root struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// Config is the content of config.json.
type Config struct {
	Server     string `json:"server,omitempty"`
	DeviceID   string `json:"deviceId,omitempty"`
	DeviceName string `json:"deviceName,omitempty"`
	Username   string `json:"username,omitempty"`
	Roots      []Root `json:"roots"`
	// ExportPath is the folder exported releases go to ("" = none), as the server knows it.
	ExportPath string `json:"exportPath,omitempty"`
	// ExportChanged: ExportPath was chosen on this computer and the server was not told yet.
	ExportChanged bool `json:"exportChanged,omitempty"`
	// LocalOnly stops the web app from removing approved folders. Approving one is only
	// possible on this computer, with the CLI or the tray.
	LocalOnly bool `json:"localOnly,omitempty"`
	// ManualUpdates stops the companion from following the server's version on its own
	// (updates can still be started from the web app, the tray or "rmc-companion update").
	ManualUpdates bool `json:"manualUpdates,omitempty"`
}

// AutoUpdates reports whether the companion updates itself to the server's version.
func (c *Config) AutoUpdates() bool { return !c.ManualUpdates }

// Linked reports whether this companion has a device token for a server.
func (c *Config) Linked() bool { return c.Server != "" && c.DeviceID != "" }

var (
	dirOverride string
	mu          sync.Mutex
)

// SetDir makes every path below live in dir (tests, portable installs).
func SetDir(dir string) { dirOverride = dir }

// Dir is where config.json and the fallback token file live.
func Dir() (string, error) {
	if dirOverride != "" {
		return dirOverride, nil
	}
	if env := os.Getenv("RMC_COMPANION_HOME"); env != "" {
		return env, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, AppDirName), nil
}

// DataDir is where downloaded tools are installed.
func DataDir() (string, error) {
	if dirOverride != "" || os.Getenv("RMC_COMPANION_HOME") != "" {
		return Dir()
	}
	if base, err := os.UserCacheDir(); err == nil {
		return filepath.Join(base, AppDirName), nil
	}
	return Dir()
}

func path() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// Load reads config.json; a missing file is an empty config.
func Load() (*Config, error) {
	mu.Lock()
	defer mu.Unlock()
	p, err := path()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return &Config{Roots: []Root{}}, nil
	}
	if err != nil {
		return nil, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("read %s: %w", p, err)
	}
	if cfg.Roots == nil {
		cfg.Roots = []Root{}
	}
	return &cfg, nil
}

// Save writes config.json atomically, readable by this user only.
func Save(cfg *Config) error {
	mu.Lock()
	defer mu.Unlock()
	p, err := path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// NewRootID returns a short random id such as "r_3f9a1c2b".
func NewRootID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return "r_" + hex.EncodeToString(b[:])
}

// NormalizeServer trims a server URL and checks its scheme.
func NormalizeServer(raw string) (string, error) {
	s := strings.TrimRight(strings.TrimSpace(raw), "/")
	switch {
	case strings.HasPrefix(s, "https://"):
	case strings.HasPrefix(s, "http://localhost"), strings.HasPrefix(s, "http://127.0.0.1"),
		strings.HasPrefix(s, "http://[::1]"):
		// plain HTTP only for a server on this computer (development)
	case strings.HasPrefix(s, "http://"):
		return "", fmt.Errorf("use https:// (plain http is only allowed for localhost)")
	default:
		return "", fmt.Errorf("server URL must start with https://")
	}
	return s, nil
}
