package jobs

// Generic file primitives inside the approved folders. They carry no release logic, so new
// server features do not need a new companion: the server decides what to read or write.

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	// MaxTransferBytes caps one read or write: base64 keeps a message under the 32 MiB limit.
	MaxTransferBytes = 20 << 20
	maxWriteFiles    = 200
	hashChunk        = 1 << 20
)

func intParam(params map[string]any, key string, def int64) (int64, error) {
	v, ok := params[key]
	if !ok || v == nil {
		return def, nil
	}
	f, ok := v.(float64)
	if !ok || f < 0 || f != float64(int64(f)) {
		return 0, fail("bad_params", "%s must be a whole number", key)
	}
	return int64(f), nil
}

func boolParam(params map[string]any, key string) bool {
	v, _ := params[key].(bool)
	return v
}

// inside resolves a path that must exist inside an approved folder.
func inside(env Env, p string) (string, *Error) {
	if p == "" {
		return "", fail("bad_params", "path is required")
	}
	real, err := checkPath(env, p)
	if err != nil {
		return "", checkErr(err, p)
	}
	return real, nil
}

// FSStat reports size, modification time and kind of paths (missing ones too).
func FSStat(_ context.Context, env Env, params map[string]any) (map[string]any, error) {
	paths, err := strList(params, "paths")
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(paths))
	for _, p := range paths {
		entry := map[string]any{"path": p, "exists": false}
		real, err := checkPath(env, p)
		switch {
		case err == nil:
			if info, statErr := os.Stat(real); statErr == nil {
				entry["exists"] = true
				entry["size"] = info.Size()
				entry["mtimeNs"] = info.ModTime().UnixNano()
				entry["kind"] = "file"
				if info.IsDir() {
					entry["kind"] = "dir"
				}
			}
		case errors.Is(err, os.ErrNotExist):
		default:
			entry["outside"] = true
		}
		out = append(out, entry)
	}
	return map[string]any{"entries": out}, nil
}

// FSRead returns part of a file (base64), at most MaxTransferBytes.
func FSRead(_ context.Context, env Env, params map[string]any) (map[string]any, error) {
	p, err := str(params, "path")
	if err != nil {
		return nil, err
	}
	real, jerr := inside(env, p)
	if jerr != nil {
		return nil, jerr
	}
	offset, err := intParam(params, "offset", 0)
	if err != nil {
		return nil, err
	}
	limit, err := intParam(params, "maxBytes", MaxTransferBytes)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > MaxTransferBytes {
		limit = MaxTransferBytes
	}
	f, err := os.Open(real)
	if err != nil {
		return nil, checkErr(err, p)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, fail("not_a_file", "not a file: %s", p)
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, fail("read_failed", "could not read %s", p)
	}
	buf, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		return nil, fail("read_failed", "could not read %s: %v", p, err)
	}
	return map[string]any{
		"data":    base64.StdEncoding.EncodeToString(buf),
		"size":    info.Size(),
		"mtimeNs": info.ModTime().UnixNano(),
		"eof":     offset+int64(len(buf)) >= info.Size(),
	}, nil
}

// safeName accepts a relative path made of plain names: no "..", no absolute paths.
func safeName(name string) (string, bool) {
	if name == "" || len(name) > maxParamPathBytes || strings.ContainsRune(name, 0) {
		return "", false
	}
	// Names are relative and use "/" on every system; "\" and ":" (drive letters, NTFS
	// streams) are refused everywhere so a name means the same on Windows, macOS and Linux.
	if strings.ContainsAny(name, `\:`) {
		return "", false
	}
	clean := filepath.Clean(filepath.FromSlash(name))
	if filepath.IsAbs(clean) || filepath.VolumeName(clean) != "" {
		return "", false
	}
	for _, part := range strings.Split(clean, string(filepath.Separator)) {
		if part == ".." || part == "" || part == "." {
			return "", false
		}
	}
	return clean, true
}

