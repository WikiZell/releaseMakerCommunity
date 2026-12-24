// Package cli implements the rmc-companion command line.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"time"

	"releasemakercommunity/companion/internal/agent"
	"releasemakercommunity/companion/internal/app"
	"releasemakercommunity/companion/internal/autostart"
	"releasemakercommunity/companion/internal/client"
	"releasemakercommunity/companion/internal/config"
	"releasemakercommunity/companion/internal/doctor"
	"releasemakercommunity/companion/internal/instance"
	"releasemakercommunity/companion/internal/roots"
	"releasemakercommunity/companion/internal/secret"
	"releasemakercommunity/companion/internal/tools"
	"releasemakercommunity/companion/internal/tray"
	"releasemakercommunity/companion/internal/update"
	"releasemakercommunity/companion/internal/version"
)

const usage = `rmc-companion - ReleaseMakerCommunity local companion

Usage:
  rmc-companion <command> [flags]

Commands:
  setup <server-url> [--name N] link, install the tools, start at sign-in: then use the web app
  pair <server-url> [--name N]  link this computer to your account (shows a code)
  unpair                        forget this computer's link
  status                        show the link, the approved folders and the tools
  run                           stay connected and run jobs (headless, Ctrl-C to stop)
  tray                          same as run, with an icon in the system tray / taskbar
  roots list                    folders the web app may read on this computer
  roots add <path> [--name N]   approve a folder
  roots remove <id|path>        stop sharing a folder
  roots lock | unlock           forbid / allow removing folders from the web app (default: allowed)
  export-folder [path | clear]  show, choose or clear the folder exported releases go to
  deps install [--force]        download ffmpeg, ffprobe and MediaInfo (checksum-verified)
  deps status | doctor [--json] check ffmpeg, ffprobe and MediaInfo
  autostart on [--headless]     start at sign-in (tray icon, or the agent when headless)
  autostart off | status        stop starting at sign-in / show the start-up entry
  update [--check] [VERSION]    install the server's version (or the latest release); signed
                                by the project, never older than this one
  autoupdate on | off | status  follow the server's version on its own (default: on)
  version                       print the version
`

// RunTray is replaceable in tests.
var RunTray = tray.Run

// Run executes the command line and returns the process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		if openedFromExplorer() {
			// Double-clicked in Explorer: what the user wants is the companion, not its help.
			if err := startTray(); err == nil {
				return 0
			}
		}
		fmt.Fprint(stderr, usage)
		return 2
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "version", "--version", "-v":
		fmt.Fprintf(stdout, "rmc-companion %s\n", version.Version)
		return 0
	case "help", "--help", "-h":
		fmt.Fprint(stdout, usage)
		return 0
	case "doctor":
		return runDoctor(rest, stdout, stderr)
	case "deps":
		return runDeps(rest, stdout, stderr)
	case "tray":
		if !tray.Available {
			fmt.Fprintln(stderr, "tray: this is a headless build (built with -tags notray); use `run`")
			return 2
		}
		RunTray()
		return 0
	case "pair":
		return runPair(rest, stdout, stderr)
	case "setup":
		return runSetup(rest, stdout, stderr)
	case "unpair":
		if err := app.Unpair(); err != nil {
			fmt.Fprintln(stderr, "unpair:", err)
			return 1
		}
		fmt.Fprintln(stdout, "This computer is no longer linked. To revoke it on the server too, remove it from Devices on the web.")
		return 0
	case "status":
		return runStatus(stdout, stderr)
	case "run":
		return runAgent(stdout, stderr)
	case "roots":
		return runRoots(rest, stdout, stderr)
	case "export-folder":
		return runExportFolder(rest, stdout, stderr)
	case "autostart":
		return runAutostart(rest, stdout, stderr)
	case "update":
		return runUpdate(rest, stdout, stderr)
	case "autoupdate":
		return runAutoUpdate(rest, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n%s", cmd, usage)
		return 2
	}
}

func interruptible() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt)
}

// ------------------------------------------------------------------ doctor

