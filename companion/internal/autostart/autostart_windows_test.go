//go:build windows

package autostart

import (
	"testing"

	"golang.org/x/sys/windows/registry"
)

func TestWindowsRunKeyWithFakeRegistry(t *testing.T) {
	store := map[string]string{}
	oldSet, oldGet, oldDel, oldExe := regSet, regGet, regDelete, Executable
	t.Cleanup(func() { regSet, regGet, regDelete, Executable = oldSet, oldGet, oldDel, oldExe })
	regSet = func(name, value string) error { store[name] = value; return nil }
	regGet = func(name string) (string, error) {
		v, ok := store[name]
		if !ok {
			return "", registry.ErrNotExist
		}
		return v, nil
	}
	regDelete = func(name string) error {
		if _, ok := store[name]; !ok {
			return registry.ErrNotExist
		}
		delete(store, name)
		return nil
	}
	Executable = func() (string, error) { return `C:\RMC\rmc-companion.exe`, nil }

	if st, _ := Current(); st.Enabled {
		t.Fatal("nothing enabled yet")
	}
	st, err := Enable(Tray)
	if err != nil || !st.Enabled || store[Name] != `"C:\RMC\rmc-companion.exe" tray` {
		t.Fatalf("%v %+v %v", err, st, store)
	}
	if st, _ := Current(); !st.Enabled {
		t.Fatal("expected enabled")
	}
	if err := Disable(); err != nil || len(store) != 0 {
		t.Fatal(err, store)
	}
	if err := Disable(); err != nil {
		t.Fatal("disabling twice is fine:", err)
	}
}