// FSWrite writes files under a folder inside the approved ones. The folder is created when
// "mkdir" is set (its parent must exist inside an approved folder). Each file is written to a
// temporary name and renamed, unless "append" is set (chunked uploads of large files).
func FSWrite(_ context.Context, env Env, params map[string]any) (map[string]any, error) {
	dir, err := str(params, "dir")
	if err != nil {
		return nil, err
	}
	if dir == "" {
		return nil, fail("bad_params", "dir is required")
	}
	realDir, cerr := checkPath(env, dir)
	if cerr != nil {
		if !errors.Is(cerr, os.ErrNotExist) || !boolParam(params, "mkdir") {
			return nil, checkErr(cerr, dir)
		}
		parent, perr := checkPath(env, filepath.Dir(filepath.Clean(dir)))
		if perr != nil {
			return nil, checkErr(perr, dir)
		}
		realDir = filepath.Join(parent, filepath.Base(filepath.Clean(dir)))
		if err := os.MkdirAll(realDir, 0o755); err != nil {
			return nil, fail("write_failed", "could not create %s: %v", dir, err)
		}
	}
	raw, _ := params["files"].([]any)
	if len(raw) == 0 || len(raw) > maxWriteFiles {
		return nil, fail("bad_params", "files must list 1 to %d files", maxWriteFiles)
	}
	overwrite := boolParam(params, "overwrite")
	total := 0
	written := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, _ := item.(map[string]any)
		name, _ := m["name"].(string)
		rel, ok := safeName(name)
		if !ok {
			return nil, fail("bad_params", "bad file name %q", name)
		}
		data, err := base64.StdEncoding.DecodeString(stringOf(m["data"]))
		if err != nil {
			return nil, fail("bad_params", "bad data for %q", name)
		}
		total += len(data)
		if total > MaxTransferBytes {
			return nil, fail("too_large", "one write may carry at most %d bytes", MaxTransferBytes)
		}
		target := filepath.Join(realDir, rel)
		// A sub-folder may be a link that leads out of the approved folders: check the
		// deepest folder that exists before creating anything, and the result after.
		if _, err := checkPath(env, existingAncestor(filepath.Dir(target))); err != nil {
			return nil, checkErr(err, name)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, fail("write_failed", "could not create folder for %s", name)
		}
		if _, err := checkPath(env, filepath.Dir(target)); err != nil {
			return nil, checkErr(err, name)
		}
		// Never write through a link: it could point anywhere.
		if info, err := os.Lstat(target); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return nil, fail("outside_roots", "%s is a link", name)
		}
		appendMode, _ := m["append"].(bool)
		if appendMode {
			f, err := os.OpenFile(target, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
			if err != nil {
				return nil, fail("write_failed", "could not write %s: %v", name, err)
			}
			_, werr := f.Write(data)
			cerr := f.Close()
			if werr != nil || cerr != nil {
				return nil, fail("write_failed", "could not write %s", name)
			}
		} else {
			if _, err := os.Lstat(target); err == nil && !overwrite {
				return nil, fail("exists", "%s already exists", name)
			}
			tmp, err := os.CreateTemp(filepath.Dir(target), ".rmc-*.tmp")
			if err != nil {
				return nil, fail("write_failed", "could not write %s: %v", name, err)
			}
			_, werr := tmp.Write(data)
			cerr := tmp.Close()
			if werr == nil && cerr == nil {
				werr = os.Rename(tmp.Name(), target)
			}
			if werr != nil || cerr != nil {
				_ = os.Remove(tmp.Name())
				return nil, fail("write_failed", "could not write %s", name)
			}
		}
		info, _ := os.Stat(target)
		entry := map[string]any{"name": name, "path": target}
		if info != nil {
			entry["size"] = info.Size()
			entry["mtimeNs"] = info.ModTime().UnixNano()
		}
		written = append(written, entry)
	}
	return map[string]any{"dir": realDir, "files": written}, nil
}

// existingAncestor is p or its nearest parent that exists.
func existingAncestor(p string) string {
	for {
		if _, err := os.Lstat(p); err == nil {
			return p
		}
		parent := filepath.Dir(p)
		if parent == p {
			return p
		}
		p = parent
	}
}

func stringOf(v any) string {
	s, _ := v.(string)
	return s
}

// FSDelete removes files, and folders only when they are empty, inside the approved folders.
// An approved folder itself is never removed.
func FSDelete(_ context.Context, env Env, params map[string]any) (map[string]any, error) {
	paths, err := strList(params, "paths")
	if err != nil {
		return nil, err
	}
	removed, missing := []string{}, []string{}
	var failed []map[string]any
	for _, p := range paths {
		real, err := checkPath(env, p)
		if errors.Is(err, os.ErrNotExist) {
			missing = append(missing, p)
			continue
		}
		if err != nil {
			return nil, checkErr(err, p)
		}
		if env.Roots.IsRoot(real) {
			return nil, fail("outside_roots", "an approved folder cannot be deleted: %s", p)
		}
		if err := os.Remove(real); err != nil {
			failed = append(failed, map[string]any{"path": p, "message": err.Error()})
			continue
		}
		removed = append(removed, p)
	}
	return map[string]any{"removed": removed, "missing": missing, "failed": failed}, nil
}