func runDoctor(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	results := doctor.Run(context.Background())
	allOK := true
	for _, st := range results {
		allOK = allOK && st.OK()
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(results)
	} else {
		for _, st := range results {
			if st.OK() {
				fmt.Fprintf(stdout, "ok      %-10s %s  %s  (%s)\n", st.Name, st.Path, st.Version, st.Source)
			} else {
				fmt.Fprintf(stdout, "MISSING %-10s run `rmc-companion deps install`\n", st.Name)
			}
		}
	}
	if allOK {
		return 0
	}
	return 1
}

func runDeps(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "status" {
		return runDoctor(nil, stdout, stderr)
	}
	if args[0] != "install" {
		fmt.Fprintln(stderr, "usage: rmc-companion deps install [--force] | deps status")
		return 2
	}
	fs := flag.NewFlagSet("deps install", flag.ContinueOnError)
	fs.SetOutput(stderr)
	force := fs.Bool("force", false, "download again even if the tools are there")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	ctx, stop := interruptible()
	defer stop()
	var last time.Time
	progress := func(pkg tools.Package, done, total int64) {
		if time.Since(last) < 500*time.Millisecond && done < total {
			return
		}
		last = time.Now()
		pct := ""
		if total > 0 {
			pct = fmt.Sprintf(" %3d%%", done*100/total)
		}
		fmt.Fprintf(stdout, "\r%-24s %7.1f MB%s", pkg.ID, float64(done)/1e6, pct)
	}
	installed, err := app.InstallTools(ctx, *force, progress)
	fmt.Fprintln(stdout)
	if err != nil {
		fmt.Fprintln(stderr, "deps install:", err)
		return 1
	}
	if len(installed) == 0 {
		fmt.Fprintln(stdout, "Tools already installed.")
	} else {
		fmt.Fprintln(stdout, "Installed:", strings.Join(installed, ", "))
	}
	return runDoctor(nil, stdout, stderr)
}

// -------------------------------------------------------------------- link

func runPair(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("pair", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "", "name of this computer on the web (default: host name)")
	// Accept "pair URL --name X" as well as "pair --name X URL".
	var positional []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return 2
		}
		args = fs.Args()
		if len(args) > 0 {
			positional = append(positional, args[0])
			args = args[1:]
		}
	}
	if len(positional) != 1 {
		fmt.Fprintln(stderr, "usage: rmc-companion pair <server-url> [--name NAME]")
		return 2
	}
	ctx, stop := interruptible()
	defer stop()
	cfg, err := app.Pair(ctx, positional[0], *name, func(code, url string) {
		fmt.Fprintf(stdout, "\n  Code:  %s\n\n  Sign in at %s, open Devices and enter the code.\n  Waiting... (Ctrl-C to stop)\n\n", code, url)
	})
	if err != nil {
		fmt.Fprintln(stderr, "pair:", err)
		return 1
	}
	fmt.Fprintf(stdout, "Linked as %q to %s (account %s).\n", cfg.DeviceName, cfg.Server, cfg.Username)
	if len(cfg.Roots) == 0 {
		fmt.Fprintln(stdout, "Next: choose the folders to share: rmc-companion roots add <path>")
	}
	if missing := app.MissingTools(); len(missing) > 0 {
		fmt.Fprintf(stdout, "Missing tools: %s. Run `rmc-companion deps install`.\n", strings.Join(missing, ", "))
	}
	return 0
}

