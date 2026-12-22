//go:build !notray

// Command rmc-companion-tray starts the companion straight into the system tray.
// On Windows build it with -ldflags "-H=windowsgui" so no console window opens.
package main

import "releasemakercommunity/companion/internal/tray"

func main() {
	tray.Run()
}
