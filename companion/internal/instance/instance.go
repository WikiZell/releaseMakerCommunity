// Package instance keeps one companion (tray or `run`) per settings folder, so two copies
// never fight over the same link.
package instance

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"releasemakercommunity/companion/internal/config"
)

// ErrRunning means another companion already runs with these settings.
var ErrRunning = errors.New("the companion is already running on this computer")

// Acquire takes the lock, waiting up to wait for a companion that is closing (after an
// update it restarts itself). Call the returned function to let go of it.
func Acquire(wait time.Duration) (func(), error) {
	dir, err := config.Dir()
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		release, err := tryLock(dir)
		if err == nil {
			return release, nil
		}
		if !errors.Is(err, ErrRunning) || time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// key names the lock after the settings folder (several test homes can run side by side).
func key(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(abs))))
	return "ReleaseMakerCommunity-" + hex.EncodeToString(sum[:8])
}