// runSetup does everything that must happen on this computer once: link it, download the
// tools and start the companion at sign-in. Everything else is done from the web app.
func runSetup(args []string, stdout, stderr io.Writer) int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(stderr, "setup:", err)
		return 1
	}
	if !cfg.Linked() {
		if code := runPair(args, stdout, stderr); code != 0 {
			return code
		}
	} else {
		fmt.Fprintf(stdout, "Already linked to %s as %q.\n", cfg.Server, cfg.DeviceName)
	}
	if missing := app.MissingTools(); len(missing) == 0 {
		fmt.Fprintln(stdout, "Tools: ffmpeg, ffprobe and MediaInfo found.")
	} else if code := runDeps([]string{"install"}, stdout, stderr); code != 0 {
		fmt.Fprintln(stdout, "The tools can be installed later from the web app's Devices page.")
	}
	mode := autostart.Headless
	if tray.Available && runtime.GOOS != "linux" || tray.Available && os.Getenv("DISPLAY")+os.Getenv("WAYLAND_DISPLAY") != "" {
		mode = autostart.Tray
	}
	if _, err := autostart.Enable(mode); err != nil {
		fmt.Fprintln(stderr, "setup: start at sign-in:", err)
		return 1
	}
	fmt.Fprintln(stdout, "The companion now starts at sign-in.")
	if mode == autostart.Headless && runtime.GOOS == "linux" {
		fmt.Fprintln(stdout, "Start it now: systemctl --user enable --now rmc-companion")
	} else {
		fmt.Fprintln(stdout, "Start it now: rmc-companion run (or sign out and in again).")
	}
	fmt.Fprintln(stdout, "Share folders with `rmc-companion roots add <path>` or the tray icon; everything else is on the website.")
	return 0
}

func runStatus(stdout, stderr io.Writer) int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(stderr, "status:", err)
		return 1
	}
	code := 0
	if !cfg.Linked() {
		fmt.Fprintln(stdout, "Link:    not linked (run `rmc-companion pair <server-url>`)")
		code = 1
	} else {
		fmt.Fprintf(stdout, "Server:  %s\nDevice:  %s (%s)\n", cfg.Server, cfg.DeviceName, cfg.DeviceID)
		token, _ := secret.Load(cfg.Server)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		me, err := client.GetMe(ctx, cfg.Server, token)
		cancel()
		switch {
		case err == nil:
			fmt.Fprintf(stdout, "Account: %s (server %s)\n", me.Username, me.ServerVersion)
		case errors.Is(err, client.ErrUnauthorized):
			fmt.Fprintln(stdout, "Account: this computer was unlinked on the server; pair it again")
			code = 1
		default:
			fmt.Fprintf(stdout, "Account: server not reachable (%v)\n", err)
			code = 1
		}
	}
	fmt.Fprintln(stdout, "Folders:")
	printRoots(stdout, cfg)
	if cfg.ExportPath != "" {
		fmt.Fprintln(stdout, "Export folder:", cfg.ExportPath)
	}
	fmt.Fprintln(stdout, "Tools:")
	if runDoctor(nil, stdout, stderr) != 0 {
		code = 1
	}
	return code
}

func runAgent(stdout, stderr io.Writer) int {
	logf := func(format string, a ...any) {
		fmt.Fprintf(stdout, "%s %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, a...))
	}
	release, err := instance.Acquire(15 * time.Second)
	if err != nil {
		fmt.Fprintln(stderr, "run:", err, "(the tray icon or another `rmc-companion run`)")
		return 1
	}
	defer release()
	ag, cfg, err := app.NewAgent(logf, func(s agent.State, detail string) {})
	if err != nil {
		fmt.Fprintln(stderr, "run:", err)
		return 1
	}
	if len(cfg.Roots) == 0 {
		fmt.Fprintln(stdout, "No folder approved yet: rmc-companion roots add <path>")
	}
	ag.OnActivity = func(list []agent.Activity) { logf("activity: %s", agent.Summary(list)) }
	lastUpdate := agent.UpdateState("")
	ag.OnUpdate = func(u agent.UpdateInfo) {
		if u.State != lastUpdate {
			lastUpdate = u.State
			if u.State != "" {
				logf("update %s: %s %s", u.Target, u.State, u.Error)
			}
		}
	}
	ctx, stop := interruptible()
	defer stop()
	if missing := app.MissingTools(); len(missing) > 0 {
		logf("missing tools: %s, downloading them", strings.Join(missing, ", "))
		if installed, err := app.InstallTools(ctx, false, nil); err != nil {
			logf("tools not installed (%v): install them from the web app's Devices page", err)
		} else if len(installed) > 0 {
			logf("installed %s", strings.Join(installed, ", "))
		}
	}
	logf("connecting to %s as %s", cfg.Server, cfg.DeviceName)
	err = ag.Run(ctx)
	if err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(stderr, "run:", err)
		return 1
	}
	return 0
}

