// Package testenv prepares the environment of the companion's tests.
package testenv

import (
	"os"
	"runtime"
	"testing"
)

// Main runs the tests of a package. On macOS the system temp folder is under /private/var,
// which the companion never shares, so tests that approve a temp folder get one in the
// home folder instead.
func Main(m *testing.M) {
	if runtime.GOOS != "darwin" {
		os.Exit(m.Run())
	}
	home, err := os.UserHomeDir()
	if err != nil {
		os.Exit(m.Run())
	}
	dir, err := os.MkdirTemp(home, ".rmc-test-")
	if err != nil {
		os.Exit(m.Run())
	}
	_ = os.Setenv("TMPDIR", dir)
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
