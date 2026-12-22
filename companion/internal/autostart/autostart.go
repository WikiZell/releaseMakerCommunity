// Package autostart starts the companion when the user signs in to their computer.
//
// Windows: a value under HKCU\Software\Microsoft\Windows\CurrentVersion\Run.
// macOS: a LaunchAgent in ~/Library/LaunchAgents.
// Linux: an XDG autostart entry for the tray, or a systemd user service when headless.
//
// Only the signed-in user's own start-up list is changed; nothing needs administrator rights.
package autostart

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Name is the entry's name in every start-up list.
const Name = "ReleaseMakerCommunity"

// Label is the LaunchAgent / systemd identifier.
const Label = "com.releasemakercommunity.companion"

// Mode is what runs at sign-in: the tray icon, or the headless agent.
type Mode string

const (
	Tray     Mode = "tray"
	Headless Mode = "run"
)

// Executable returns the companion's own path (symlinks resolved).
var Executable = func() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return exe, nil
}

// Status describes the current start-up entry.
type Status struct {
	Enabled bool   `json:"enabled"`
	Where   string `json:"where"`
	Command string `json:"command"`
}

// Enable adds (or replaces) the start-up entry for mode.
func Enable(mode Mode) (Status, error) {
	if mode != Tray && mode != Headless {
		return Status{}, fmt.Errorf("unknown mode %q", mode)
	}
	exe, err := Executable()
	if err != nil {
		return Status{}, err
	}
	if mode == Tray {
		// The tray build opens no console window (Windows) and needs no argument.
		if tray := trayBinary(exe); tray != "" {
			return enable(tray, "")
		}
	}
	return enable(exe, mode)
}

// trayBinary is rmc-companion-tray next to the companion, when it is installed.
func trayBinary(exe string) string {
	dir, name := filepath.Split(exe)
	ext := filepath.Ext(name)
	if strings.TrimSuffix(name, ext) == "rmc-companion-tray" {
		return exe
	}
	candidate := filepath.Join(dir, "rmc-companion-tray"+ext)
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
		return candidate
	}
	return ""
}

// command joins the program and its mode ("" for the tray binary).
func command(exe string, mode Mode) string {
	if mode == "" {
		return exe
	}
	return exe + " " + string(mode)
}

// Disable removes the start-up entry; it is not an error when there is none.
func Disable() error { return disable() }

// Current reports whether a start-up entry exists.
func Current() (Status, error) { return current() }

// windowsCommand quotes the program for the Run key: "C:\path\rmc-companion.exe" tray.
func windowsCommand(exe string, mode Mode) string {
	if mode == "" {
		return `"` + exe + `"`
	}
	return `"` + exe + `" ` + string(mode)
}

// desktopEntry is the XDG autostart file that opens the tray at sign-in.
func desktopEntry(exe string, mode Mode) string {
	return strings.Join([]string{
		"[Desktop Entry]",
		"Type=Application",
		"Name=" + Name + " companion",
		"Comment=Links this computer to ReleaseMakerCommunity",
		"Exec=" + strings.TrimSpace(desktopQuote(exe)+" "+string(mode)),
		"Terminal=false",
		"X-GNOME-Autostart-enabled=true",
		"",
	}, "\n")
}

// desktopQuote quotes an Exec path as the Desktop Entry specification asks.
func desktopQuote(path string) string {
	if !strings.ContainsAny(path, " \t\"'\\$`") {
		return path
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`)
	return `"` + r.Replace(path) + `"`
}

// systemdUnit is the user service that runs the headless agent at sign-in.
func systemdUnit(exe string) string {
	return strings.Join([]string{
		"[Unit]",
		"Description=" + Name + " companion",
		"After=network-online.target",
		"",
		"[Service]",
		"ExecStart=" + systemdQuote(exe) + " run",
		"Restart=on-failure",
		"RestartSec=10",
		"",
		"[Install]",
		"WantedBy=default.target",
		"",
	}, "\n")
}

func systemdQuote(path string) string {
	if !strings.ContainsAny(path, " \t\"'\\") {
		return path
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + r.Replace(path) + `"`
}

// launchAgent is the macOS LaunchAgent property list.
func launchAgent(exe string, mode Mode) string {
	esc := func(s string) string {
		r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
		return r.Replace(s)
	}
	keepAlive := "<false/>"
	if mode == Headless {
		keepAlive = "<true/>"
	}
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + Label + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + esc(exe) + `</string>
` + modeArg(mode) + `	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	` + keepAlive + `
	<key>ProcessType</key>
	<string>Interactive</string>
</dict>
</plist>
`
}

func modeArg(mode Mode) string {
	if mode == "" {
		return ""
	}
	return "\t\t<string>" + string(mode) + "</string>\n"
}

// writeFile writes atomically so a half-written entry never stays behind.
func writeFile(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Home is replaceable in tests.
var Home = os.UserHomeDir