// ------------------------------------------------------------------- roots

func printRoots(w io.Writer, cfg *config.Config) {
	if len(cfg.Roots) == 0 {
		fmt.Fprintln(w, "  (none)")
		return
	}
	for _, r := range cfg.Roots {
		state := ""
		if info, err := os.Stat(r.Path); err != nil || !info.IsDir() {
			state = "  [missing]"
		}
		fmt.Fprintf(w, "  %-11s %-20s %s%s\n", r.ID, r.Name, r.Path, state)
	}
}

func runRoots(args []string, stdout, stderr io.Writer) int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(stderr, "roots:", err)
		return 1
	}
	if len(args) == 0 || args[0] == "list" {
		printRoots(stdout, cfg)
		return 0
	}
	switch args[0] {
	case "add":
		fs := flag.NewFlagSet("roots add", flag.ContinueOnError)
		fs.SetOutput(stderr)
		name := fs.String("name", "", "label shown on the web")
		var positional []string
		rest := args[1:]
		for len(rest) > 0 {
			if err := fs.Parse(rest); err != nil {
				return 2
			}
			rest = fs.Args()
			if len(rest) > 0 {
				positional = append(positional, rest[0])
				rest = rest[1:]
			}
		}
		if len(positional) != 1 {
			fmt.Fprintln(stderr, "usage: rmc-companion roots add <path> [--name NAME]")
			return 2
		}
		root, err := roots.Add(cfg, positional[0], *name)
		if err != nil {
			fmt.Fprintln(stderr, "roots add:", err)
			return 1
		}
		if err := config.Save(cfg); err != nil {
			fmt.Fprintln(stderr, "roots add:", err)
			return 1
		}
		fmt.Fprintf(stdout, "Approved %s (%s): the web app can now read files in this folder.\n", root.Path, root.ID)
		return 0
	case "remove", "rm":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "usage: rmc-companion roots remove <id|path>")
			return 2
		}
		if !roots.Remove(cfg, args[1]) {
			fmt.Fprintf(stderr, "roots remove: no approved folder matches %q\n", args[1])
			return 1
		}
		if err := config.Save(cfg); err != nil {
			fmt.Fprintln(stderr, "roots remove:", err)
			return 1
		}
		fmt.Fprintln(stdout, "Removed.")
		return 0
	case "lock", "unlock":
		cfg.LocalOnly = args[0] == "lock"
		if err := config.Save(cfg); err != nil {
			fmt.Fprintln(stderr, "roots:", err)
			return 1
		}
		if cfg.LocalOnly {
			fmt.Fprintln(stdout, "Locked: the web app cannot remove approved folders.")
		} else {
			fmt.Fprintln(stdout, "Unlocked: the web app may stop sharing a folder (it can never add one).")
		}
		return 0
	}
	fmt.Fprintln(stderr, "usage: rmc-companion roots list|add|remove|lock|unlock")
	return 2
}

func runExportFolder(args []string, stdout, stderr io.Writer) int {
	switch {
	case len(args) == 0:
		path, _ := app.ExportFolder()
		if path == "" {
			path = "(not chosen)"
		}
		fmt.Fprintln(stdout, path)
		return 0
	case len(args) > 1:
		fmt.Fprintln(stderr, "usage: rmc-companion export-folder [<path> | clear]")
		return 2
	}
	dir := args[0]
	if dir == "clear" {
		dir = ""
	}
	cfg, err := app.ChooseExportFolder(dir)
	if err != nil {
		fmt.Fprintln(stderr, "export-folder:", err)
		return 1
	}
	if cfg.ExportPath == "" {
		fmt.Fprintln(stdout, "No export folder.")
	} else {
		fmt.Fprintf(stdout, "Exported releases go to %s (the folder is approved).\n", cfg.ExportPath)
	}
	return 0
}

// --------------------------------------------------------------- autostart

