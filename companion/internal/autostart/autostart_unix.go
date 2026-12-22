//go:build !windows && !darwin

package autostart

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

func configHome() (string, error) {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" && filepath.IsAbs(dir) {
		return dir, nil
	}
	home, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config"), nil
}

// paths returns the XDG autostart entry (tray) and the systemd user unit (headless).
func paths() (desktop, unit string, err error) {
	base, err := configHome()
	if err != nil {
		return "", "", err
	}
	return filepath.Join(base, "autostart", "rmc-companion.desktop"),
		filepath.Join(base, "systemd", "user", "rmc-companion.service"), nil
}

func enable(exe string, mode Mode) (Status, error) {
	desktop, unit, err := paths()
	if err != nil {
		return Status{}, err
	}
	_ = disable() // one entry at a time
	if mode != Headless {
		if err := writeFile(desktop, desktopEntry(exe, mode)); err != nil {
			return Status{}, err
		}
		return Status{Enabled: true, Where: desktop, Command: command(exe, mode)}, nil
	}
	if err := writeFile(unit, systemdUnit(exe)); err != nil {
		return Status{}, err
	}
	// Enabling the unit needs systemd itself: `systemctl --user enable --now rmc-companion`.
	return Status{Enabled: true, Where: unit, Command: exe + " run"}, nil
}

func disable() error {
	desktop, unit, err := paths()
	if err != nil {
		return err
	}
	for _, p := range []string{desktop, unit} {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

func current() (Status, error) {
	desktop, unit, err := paths()
	if err != nil {
		return Status{}, err
	}
	if _, err := os.Stat(desktop); err == nil {
		return Status{Enabled: true, Where: desktop}, nil
	}
	if _, err := os.Stat(unit); err == nil {
		return Status{Enabled: true, Where: unit}, nil
	}
	return Status{Where: desktop}, nil
}
