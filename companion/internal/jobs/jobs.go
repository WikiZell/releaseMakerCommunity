// Package jobs implements the typed jobs the server may send. There is no generic "run this
// command" job: each function validates its parameters and checks every path against the
// folders the user approved on this computer.
package jobs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"releasemakercommunity/companion/internal/proc"
	"releasemakercommunity/companion/internal/roots"
	"releasemakercommunity/companion/internal/tools"
)

// Limits that keep one job from flooding the connection.
const (
	MaxOutputBytes    = 16 << 20
	MediaInfoTimeout  = 10 * time.Minute
	maxParamPaths     = 2000
	maxParamPathBytes = 4096
)

// How many files and folders one answer describes (lower in the tests).
var (
	maxScanFiles   = 20000
	maxListEntries = 5000
)

// Error is a job failure with a stable code the server shows to the user.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

func fail(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Env is what a job may use.
type Env struct {
	Roots *roots.Set
	// Tool returns the path of an external program, or "".
	Tool func(name string) string
	// Stop is closed when the server asks a job to end early and keep its partial result.
	Stop <-chan struct{}
	// Manage changes the companion's own settings; nil when the web app may not.
	Manage Manager
}

// Progress reports how far a job is.
type Progress func(done, total int, detail string)

// Params helpers -------------------------------------------------------------

func str(params map[string]any, key string) (string, error) {
	v, ok := params[key]
	if !ok || v == nil {
		return "", nil
	}
	s, ok := v.(string)
	if !ok || len(s) > maxParamPathBytes {
		return "", fail("bad_params", "%s must be a path", key)
	}
	return s, nil
}

func strList(params map[string]any, key string) ([]string, error) {
	raw, ok := params[key]
	if !ok || raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok || len(list) > maxParamPaths {
		return nil, fail("bad_params", "%s must be a list of paths", key)
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		s, ok := item.(string)
		if !ok || s == "" || len(s) > maxParamPathBytes {
			return nil, fail("bad_params", "%s must be a list of paths", key)
		}
		out = append(out, s)
	}
	return out, nil
}

func checkErr(err error, p string) *Error {
	if errors.Is(err, os.ErrNotExist) {
		return fail("not_found", "not found on this computer: %s", p)
	}
	return fail("outside_roots", "%s is outside the folders approved in the companion", p)
}

// fs.list --------------------------------------------------------------------

// FSList lists the approved folders (path "") or one folder inside them.
func FSList(_ context.Context, env Env, params map[string]any) (map[string]any, error) {
	p, err := str(params, "path")
	if err != nil {
		return nil, err
	}
	if p == "" {
		entries := []map[string]any{}
		for _, r := range env.Roots.Roots() {
			entries = append(entries, map[string]any{
				"name": r.Name, "path": r.Path, "kind": "dir", "rootId": r.ID,
			})
		}
		return map[string]any{"path": "", "parent": nil, "entries": entries}, nil
	}
	real, root, cerr := env.Roots.Check(p)
	if cerr != nil {
		return nil, checkErr(cerr, p)
	}
	info, err := os.Stat(real)
	if err != nil || !info.IsDir() {
		return nil, fail("not_a_folder", "not a folder: %s", p)
	}
	dirents, err := os.ReadDir(real)
	if err != nil {
		return nil, fail("unreadable", "cannot read %s: %v", p, err)
	}
	entries := []map[string]any{}
	for _, d := range dirents {
		name := d.Name()
		full := filepath.Join(real, name)
		kind := "file"
		var size, changed int64
		if d.Type()&fs.ModeSymlink != 0 {
			target, _, err := env.Roots.Check(full) // a link may only point inside the roots
			if err != nil {
				continue
			}
			ti, err := os.Stat(target)
			if err != nil {
				continue
			}
			changed = ti.ModTime().UnixNano()
			if ti.IsDir() {
				kind = "dir"
			} else {
				size = ti.Size()
			}
		} else if d.IsDir() || d.Type().IsRegular() {
			if d.IsDir() {
				kind = "dir"
			}
			// Already read together with the names on Windows; elsewhere one quick lookup.
			if fi, err := d.Info(); err == nil {
				size, changed = fi.Size(), fi.ModTime().UnixNano()
			}
		} else {
			continue // devices, sockets...
		}
		entry := map[string]any{"name": name, "path": full, "kind": kind}
		if kind == "file" {
			entry["size"] = size
		}
		if changed > 0 {
			entry["mtimeNs"] = changed
		}
		entries = append(entries, entry)
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i]["kind"] != entries[j]["kind"] {
			return entries[i]["kind"] == "dir"
		}
		return strings.ToLower(entries[i]["name"].(string)) < strings.ToLower(entries[j]["name"].(string))
	})
	// A huge folder is cut only now, so what is left out does not depend on the disk's order.
	truncated := len(entries) > maxListEntries
	if truncated {
		sort.SliceStable(entries, func(i, j int) bool { return stamp(entries[i]) > stamp(entries[j]) })
		entries = entries[:maxListEntries]
	}
	parent := ""
	if up := filepath.Dir(real); up != real && env.Roots.Contains(up) {
		parent = up
	}
	return map[string]any{
		"path": real, "parent": parent, "rootId": root.ID, "entries": entries, "truncated": truncated,
	}, nil
}

func stamp(entry map[string]any) int64 {
	ns, _ := entry["mtimeNs"].(int64)
	return ns
}

// media.scan -----------------------------------------------------------------

func fileEntry(path string, info os.FileInfo) map[string]any {
	return map[string]any{
		"path":    path,
		"name":    filepath.Base(path),
		"size":    info.Size(),
		"mtimeNs": info.ModTime().UnixNano(),
	}
}

