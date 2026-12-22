// Command rmc-companion is the console companion (CLI; `rmc-companion tray` shows the tray icon).
package main

import (
	"os"

	"releasemakercommunity/companion/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
