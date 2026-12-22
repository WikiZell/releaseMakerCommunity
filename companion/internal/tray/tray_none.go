//go:build notray

// Package tray is empty in headless builds (-tags notray).
package tray

// Available reports whether this build includes the tray.
const Available = false

// Run is a no-op in headless builds.
func Run() {}