// MediaScan describes the given files and every file of the given folders.
func MediaScan(ctx context.Context, env Env, params map[string]any) (map[string]any, error) {
	files, err := strList(params, "files")
	if err != nil {
		return nil, err
	}
	folders, err := strList(params, "folders")
	if err != nil {
		return nil, err
	}
	recursive, _ := params["recursive"].(bool)

	out := []map[string]any{}
	skipped := []map[string]any{}
	seen := map[string]bool{}
	truncated := false
	add := func(path string, info os.FileInfo) {
		if seen[path] {
			return
		}
		if len(out) >= maxScanFiles {
			truncated = true
			return
		}
		seen[path] = true
		out = append(out, fileEntry(path, info))
	}
	for _, p := range files {
		real, _, cerr := env.Roots.Check(p)
		if cerr != nil {
			skipped = append(skipped, map[string]any{"path": p, "reason": checkErr(cerr, p).Code})
			continue
		}
		info, err := os.Stat(real)
		if err != nil || !info.Mode().IsRegular() {
			skipped = append(skipped, map[string]any{"path": p, "reason": "not_a_file"})
			continue
		}
		add(real, info)
	}
	scanned := []string{}
	for _, p := range folders {
		real, _, cerr := env.Roots.Check(p)
		if cerr != nil {
			skipped = append(skipped, map[string]any{"path": p, "reason": checkErr(cerr, p).Code})
			continue
		}
		info, err := os.Stat(real)
		if err != nil || !info.IsDir() {
			skipped = append(skipped, map[string]any{"path": p, "reason": "not_a_folder"})
			continue
		}
		scanned = append(scanned, real)
		walkErr := filepath.WalkDir(real, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil // unreadable entry: skip it, keep the rest
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if d.IsDir() {
				if path != real && !recursive {
					return fs.SkipDir
				}
				return nil
			}
			target := path
			if d.Type()&fs.ModeSymlink != 0 {
				// WalkDir never follows links; a file link must stay inside the roots.
				t, _, err := env.Roots.Check(path)
				if err != nil {
					return nil
				}
				target = t
			} else if !d.Type().IsRegular() {
				return nil
			}
			info, err := os.Stat(target)
			if err != nil || !info.Mode().IsRegular() {
				return nil
			}
			add(path, info)
			if truncated {
				return fs.SkipAll
			}
			return nil
		})
		if walkErr != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return map[string]any{"files": out, "folders": scanned, "skipped": skipped, "truncated": truncated}, nil
}

// media.analyze --------------------------------------------------------------

type analyzeItem struct {
	ID   string
	Path string
}

func analyzeItems(params map[string]any) ([]analyzeItem, error) {
	raw, ok := params["files"].([]any)
	if !ok || len(raw) == 0 || len(raw) > maxParamPaths {
		return nil, fail("bad_params", "files must be a non-empty list")
	}
	items := make([]analyzeItem, 0, len(raw))
	for _, r := range raw {
		m, ok := r.(map[string]any)
		if !ok {
			return nil, fail("bad_params", "bad file entry")
		}
		id, _ := m["id"].(string)
		path, _ := m["path"].(string)
		if id == "" || len(id) > 64 || path == "" || len(path) > maxParamPathBytes {
			return nil, fail("bad_params", "bad file entry")
		}
		items = append(items, analyzeItem{ID: id, Path: path})
	}
	return items, nil
}

// RunTool runs a program with a timeout and returns its standard output (capped).
// Replaceable in tests.
var RunTool = func(ctx context.Context, path string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, MediaInfoTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	proc.Hide(cmd)
	var stdout limitedBuffer
	var stderr bytes.Buffer
	stdout.limit = MaxOutputBytes
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 300 {
			msg = msg[:300]
		}
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New(msg)
	}
	if stdout.overflow {
		return "", errors.New("output too large")
	}
	return stdout.String(), nil
}

type limitedBuffer struct {
	bytes.Buffer
	limit    int
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.limit {
		b.overflow = true
		return len(p), nil
	}
	return b.Buffer.Write(p)
}

var _ io.Writer = (*limitedBuffer)(nil)

// MediaAnalyze runs MediaInfo on each file: the full XML (what pymediainfo reads on the
// server) and the plain text report that goes into release descriptions.
func MediaAnalyze(ctx context.Context, env Env, params map[string]any, progress Progress) (map[string]any, error) {
	items, err := analyzeItems(params)
	if err != nil {
		return nil, err
	}
	bin := env.Tool(tools.MediaInfo)
	if bin == "" {
		return nil, fail("mediainfo_missing", "MediaInfo is not installed: run `rmc-companion deps install`")
	}
	results := make([]map[string]any, 0, len(items))
	for i, item := range items {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if progress != nil {
			progress(i, len(items), filepath.Base(item.Path))
		}
		res := map[string]any{"id": item.ID}
		real, _, cerr := env.Roots.Check(item.Path)
		if cerr != nil {
			if errors.Is(cerr, os.ErrNotExist) {
				res["missing"] = true
			} else {
				res["error"] = checkErr(cerr, item.Path).Message
			}
			results = append(results, res)
			continue
		}
		info, err := os.Stat(real)
		if err != nil || !info.Mode().IsRegular() {
			res["missing"] = true
			results = append(results, res)
			continue
		}
		res["size"] = info.Size()
		res["mtimeNs"] = info.ModTime().UnixNano()
		xml, err := RunTool(ctx, bin, "--Output=OLDXML", "--Full", real)
		if err == nil {
			res["xml"] = xml
			var text string
			if text, err = RunTool(ctx, bin, real); err == nil {
				res["text"] = text
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			res["error"] = "MediaInfo failed: " + err.Error()
		}
		results = append(results, res)
	}
	if progress != nil {
		progress(len(items), len(items), "")
	}
	return map[string]any{"files": results}, nil
}
