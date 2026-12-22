// Package doctor checks the local tools the companion needs.
package doctor

import (
	"context"
	"os/exec"
	"strings"
	"time"

	"releasemakercommunity/companion/internal/proc"
	"releasemakercommunity/companion/internal/tools"
)

// Tool is one external program the companion runs.
type Tool struct {
	Name        string
	VersionArgs []string
}

// Tools lists the programs checked by Run.
var Tools = []Tool{
	{Name: "ffmpeg", VersionArgs: []string{"-version"}},
	{Name: "ffprobe", VersionArgs: []string{"-version"}},
	{Name: "mediainfo", VersionArgs: []string{"--Version"}},
}

// Status is the result of checking one tool.
type Status struct {
	Name    string `json:"name"`
	Path    string `json:"path,omitempty"`
	Version string `json:"version,omitempty"`
	Source  string `json:"source,omitempty"` // bundled | managed | path
}

// OK reports whether the tool was found.
func (s Status) OK() bool { return s.Path != "" }

// Find and RunVersion are replaceable in tests.
var (
	Find = func(name string) (string, string) {
		p, src := tools.Find(name)
		return p, string(src)
	}
	RunVersion = func(ctx context.Context, path string, args []string) (string, error) {
		cmd := exec.CommandContext(ctx, path, args...)
		proc.Hide(cmd)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
)

// Check looks up one tool and reads its version line.
func Check(ctx context.Context, t Tool) Status {
	path, source := Find(t.Name)
	if path == "" {
		return Status{Name: t.Name}
	}
	st := Status{Name: t.Name, Path: path, Source: source}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if out, err := RunVersion(ctx, path, t.VersionArgs); err == nil {
		st.Version = versionLine(t.Name, out)
	}
	return st
}

// Run checks every tool in Tools.
func Run(ctx context.Context) []Status {
	res := make([]Status, 0, len(Tools))
	for _, t := range Tools {
		res = append(res, Check(ctx, t))
	}
	return res
}

func versionLine(name, out string) string {
	var lines []string
	for _, ln := range strings.Split(out, "\n") {
		if ln = strings.TrimSpace(ln); ln != "" {
			lines = append(lines, ln)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	if name == "mediainfo" { // "MediaInfo Command line,\nMediaInfoLib - v24.12"
		return lines[len(lines)-1]
	}
	return lines[0]
}
