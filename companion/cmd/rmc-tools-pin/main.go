// Command rmc-tools-pin fills in the SHA-256 and size of the tool downloads listed in
// internal/tools/manifest.json. Maintainers run it after changing a version or URL:
//
//	go run ./cmd/rmc-tools-pin            # only packages without a checksum
//	go run ./cmd/rmc-tools-pin -all       # re-check every package
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"releasemakercommunity/companion/internal/tools"
)

func main() {
	all := flag.Bool("all", false, "download and check every package, not only unpinned ones")
	file := flag.String("manifest", "internal/tools/manifest.json", "manifest to update")
	flag.Parse()

	data, err := os.ReadFile(*file)
	if err != nil {
		fail(err)
	}
	var m tools.Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		fail(err)
	}
	logf := func(format string, args ...any) { fmt.Printf(format+"\n", args...) }
	if err := tools.Pin(context.Background(), &m, *all, logf); err != nil {
		fail(err)
	}
	out, err := json.MarshalIndent(&m, "", "  ")
	if err != nil {
		fail(err)
	}
	if err := os.WriteFile(*file, append(out, '\n'), 0o644); err != nil {
		fail(err)
	}
	fmt.Println("manifest updated:", *file)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "rmc-tools-pin:", err)
	os.Exit(1)
}
