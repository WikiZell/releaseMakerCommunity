//go:build !notray

package tray

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"fyne.io/systray"
	"github.com/ncruces/zenity"

	"releasemakercommunity/companion/internal/app"
	"releasemakercommunity/companion/internal/autostart"
	"releasemakercommunity/companion/internal/client"
	"releasemakercommunity/companion/internal/config"
	"releasemakercommunity/companion/internal/doctor"
	"releasemakercommunity/companion/internal/install"
	"releasemakercommunity/companion/internal/logfile"
	"releasemakercommunity/companion/internal/tools"
	"releasemakercommunity/companion/internal/update"
	"releasemakercommunity/companion/internal/version"
)

// welcome sets up a computer that is not linked yet, entirely with dialogs: install the
// program (Windows), link it, download the tools, start at sign-in, choose a folder.
func (t *trayApp) welcome() {
	if !t.claim() {
		return
	}
	defer t.release()

	if install.Supported() && !install.Installed() {
		err := zenity.Question(
			"Welcome to ReleaseMaker Community.\n\n"+
				"Install the companion on this computer? It is copied to\n"+install.Dir()+",\n"+
				"gets a Start menu entry and keeps itself up to date there.\n"+
				"You can delete the downloaded files afterwards.",
			zenity.Title(title), zenity.OKLabel("Install"), zenity.CancelLabel("Run from here"))
		if err == nil {
			tray, err := install.Install()
			if err != nil {
				t.log.Printf("install: %v", err)
				_ = zenity.Error("Installing failed:\n"+err.Error()+"\n\nThe companion keeps running from here.",
					zenity.Title(title))
			} else {
				t.log.Printf("installed to %s", install.Dir())
				t.mu.Lock()
				t.relaunch = tray
				t.mu.Unlock()
				systray.Quit() // the installed copy starts and goes on with the setup
				return
			}
		}
	}

	previous := ""
	if cfg, err := config.Load(); err == nil {
		previous = cfg.Server // linked before: offer the same server
	}
	server, ok := t.askServer(previous, "Server address (ask your administrator):")
	if !ok {
		t.notLinkedYet()
		return
	}
	name, err := zenity.Entry("Name of this computer on the website:",
		zenity.Title(title), zenity.EntryText(app.DefaultDeviceName()))
	if err != nil {
		t.notLinkedYet()
		return
	}
	linked, ok := t.pairWith(server, strings.TrimSpace(name))
	if !ok {
		return
	}

	if missing := app.MissingTools(); len(missing) > 0 {
		if zenity.Question(
			fmt.Sprintf("Linked to the account %s.\n\nThe companion needs %s. Download them now from their publishers? "+
				"(about 125 MB, checksum-verified)", linked.Username, strings.Join(missing, ", ")),
			zenity.Title(title), zenity.OKLabel("Download"), zenity.CancelLabel("Later")) == nil {
			t.installToolsWithDialog()
		}
	}

	startup, _ := autostart.Current()
	if !startup.Enabled && zenity.Question("Start the companion when you sign in to this computer?\n\n"+
		"It works only while it runs.", zenity.Title(title),
		zenity.OKLabel("Start at sign-in"), zenity.CancelLabel("Not now")) == nil {
		if _, err := autostart.Enable(autostart.Tray); err == nil {
			t.loginItem.Check()
		} else {
			_ = zenity.Error("Start at sign-in: "+err.Error(), zenity.Title(title))
		}
	}

	if zenity.Question("All set.\n\nThe website only sees folders you share. Share one now?\n"+
		"(You can do it later from the icon: Approved folders → Add folder…)",
		zenity.Title(title), zenity.OKLabel("Choose a folder"), zenity.CancelLabel("Later")) == nil {
		t.doAddRoot()
	}
}

func (t *trayApp) notLinkedYet() {
	_ = zenity.Info("The companion is not linked yet.\n\nLink it any time from its icon in the notification area: "+
		"Link account…", zenity.Title(title))
}

// askServer asks for the server's address until it answers (or the user cancels).
func (t *trayApp) askServer(start, prompt string) (string, bool) {
	if start == "" {
		start = "https://"
	}
	for {
		raw, err := zenity.Entry(prompt, zenity.Title(title), zenity.EntryText(start))
		if err != nil {
			return "", false
		}
		if strings.TrimSpace(raw) == "" || strings.TrimSpace(raw) == "https://" {
			_ = zenity.Warning("Type the server's address, for example https://releasemaker.example.com",
				zenity.Title(title))
			continue
		}
		server, err := config.NormalizeServer(strings.TrimSpace(raw))
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			_, err = client.ServerVersion(ctx, server)
			cancel()
		}
		if err == nil {
			return server, true
		}
		t.log.Printf("server %q: %v", raw, err)
		_ = zenity.Error("Cannot reach a ReleaseMaker server at\n"+raw+"\n\n"+err.Error()+
			"\n\nCheck the address and try again.", zenity.Title(title))
		start = raw
	}
}