func runAutostart(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		args = []string{"status"}
	}
	switch args[0] {
	case "on":
		fs := flag.NewFlagSet("autostart on", flag.ContinueOnError)
		fs.SetOutput(stderr)
		headless := fs.Bool("headless", !tray.Available, "start the agent without the tray icon")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		mode := autostart.Tray
		if *headless {
			mode = autostart.Headless
		}
		st, err := autostart.Enable(mode)
		if err != nil {
			fmt.Fprintln(stderr, "autostart:", err)
			return 1
		}
		fmt.Fprintf(stdout, "Starts at sign-in: %s\n  %s\n", st.Command, st.Where)
		if mode == autostart.Headless && runtime.GOOS == "linux" {
			fmt.Fprintln(stdout, "Enable it with: systemctl --user enable --now rmc-companion")
		}
		return 0
	case "off":
		if err := autostart.Disable(); err != nil {
			fmt.Fprintln(stderr, "autostart:", err)
			return 1
		}
		fmt.Fprintln(stdout, "No longer starts at sign-in.")
		return 0
	case "status":
		st, err := autostart.Current()
		if err != nil {
			fmt.Fprintln(stderr, "autostart:", err)
			return 1
		}
		if st.Enabled {
			fmt.Fprintf(stdout, "Starts at sign-in (%s)\n", st.Where)
		} else {
			fmt.Fprintln(stdout, "Does not start at sign-in.")
		}
		return 0
	default:
		fmt.Fprintf(stderr, "unknown autostart command %q\n", args[0])
		return 2
	}
}

func runUpdate(args []string, stdout, stderr io.Writer) int {
	check := false
	target := ""
	for _, a := range args {
		switch {
		case a == "--check":
			check = true
		case strings.HasPrefix(a, "-"):
			fmt.Fprintln(stderr, "usage: rmc-companion update [--check] [VERSION]")
			return 2
		default:
			target = strings.TrimPrefix(a, "v")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	source := "the command line"
	if target == "" {
		// Follow the linked server's version; without a link, the latest release.
		if cfg, err := config.Load(); err == nil && cfg.Server != "" {
			if v, err := client.ServerVersion(ctx, cfg.Server); err == nil && v != "" {
				target, source = v, "the server"
			}
		}
	}
	if target == "" {
		v, err := update.Latest(ctx)
		if err != nil {
			fmt.Fprintln(stderr, "update:", err)
			return 1
		}
		target, source = v, "the latest release"
	}
	fmt.Fprintf(stdout, "This companion: %s. Version from %s: %s.\n", version.Version, source, target)
	if !update.Newer(target, version.Version) {
		fmt.Fprintln(stdout, "Up to date.")
		return 0
	}
	if check {
		fmt.Fprintln(stdout, "An update is available: run \"rmc-companion update\".")
		return 0
	}
	if why := update.Blocked(); why != "" {
		fmt.Fprintln(stderr, "update:", why)
		return 1
	}
	last := -1
	err := update.Install(ctx, target, func(done, total int64) {
		if total > 0 {
			if pct := int(done * 100 / total); pct/10 != last/10 {
				last = pct
				fmt.Fprintf(stdout, "  %d%%\n", pct)
			}
		}
	})
	if err != nil {
		fmt.Fprintln(stderr, "update:", err)
		return 1
	}
	fmt.Fprintf(stdout, "Updated to %s. A running companion (tray or service) picks it up when it restarts.\n", target)
	return 0
}

func runAutoUpdate(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: rmc-companion autoupdate on|off|status")
		return 2
	}
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(stderr, "autoupdate:", err)
		return 1
	}
	switch args[0] {
	case "on", "off":
		cfg.ManualUpdates = args[0] == "off"
		if err := config.Save(cfg); err != nil {
			fmt.Fprintln(stderr, "autoupdate:", err)
			return 1
		}
	case "status":
	default:
		fmt.Fprintln(stderr, "usage: rmc-companion autoupdate on|off|status")
		return 2
	}
	if cfg.AutoUpdates() {
		fmt.Fprintln(stdout, "Automatic updates: on (follows the server's version).")
	} else {
		fmt.Fprintln(stdout, "Automatic updates: off.")
	}
	if why := update.Blocked(); why != "" {
		fmt.Fprintln(stdout, "This copy cannot update itself:", why)
	}
	return 0
}
