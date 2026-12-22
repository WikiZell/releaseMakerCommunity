//go:build !windows && !darwin

package autostart

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinuxEntriesInConfigHome(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	old := Executable
	t.Cleanup(func() { Executable = old })
	Executable = func() (string, error) { return "/usr/local/bin/rmc-companion", nil }

	if _, err := Enable(Tray); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "autostart", "rmc-companion.desktop")); err != nil {
		t.Fatal(err)
	}
	if _, err := Enable(Headless); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "autostart", "rmc-companion.desktop")); err == nil {
		t.Fatal("switching mode removes the tray entry")
	}
	if st, _ := Current(); !st.Enabled {
		t.Fatal("expected enabled")
	}
	if err := Disable(); err != nil {
		t.Fatal(err)
	}
	if st, _ := Current(); st.Enabled {
		t.Fatal("expected disabled")
	}
}
