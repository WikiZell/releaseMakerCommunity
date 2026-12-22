//go:build windows

package autostart

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

// The registry calls are replaceable in tests.
var (
	regSet = func(name, value string) error {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
		if err != nil {
			return err
		}
		defer k.Close()
		return k.SetStringValue(name, value)
	}
	regGet = func(name string) (string, error) {
		k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
		if err != nil {
			return "", err
		}
		defer k.Close()
		v, _, err := k.GetStringValue(name)
		return v, err
	}
	regDelete = func(name string) error {
		k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
		if err != nil {
			return err
		}
		defer k.Close()
		return k.DeleteValue(name)
	}
)

const where = `HKCU\` + runKey + `\` + Name

func enable(exe string, mode Mode) (Status, error) {
	cmd := windowsCommand(exe, mode)
	if err := regSet(Name, cmd); err != nil {
		return Status{}, err
	}
	return Status{Enabled: true, Where: where, Command: cmd}, nil
}

func disable() error {
	err := regDelete(Name)
	if err == nil || errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}

func current() (Status, error) {
	v, err := regGet(Name)
	if errors.Is(err, registry.ErrNotExist) {
		return Status{Where: where}, nil
	}
	if err != nil {
		return Status{}, err
	}
	return Status{Enabled: true, Where: where, Command: v}, nil
}
