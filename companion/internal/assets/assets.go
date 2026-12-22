// Package assets embeds the companion's icons.
package assets

import (
	_ "embed"
	"runtime"
)

//go:embed releasemaker.ico
var iconICO []byte

//go:embed releasemaker.png
var iconPNG []byte

// TrayIcon returns the icon in the format the platform's tray expects.
func TrayIcon() []byte {
	if runtime.GOOS == "windows" {
		return iconICO
	}
	return iconPNG
}
