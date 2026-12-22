package tools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
)

// Pin downloads every package without a checksum (all of them with all=true), records its
// SHA-256 and size, and checks that the archive holds the files the manifest names.
// Maintainers run it (cmd/rmc-tools-pin) when they change manifest.json.
func Pin(ctx context.Context, m *Manifest, all bool, logf func(string, ...any)) error {
	for i := range m.Packages {
		pkg := &m.Packages[i]
		if !all && len(pkg.SHA256) == 64 {
			continue
		}
		logf("downloading %s", pkg.URL)
		tmp, err := os.CreateTemp("", "rmc-pin-*")
		if err != nil {
			return err
		}
		sum, size, err := fetch(ctx, pkg.URL, tmp)
		if err == nil && len(pkg.SHA256) == 64 && pkg.SHA256 != sum {
			err = fmt.Errorf("checksum changed upstream: manifest %s, now %s", pkg.SHA256, sum)
		}
		if err == nil {
			pkg.SHA256, pkg.Size = sum, size
			if pkg.Format != "dmg" {
				dir, derr := os.MkdirTemp("", "rmc-pin-x-")
				if derr != nil {
					err = derr
				} else {
					_, _ = tmp.Seek(0, io.SeekStart)
					err = extract(*pkg, tmp, dir)
					os.RemoveAll(dir)
				}
			}
		}
		tmp.Close()
		os.Remove(tmp.Name())
		if err != nil {
			return fmt.Errorf("%s: %w", pkg.ID, err)
		}
		logf("  %s  %d bytes  ok", sum, size)
	}
	return nil
}

func fetch(ctx context.Context, url string, out io.Writer) (string, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("User-Agent", "rmc-companion")
	resp, err := HTTPClient.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, hash), io.LimitReader(resp.Body, 1<<30))
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(hash.Sum(nil)), n, nil
}
