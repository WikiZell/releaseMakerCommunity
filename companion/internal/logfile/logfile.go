// Package logfile writes what the tray companion does to companion.log in its settings
// folder, so a user without a terminal can see (and send) it. The file is kept small: at
// 1 MB it moves to companion.log.1.
package logfile

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"releasemakercommunity/companion/internal/config"
)

const maxSize = 1 << 20

// Log appends timestamped lines.
type Log struct {
	mu   sync.Mutex
	path string
}

// Path is the log file's location.
func Path() (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "companion.log"), nil
}

// Open prepares the log; it never fails the caller (a log that cannot be written is skipped).
func Open() *Log {
	p, err := Path()
	if err != nil {
		return &Log{}
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	return &Log{path: p}
}

// Printf writes one line.
func (l *Log) Printf(format string, args ...any) {
	if l == nil || l.path == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if st, err := os.Stat(l.path); err == nil && st.Size() > maxSize {
		_ = os.Rename(l.path, l.path+".1")
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
}
