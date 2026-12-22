package autostart

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsCommandQuotesThePath(t *testing.T) {
	got := windowsCommand(`C:\Program Files\RMC\rmc-companion.exe`, Tray)
	if got != `"C:\Program Files\RMC\rmc-companion.exe" tray` {
		t.Fatal(got)
	}
}

func TestDesktopEntryQuotesExec(t *testing.T) {
	entry := desktopEntry("/opt/My Apps/rmc-companion", Tray)
	if !strings.Contains(entry, "Exec=\"/opt/My Apps/rmc-companion\" tray\n") {
		t.Fatal(entry)
	}
	if !strings.Contains(desktopEntry("/usr/bin/rmc-companion", Tray), "Exec=/usr/bin/rmc-companion tray\n") {
		t.Fatal("plain path must stay unquoted")
	}
	if !strings.Contains(desktopQuote(`/x/$HOME/a"b`), `\$HOME`) {
		t.Fatal("dollar must be escaped")
	}
}

func TestSystemdUnitRunsTheAgent(t *testing.T) {
	unit := systemdUnit("/home/u/bin/rmc-companion")
	for _, want := range []string{"ExecStart=/home/u/bin/rmc-companion run", "Restart=on-failure", "WantedBy=default.target"} {
		if !strings.Contains(unit, want) {
			t.Fatalf("missing %q in\n%s", want, unit)
		}
	}
}

func TestLaunchAgentEscapesXML(t *testing.T) {
	plist := launchAgent("/Applications/R&M.app/Contents/MacOS/rmc-companion", Headless)
	if !strings.Contains(plist, "R&amp;M.app") || !strings.Contains(plist, "<string>run</string>") {
		t.Fatal(plist)
	}
	if !strings.Contains(plist, "<key>KeepAlive</key>\n\t<true/>") {
		t.Fatal("headless agent is kept alive")
	}
}

func TestUnknownModeIsRefused(t *testing.T) {
	if _, err := Enable(Mode("shell")); err == nil {
		t.Fatal("expected an error")
	}
}

func TestTrayBinaryIsPreferred(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "rmc-companion.exe")
	if trayBinary(exe) != "" {
		t.Fatal("no tray binary yet")
	}
	tray := filepath.Join(dir, "rmc-companion-tray.exe")
	if err := os.WriteFile(tray, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if trayBinary(exe) != tray || trayBinary(tray) != tray {
		t.Fatal("expected the tray binary")
	}
	if windowsCommand(tray, "") != `"`+tray+`"` {
		t.Fatal(windowsCommand(tray, ""))
	}
	if strings.Contains(launchAgent("/x/rmc-companion-tray", ""), "<string></string>") {
		t.Fatal("no empty argument")
	}
}
