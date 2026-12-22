package roots

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"releasemakercommunity/companion/internal/config"
)

// ErrProtected is returned for a folder that may never be shared: system folders, the
// companion's own files (its token, its tools, its program) and well-known secret stores.
var ErrProtected = errors.New("this folder cannot be shared: it holds system files, secrets or the companion itself")

var (
	protectOnce sync.Once
	protected   []string // never readable or writable, even inside an approved folder
	system      []string // may not become an approved folder, and are hidden when browsing
	extraDeny   []string // tests
)

func addResolved(list *[]string, p string) {
	if p == "" {
		return
	}
	if real, err := resolve(p); err == nil {
		*list = append(*list, real)
		return
	}
	if abs, err := filepath.Abs(p); err == nil && filepath.IsAbs(abs) {
		*list = append(*list, filepath.Clean(abs))
	}
}

func loadProtected() {
	protectOnce.Do(func() {
		if dir, err := config.Dir(); err == nil {
			addResolved(&protected, dir)
		}
		if dir, err := config.DataDir(); err == nil {
			addResolved(&protected, dir)
		}
		if exe, err := os.Executable(); err == nil {
			if real, err := filepath.EvalSymlinks(exe); err == nil {
				exe = real
			}
			addResolved(&protected, filepath.Dir(exe))
		}
		if home, err := os.UserHomeDir(); err == nil {
			for _, d := range []string{".ssh", ".gnupg", ".aws", ".kube", ".docker", ".azure", ".password-store"} {
				addResolved(&protected, filepath.Join(home, d))
			}
		}
		for _, d := range extraDeny {
			addResolved(&protected, d)
		}
		if runtime.GOOS == "windows" {
			for _, env := range []string{"SystemRoot", "ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "ProgramData"} {
				addResolved(&system, os.Getenv(env))
			}
		} else {
			for _, d := range []string{
				"/bin", "/boot", "/dev", "/etc", "/lib", "/lib32", "/lib64", "/libx32", "/proc",
				"/root", "/run", "/sbin", "/sys", "/usr", "/var", "/snap", "/opt",
				"/System", "/Library", "/private", "/Applications", "/cores",
			} {
				addResolved(&system, d)
			}
		}
	})
}

// SetExtraProtected adds folders that are always refused (tests).
func SetExtraProtected(dirs ...string) {
	extraDeny = dirs
	protectOnce = sync.Once{}
	protected, system = nil, nil
}

func inAny(real string, list []string) bool {
	for _, p := range list {
		if within(real, p) {
			return true
		}
	}
	return false
}

// isProtected reports whether a resolved path is inside a folder no job may touch.
func isProtected(real string) bool {
	loadProtected()
	return inAny(real, protected)
}

// isFilesystemRoot is "/" or a drive root such as "C:\".
func isFilesystemRoot(real string) bool {
	return filepath.Dir(real) == real
}

func systemDrive() string {
	if runtime.GOOS != "windows" {
		return ""
	}
	d := os.Getenv("SystemDrive")
	if d == "" {
		d = "C:"
	}
	return strings.ToUpper(strings.TrimSuffix(d, `\`)) + `\`
}

// Shareable reports whether a resolved folder may become an approved folder. Refused: the
// companion's own folders and secret stores, system folders, "/" and the system drive's root,
// and any folder that contains one of those.
func Shareable(real string) error {
	loadProtected()
	if inAny(real, protected) || inAny(real, system) {
		return ErrProtected
	}
	if runtime.GOOS != "windows" && real == "/" {
		return ErrProtected
	}
	if runtime.GOOS == "windows" && isFilesystemRoot(real) && strings.EqualFold(real, systemDrive()) {
		return ErrProtected
	}
	for _, p := range system { // a parent of a system folder, such as C:\Users\..\
		if within(p, real) && !isFilesystemRoot(real) {
			return ErrProtected
		}
	}
	return nil
}

// Browsable reports whether the web app may list a folder when choosing what to share.
func Browsable(real string) bool {
	loadProtected()
	return !inAny(real, protected) && !inAny(real, system)
}
