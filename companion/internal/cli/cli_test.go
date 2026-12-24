package cli

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"releasemakercommunity/companion/internal/config"
	"releasemakercommunity/companion/internal/doctor"
	"releasemakercommunity/companion/internal/tray"
)

func run(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Run(args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestVersion(t *testing.T) {
	code, out, _ := run("version")
	if code != 0 || !strings.HasPrefix(out, "rmc-companion ") {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

func TestNoArgsShowsUsage(t *testing.T) {
	code, _, errOut := run()
	if code != 2 || !strings.Contains(errOut, "Commands:") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
}

func TestDoctorMissingExitsOne(t *testing.T) {
	orig := doctor.Find
	t.Cleanup(func() { doctor.Find = orig })
	doctor.Find = func(string) (string, string) { return "", "" }
	code, out, _ := run("doctor")
	if code != 1 || !strings.Contains(out, "MISSING ffmpeg") || !strings.Contains(out, "deps install") {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

func TestDoctorJSONWhenFound(t *testing.T) {
	origL, origR := doctor.Find, doctor.RunVersion
	t.Cleanup(func() { doctor.Find, doctor.RunVersion = origL, origR })
	doctor.Find = func(n string) (string, string) { return "/bin/" + n, "managed" }
	doctor.RunVersion = func(context.Context, string, []string) (string, error) { return "v1", nil }
	code, out, _ := run("doctor", "--json")
	if code != 0 || !strings.Contains(out, `"path": "/bin/ffprobe"`) {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

func TestTrayCommandCallsTray(t *testing.T) {
	if !tray.Available {
		if code, _, errOut := run("tray"); code != 2 || !strings.Contains(errOut, "headless") {
			t.Fatalf("headless build: code=%d err=%q", code, errOut)
		}
		return
	}
	called := false
	orig := RunTray
	t.Cleanup(func() { RunTray = orig })
	RunTray = func() { called = true }
	if code, _, _ := run("tray"); code != 0 || !called {
		t.Fatalf("code=%d called=%v", code, called)
	}
}

func TestRootsAddListRemove(t *testing.T) {
	config.SetDir(t.TempDir())
	t.Cleanup(func() { config.SetDir("") })
	media := t.TempDir()
	if code, out, errOut := run("roots", "add", media, "--name", "Film"); code != 0 {
		t.Fatalf("add: code=%d out=%q err=%q", code, out, errOut)
	}
	_, out, _ := run("roots", "list")
	if !strings.Contains(out, "Film") {
		t.Fatalf("list: %q", out)
	}
	if code, _, _ := run("roots", "add", filepath.Join(media, "nope")); code != 1 {
		t.Fatal("adding a missing folder must fail")
	}
	if code, _, _ := run("roots", "remove", media); code != 0 {
		t.Fatal("remove failed")
	}
	if _, out, _ := run("roots"); !strings.Contains(out, "(none)") {
		t.Fatalf("after remove: %q", out)
	}
}

func TestRunWithoutLinkFailsClearly(t *testing.T) {
	config.SetDir(t.TempDir())
	t.Cleanup(func() { config.SetDir("") })
	code, _, errOut := run("run")
	if code != 1 || !strings.Contains(errOut, "rmc-companion pair") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
}

func TestPairRejectsPlainHTTP(t *testing.T) {
	config.SetDir(t.TempDir())
	t.Cleanup(func() { config.SetDir("") })
	code, _, errOut := run("pair", "http://example.com")
	if code != 1 || !strings.Contains(errOut, "https") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
}

func TestExportFolderIsApprovedAndCleared(t *testing.T) {
	config.SetDir(t.TempDir())
	t.Cleanup(func() { config.SetDir("") })
	dir := t.TempDir()
	if code, _, errOut := run("export-folder", dir); code != 0 {
		t.Fatalf("choose: %s", errOut)
	}
	cfg, err := config.Load()
	if err != nil || len(cfg.Roots) != 1 || cfg.ExportPath == "" || !cfg.ExportChanged {
		t.Fatalf("not saved and approved: %+v %v", cfg, err)
	}
	if code, _, _ := run("export-folder", filepath.Join(dir, "missing")); code != 1 {
		t.Fatal("a missing folder must be refused")
	}
	if code, out, _ := run("export-folder", "clear"); code != 0 || !strings.Contains(out, "No export folder") {
		t.Fatalf("clear: %s", out)
	}
	if cfg, _ = config.Load(); cfg.ExportPath != "" || len(cfg.Roots) != 1 {
		t.Fatalf("clearing keeps the folder approved: %+v", cfg)
	}
}
