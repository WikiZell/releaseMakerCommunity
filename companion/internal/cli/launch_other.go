//go:build !windows

package cli

import "errors"

func openedFromExplorer() bool { return false }

func startTray() error { return errors.New("not on Windows") }