// pairWith links the computer: the code is shown here and the website's Devices page opens.
func (t *trayApp) pairWith(server, name string) (*config.Config, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 11*time.Minute)
	defer cancel()
	// The code stays on screen in a window that closes by itself once the website approves it;
	// its Cancel button stops the linking.
	var mu sync.Mutex
	var dlg zenity.ProgressDialog
	defer func() {
		mu.Lock()
		if dlg != nil {
			_ = dlg.Close()
		}
		mu.Unlock()
	}()
	t.setStatus("Waiting for a code…")
	linked, err := app.Pair(ctx, server, name, func(code, url string) {
		t.setStatus("Code: " + code)
		t.log.Printf("pairing with %s, code shown", server)
		openURL(url)
		d, derr := zenity.Progress(zenity.Title(title), zenity.Pulsate())
		if derr != nil {
			go func() { _ = zenity.Info("Pairing code: "+code, zenity.Title(title)) }()
			return
		}
		_ = d.Text(fmt.Sprintf("Pairing code:  %s\n\nIn the browser: sign in, open Devices and enter the code.", code))
		mu.Lock()
		dlg = d
		mu.Unlock()
		go func() {
			<-d.Done()
			cancel() // the user pressed Cancel (or linking finished and the window closed)
		}()
	})
	if err != nil {
		if errors.Is(err, context.Canceled) {
			t.log.Printf("pairing cancelled")
			t.refreshAll()
			return nil, false
		}
		t.log.Printf("pairing failed: %v", err)
		t.refreshAll()
		_ = zenity.Error("Linking failed:\n"+err.Error(), zenity.Title(title))
		return nil, false
	}
	t.log.Printf("linked to %s as %s (account %s)", linked.Server, linked.DeviceName, linked.Username)
	t.refreshAll()
	go t.startAgent()
	return linked, true
}

// installToolsWithDialog downloads the tools with a progress window.
func (t *trayApp) installToolsWithDialog() {
	dlg, err := zenity.Progress(zenity.Title(title), zenity.NoCancel())
	if err != nil {
		dlg = nil
	}
	if dlg != nil {
		_ = dlg.Text("Downloading the tools…")
	}
	var last time.Time
	_, err = app.InstallTools(context.Background(), false, func(pkg tools.Package, done, total int64) {
		if dlg == nil || time.Since(last) < 300*time.Millisecond {
			return
		}
		last = time.Now()
		if total > 0 {
			_ = dlg.Value(int(done * 100 / total))
			_ = dlg.Text(fmt.Sprintf("Downloading %s… %d of %d MB", pkg.ID, done>>20, total>>20))
		}
	})
	if dlg != nil {
		_ = dlg.Close()
	}
	t.refreshTools()
	if err != nil {
		t.log.Printf("tools: %v", err)
		_ = zenity.Error("Installing the tools failed:\n"+err.Error()+
			"\n\nTry again from Local tools → Install tools.", zenity.Title(title))
		return
	}
	t.log.Printf("tools installed")
	t.notifyAgent(true)
}

// notifyAgent tells the server about a change made on this computer; restart reconnects so
// the tools list is sent again.
func (t *trayApp) notifyAgent(restart bool) {
	if restart {
		go t.startAgent()
		return
	}
	t.mu.Lock()
	ag := t.ag
	t.mu.Unlock()
	if ag != nil {
		ag.SettingsChanged()
	}
}

func (t *trayApp) toggleWebRoots() {
	cfg, err := config.Load()
	if err != nil {
		return
	}
	cfg.LocalOnly = t.webRoots.Checked() // checked → it was allowed → lock it
	if err := config.Save(cfg); err != nil {
		_ = zenity.Error(err.Error(), zenity.Title(title))
		return
	}
	if cfg.LocalOnly {
		t.webRoots.Uncheck()
	} else {
		t.webRoots.Check()
	}
	t.log.Printf("website may remove folders: %v", !cfg.LocalOnly)
	t.notifyAgent(false)
}

