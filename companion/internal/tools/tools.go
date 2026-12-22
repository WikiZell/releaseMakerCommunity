// Package tools finds and installs the programs the companion runs: ffmpeg, ffprobe and
// MediaInfo.
//
// Lookup order: the companion's own tools folder (filled by "deps install" or by an
// installer that ships them next to the executable), then PATH. Installation downloads the
// builds pinned in manifest.json from their publishers and checks each archive's SHA-256
// before anything is extracted.
package tools

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"releasemakercommunity/companion/internal/config"
)

// Names of the programs, without extension.
const (
	FFmpeg    = "ffmpeg"
	FFprobe   = "ffprobe"
	MediaInfo = "mediainfo"
)

// All lists every tool the companion needs.
var All = []string{FFmpeg, FFprobe, MediaInfo}

// Source says where a tool was found.
type Source string

const (
	SourceBundled Source = "bundled" // next to the executable (installer)
	SourceManaged Source = "managed" // downloaded by "deps install"
	SourcePath    Source = "path"    // found on PATH
)

func exeName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// ManagedDir is the folder "deps install" writes to.
func ManagedDir() (string, error) {
	dir, err := config.DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "tools", runtime.GOOS+"-"+runtime.GOARCH), nil
}

// bundledDir is "tools" next to the running executable (where installers put them).
func bundledDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return filepath.Join(filepath.Dir(exe), "tools")
}

// LookPath is replaceable in tests.
var LookPath = exec.LookPath

func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

// Find returns the path of a tool and where it was found, or "" if it is missing.
func Find(name string) (string, Source) {
	if dir := bundledDir(); dir != "" {
		if p := filepath.Join(dir, exeName(name)); isFile(p) {
			return p, SourceBundled
		}
	}
	if dir, err := ManagedDir(); err == nil {
		if p := filepath.Join(dir, exeName(name)); isFile(p) {
			return p, SourceManaged
		}
	}
	if p, err := LookPath(name); err == nil {
		return p, SourcePath
	}
	return "", ""
}
