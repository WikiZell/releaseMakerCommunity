package install

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func fake(t *testing.T) (src, local string, shortcuts *[]string) {
	t.Helper()
	src, local = t.TempDir(), t.TempDir()
	for _, name := range Programs {
		if err := os.WriteFile(filepath.Join(src, exeName(name)), []byte(name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	made := []string{}
	oldExe, oldLocal, oldShortcut, oldMenu := executable, localAppData, createShortcut, startMenu
	executable = func() (string, error) { return filepath.Join(src, exeName("rmc-companion-tray")), nil }
	localAppData = func() string { return local }
	startMenu = func() string { return filepath.Join(local, "menu") }
	createShortcut = func(lnk, target, _ string) error {
		made = append(made, lnk+" -> "+target)
		return nil
	}
	t.Cleanup(func() { executable, localAppData, createShortcut, startMenu = oldExe, oldLocal, oldShortcut, oldMenu })
	return src, local, &made
}

func TestInstallCopiesBothProgramsAndAddsTheShortcut(t *testing.T) {
	if !Supported() {
		t.Skip("Windows only")
	}
	_, local, made := fake(t)
	if Installed() {
		t.Fatal("running from the download folder counts as installed")
	}
	tray, err := Install()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(local, "Programs", "ReleaseMakerCommunity", "rmc-companion-tray.exe")
	if tray != want {
		t.Fatalf("tray = %s, want %s", tray, want)
	}
	for _, name := range Programs {
		data, err := os.ReadFile(filepath.Join(Dir(), exeName(name)))
		if err != nil || string(data) != name {
			t.Fatalf("%s not copied: %v", name, err)
		}
	}
	if len(*made) != 1 || !strings.HasSuffix((*made)[0], want) {
		t.Fatalf("shortcut: %v", *made)
	}
	// Installing again (an update of the download) replaces the files.
	if _, err := Install(); err != nil {
		t.Fatal(err)
	}
	executable = func() (string, error) { return want, nil }
	if !Installed() {
		t.Fatal("running from the program folder does not count as installed")
	}
}

func TestInstallNeedsTheWholeArchive(t *testing.T) {
	if !Supported() {
		t.Skip("Windows only")
	}
	src, _, _ := fake(t)
	_ = os.Remove(filepath.Join(src, exeName("rmc-companion")))
	if _, err := Install(); err == nil || !strings.Contains(err.Error(), "extract the whole archive") {
		t.Fatalf("got %v", err)
	}
}

func TestRemovalOnlyTouchesTheCompanionsFolders(t *testing.T) {
	var started []*exec.Cmd
	old := runDetached
	runDetached = func(cmd *exec.Cmd) error { started = append(started, cmd); return nil }
	t.Cleanup(func() { runDetached = old })

	own := filepath.Join(t.TempDir(), "ReleaseMakerCommunity")
	if err := ScheduleRemoval([]string{own}, []string{own}); err != nil {
		t.Fatal(err)
	}
	if len(started) != 1 || !strings.Contains(strings.Join(started[0].Args, " "), own) {
		t.Fatalf("removal command: %v", started)
	}
	home, _ := os.UserHomeDir()
	for _, bad := range []string{home, filepath.Join(t.TempDir(), "Other"), filepath.VolumeName(home) + string(filepath.Separator)} {
		if err := ScheduleRemoval([]string{bad}, []string{bad}); err == nil {
			t.Fatalf("%s accepted", bad)
		}
	}
	if err := ScheduleRemoval([]string{own}, []string{filepath.Join(own, "x")}); err == nil {
		t.Fatal("a folder outside the allowed list was accepted")
	}
	if runtime.GOOS == "windows" && len(started) != 1 {
		t.Fatalf("refused removals still ran: %d", len(started))
	}
}