// showDetails shows everything `rmc-companion status` and `doctor` print.
func (t *trayApp) showDetails() {
	cfg, _ := config.Load()
	if cfg == nil {
		cfg = &config.Config{}
	}
	t.mu.Lock()
	status := t.statusText
	t.mu.Unlock()
	var b strings.Builder
	fmt.Fprintf(&b, "Companion %s\nStatus: %s\n\n", version.Version, status)
	if cfg.Linked() {
		fmt.Fprintf(&b, "Server: %s\nAccount: %s\nThis computer: %s\n\n", cfg.Server, cfg.Username, cfg.DeviceName)
	} else {
		b.WriteString("Not linked to an account.\n\n")
	}
	fmt.Fprintf(&b, "Approved folders (%d):\n", len(cfg.Roots))
	for _, r := range cfg.Roots {
		fmt.Fprintf(&b, "  %s\n", r.Path)
	}
	if cfg.LocalOnly {
		b.WriteString("The website cannot change them.\n")
	} else {
		b.WriteString("The website may stop sharing them, never add one.\n")
	}
	if cfg.ExportPath != "" {
		fmt.Fprintf(&b, "Export folder: %s\n", cfg.ExportPath)
	}
	b.WriteString("\nTools:\n")
	for _, st := range doctor.Run(context.Background()) {
		if st.OK() {
			fmt.Fprintf(&b, "  %s %s\n", st.Name, shorten(st.Version, 30))
		} else {
			fmt.Fprintf(&b, "  %s: missing\n", st.Name)
		}
	}
	startup, _ := autostart.Current()
	fmt.Fprintf(&b, "\nStart at sign-in: %s\nAutomatic updates: %s\n", onOff(startup.Enabled), onOff(cfg.AutoUpdates()))
	if why := update.Blocked(); why != "" {
		fmt.Fprintf(&b, "Cannot update itself: %s\n", why)
	}
	program, _ := install.Running()
	settings, _ := config.Dir()
	data, _ := config.DataDir()
	fmt.Fprintf(&b, "\nProgram: %s\nSettings: %s\nTools folder: %s\n", program, settings, data)
	err := zenity.Info(b.String(), zenity.Title(title+" — details"), zenity.ExtraButton("Open settings folder"))
	if errors.Is(err, zenity.ErrExtraButton) {
		openURL(settings)
	}
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// doRemove undoes everything the companion set up on this computer.
func (t *trayApp) doRemove() {
	if !t.claim() {
		return
	}
	defer t.release()
	if zenity.Question("Remove the companion from this computer?\n\n"+
		"It forgets its link to your account, stops starting at sign-in"+
		removalExtra()+".\n\nTo revoke it on the server as well, unlink it on the website (Devices).",
		zenity.Title(title), zenity.OKLabel("Remove"), zenity.CancelLabel("Cancel"), zenity.DefaultCancel()) != nil {
		return
	}
	settings, _ := config.Dir()
	data, _ := config.DataDir()
	deleteData := zenity.Question("Also delete the downloaded tools and the companion's settings and log?\n\n"+
		data+"\n"+settings, zenity.Title(title), zenity.OKLabel("Delete them"), zenity.CancelLabel("Keep them")) == nil

	t.stopAgent()
	var problems []string
	if err := app.Unpair(); err != nil {
		problems = append(problems, "unlink: "+err.Error())
	}
	if err := autostart.Disable(); err != nil {
		problems = append(problems, "start at sign-in: "+err.Error())
	}
	if err := install.RemoveShortcut(); err != nil {
		problems = append(problems, "Start menu entry: "+err.Error())
	}
	var dirs, allowed []string
	if install.Installed() {
		dirs = append(dirs, install.Dir())
		allowed = append(allowed, install.Dir())
	}
	if deleteData {
		dirs = append(dirs, settings, data)
		allowed = append(allowed, settings, data)
	}
	t.log.Printf("removing from this computer (delete data: %v)", deleteData)
	if err := install.ScheduleRemoval(uniq(dirs), allowed); err != nil {
		problems = append(problems, err.Error())
	}
	msg := "The companion was removed from this computer."
	if !install.Installed() {
		if program, err := install.Running(); err == nil {
			msg += "\n\nIt ran from " + program + ": delete that folder yourself."
		}
	}
	if len(problems) > 0 {
		msg += "\n\nSome steps failed:\n" + strings.Join(problems, "\n")
	}
	_ = zenity.Info(msg, zenity.Title(title))
	systray.Quit()
}

func removalExtra() string {
	if install.Supported() {
		return ", loses its Start menu entry and its program folder is deleted"
	}
	return ""
}

func uniq(list []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range list {
		key := strings.ToLower(s)
		if s != "" && !seen[key] {
			seen[key] = true
			out = append(out, s)
		}
	}
	return out
}

// logPath is used by the menu; kept here so the log location lives in one place.
func logPath() string {
	p, err := logfile.Path()
	if err != nil {
		return ""
	}
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}
