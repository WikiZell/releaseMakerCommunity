//go:build darwin

package autostart

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

func agentPath() (string, error) {
	home, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", Label+".plist"), nil
}

func enable(exe string, mode Mode) (Status, error) {
	path, err := agentPath()
	if err != nil {
		return Status{}, err
	}
	if err := writeFile(path, launchAgent(exe, mode)); err != nil {
		return Status{}, err
	}
	return Status{Enabled: true, Where: path, Command: command(exe, mode)}, nil
}

func disable() error {
	path, err := agentPath()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func current() (Status, error) {
	path, err := agentPath()
	if err != nil {
		return Status{}, err
	}
	_, err = os.Stat(path)
	return Status{Enabled: err == nil, Where: path}, nil
}
