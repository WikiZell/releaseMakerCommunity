//go:build !windows

package update

import (
	"os"
	"syscall"
)

// The process becomes the new program (same PID), so service managers do not notice.
func restart(exe string) error {
	return syscall.Exec(exe, append([]string{exe}, os.Args[1:]...), os.Environ())
}