// FSHash returns the SHA-256 (or SHA-1) of whole files.
func FSHash(ctx context.Context, env Env, params map[string]any, progress Progress) (map[string]any, error) {
	paths, err := strList(params, "paths")
	if err != nil {
		return nil, err
	}
	algo, _ := params["algo"].(string)
	if algo == "" {
		algo = "sha256"
	}
	if algo != "sha256" && algo != "sha1" {
		return nil, fail("bad_params", "algo must be sha256 or sha1")
	}
	out := make([]map[string]any, 0, len(paths))
	for i, p := range paths {
		entry := map[string]any{"path": p}
		real, err := checkPath(env, p)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return nil, checkErr(err, p)
			}
			entry["missing"] = true
			out = append(out, entry)
			continue
		}
		f, err := os.Open(real)
		if err != nil {
			entry["missing"] = true
			out = append(out, entry)
			continue
		}
		var h interface {
			io.Writer
			Sum([]byte) []byte
		}
		if algo == "sha1" {
			h = sha1.New()
		} else {
			h = sha256.New()
		}
		buf := make([]byte, hashChunk)
		var size int64
		for {
			if ctx.Err() != nil {
				f.Close()
				return nil, ctx.Err()
			}
			n, rerr := f.Read(buf)
			if n > 0 {
				h.Write(buf[:n])
				size += int64(n)
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				f.Close()
				return nil, fail("read_failed", "could not read %s", p)
			}
		}
		f.Close()
		entry["hash"] = hex.EncodeToString(h.Sum(nil))
		entry["size"] = size
		out = append(out, entry)
		if progress != nil {
			progress(i+1, len(paths), filepath.Base(p))
		}
	}
	return map[string]any{"algo": algo, "files": out}, nil
}

// TorrentPieces hashes the byte stream of files (in order) into SHA-1 pieces, exactly like
// BitTorrent v1 (and ReleaseMaker 2.0's piece_hashing).
func TorrentPieces(ctx context.Context, env Env, params map[string]any, progress Progress) (map[string]any, error) {
	pieceLength, err := intParam(params, "pieceLength", 0)
	if err != nil {
		return nil, err
	}
	if pieceLength < 16<<10 || pieceLength > 128<<20 || pieceLength&(pieceLength-1) != 0 {
		return nil, fail("bad_params", "pieceLength must be a power of two between 16 KiB and 128 MiB")
	}
	raw, _ := params["files"].([]any)
	if len(raw) == 0 || len(raw) > maxParamPaths {
		return nil, fail("bad_params", "files must list the torrent files")
	}
	type item struct {
		path string
		size int64
	}
	items := make([]item, 0, len(raw))
	var total int64
	for _, r := range raw {
		m, _ := r.(map[string]any)
		p, _ := m["path"].(string)
		sizeF, ok := m["size"].(float64)
		if p == "" || !ok || sizeF < 0 {
			return nil, fail("bad_params", "bad file entry")
		}
		real, err := checkPath(env, p)
		if err != nil {
			return nil, checkErr(err, p)
		}
		items = append(items, item{real, int64(sizeF)})
		total += int64(sizeF)
	}
	pieces := make([]byte, 0, (total/pieceLength+1)*sha1.Size)
	buf := make([]byte, 0, pieceLength)
	chunk := make([]byte, hashChunk)
	var done int64
	for _, it := range items {
		f, err := os.Open(it.path)
		if err != nil {
			return nil, fail("not_found", "could not open %s", it.path)
		}
		remaining := it.size
		for remaining > 0 {
			if ctx.Err() != nil {
				f.Close()
				return nil, ctx.Err()
			}
			want := int64(len(chunk))
			if remaining < want {
				want = remaining
			}
			n, rerr := io.ReadFull(f, chunk[:want])
			if n == 0 && rerr != nil {
				break
			}
			remaining -= int64(n)
			done += int64(n)
			data := chunk[:n]
			for len(data) > 0 {
				space := int(pieceLength) - len(buf)
				if space > len(data) {
					space = len(data)
				}
				buf = append(buf, data[:space]...)
				data = data[space:]
				if len(buf) == int(pieceLength) {
					sum := sha1.Sum(buf)
					pieces = append(pieces, sum[:]...)
					buf = buf[:0]
				}
			}
			if progress != nil {
				progress(int(done>>20), int(total>>20), filepath.Base(it.path))
			}
		}
		f.Close()
		if remaining > 0 {
			return nil, fail("size_changed", "%s is shorter than expected (%d bytes short)", it.path, remaining)
		}
	}
	if len(buf) > 0 {
		sum := sha1.Sum(buf)
		pieces = append(pieces, sum[:]...)
	}
	return map[string]any{
		"pieces": base64.StdEncoding.EncodeToString(pieces),
		"count":  len(pieces) / sha1.Size,
		"bytes":  done,
	}, nil
}

func checkPath(env Env, p string) (string, error) {
	real, _, err := env.Roots.Check(p)
	return real, err
}
