// Package install copies the companion into its own program folder with a Start menu entry
// (Windows), so a user who only downloaded and opened the archive gets a proper install that
// can update itself, and removes it again.
package install

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Programs are the files the companion is made of.
var Programs = []string{"rmc-companion", "rmc-companion-tray"}

// Replaceable in tests.
var (
	executable     = os.Executable
	localAppData   = func() string { return os.Getenv("LOCALAPPDATA") }
	startMenu      = startMenuDir
	createShortcut = powershellShortcut
	runDetached    = func(cmd *exec.Cmd) error { return cmd.Start() }
)

// Supported reports whether this system gets a program folder and a Start menu entry.
func Supported() bool { return runtime.GOOS == "windows" }

// Dir is the companion's program folder: %LOCALAPPDATA%\Programs\ReleaseMakerCommunity.
func Dir() string {
	base := localAppData()
	if base == "" {
		return ""
	}
	return filepath.Join(base, "Programs", "ReleaseMakerCommunity")
}

// Running is the folder of the running program.
func Running() (string, error) {
	exe, err := executable()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return filepath.Dir(exe), nil
}

// Installed reports whether the companion runs from its program folder.
func Installed() bool {
	dir, err := Running()
	return err == nil && Dir() != "" && samePath(dir, Dir())
}

func samePath(a, b string) bool {
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func exeName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// Install copies the programs next to the running one into Dir and adds the Start menu
// entry. It returns the installed tray program, to start in place of this one.
func Install() (string, error) {
	if !Supported() {
		return "", errors.New("installing is only needed on Windows")
	}
	dst := Dir()
	if dst == "" {
		return "", errors.New("LOCALAPPDATA is not set")
	}
	src, err := Running()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return "", err
	}
	for _, name := range Programs {
		from := filepath.Join(src, exeName(name))
		if _, err := os.Stat(from); err != nil {
			return "", fmt.Errorf("%s is missing next to this program: extract the whole archive", exeName(name))
		}
		if err := copyFile(from, filepath.Join(dst, exeName(name))); err != nil {
			return "", err
		}
	}
	tray := filepath.Join(dst, exeName("rmc-companion-tray"))
	if err := os.MkdirAll(filepath.Dir(Shortcut()), 0o755); err != nil {
		return "", fmt.Errorf("start menu entry: %w", err)
	}
	if err := createShortcut(Shortcut(), tray, dst); err != nil {
		return "", fmt.Errorf("start menu entry: %w", err)
	}
	return tray, nil
}

// copyFile writes through a temporary file, so a half-copied program is never left behind.
func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := to + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, to); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replacing %s (is another copy of the companion running?): %w", filepath.Base(to), err)
	}
	return nil
}

// Shortcut is the Start menu entry.
func Shortcut() string {
	return filepath.Join(startMenu(), "ReleaseMaker Community.lnk")
}

func startMenuDir() string {
	return filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs")
}

// RemoveShortcut takes the Start menu entry away (nothing to do when there is none).
func RemoveShortcut() error {
	if !Supported() {
		return nil
	}
	err := os.Remove(Shortcut())
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func powershellShortcut(lnk, target, workdir string) error {
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	script := "$s = (New-Object -ComObject WScript.Shell).CreateShortcut(" + quote(lnk) + "); " +
		"$s.TargetPath = " + quote(target) + "; $s.WorkingDirectory = " + quote(workdir) + "; " +
		"$s.Description = 'ReleaseMaker Community companion'; $s.Save()"
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	hideWindow(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// ScheduleRemoval deletes folders a few seconds after this program has closed (a running
// program cannot delete itself). Only the companion's own folders are accepted.
func ScheduleRemoval(dirs []string, allowed []string) error {
	var keep []string
	for _, d := range dirs {
		if d == "" {
			continue
		}
		ok := false
		for _, a := range allowed {
			if a != "" && samePath(d, a) {
				ok = true
			}
		}
		if !ok || !strings.Contains(strings.ToLower(d), "releasemakercommunity") ||
			filepath.Dir(filepath.Clean(d)) == filepath.Clean(d) {
			return fmt.Errorf("refusing to remove %s", d)
		}
		keep = append(keep, filepath.Clean(d))
	}
	if len(keep) == 0 {
		return nil
	}
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		line := "ping -n 4 127.0.0.1 >nul"
		for _, d := range keep {
			line += ` & rmdir /s /q "` + d + `"`
		}
		cmd = exec.Command("cmd", "/c", line)
	} else {
		args := []string{"-c", `sleep 3; rm -rf -- "$@"`, "sh"}
		cmd = exec.Command("sh", append(args, keep...)...)
	}
	hideWindow(cmd)
	return runDetached(cmd)
}
