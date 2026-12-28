//go:build !notray

// Package tray shows the companion in the system tray / taskbar notification area and runs
// the same connection loop as `rmc-companion run`.
package tray

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"fyne.io/systray"
	"github.com/ncruces/zenity"

	"releasemakercommunity/companion/internal/agent"
	"releasemakercommunity/companion/internal/app"
	"releasemakercommunity/companion/internal/assets"
	"releasemakercommunity/companion/internal/autostart"
	"releasemakercommunity/companion/internal/client"
	"releasemakercommunity/companion/internal/config"
	"releasemakercommunity/companion/internal/doctor"
	"releasemakercommunity/companion/internal/instance"
	"releasemakercommunity/companion/internal/logfile"
	"releasemakercommunity/companion/internal/roots"
	"releasemakercommunity/companion/internal/tools"
	"releasemakercommunity/companion/internal/update"
	"releasemakercommunity/companion/internal/version"
)

// Available reports whether this build includes the tray.
const Available = true

const title = "ReleaseMaker Community"
const maxRootItems = 12
const maxActivityItems = 5

// Run shows the tray icon and blocks until the user chooses Quit.
func Run() {
	release, err := instance.Acquire(3 * time.Second) // a restarting copy has already let go
	if err != nil {
		if errors.Is(err, instance.ErrRunning) {
			_ = zenity.Info("The companion is already running.\n\nLook for its icon in the notification area, "+
				"next to the clock (it may be behind the ^ arrow).", zenity.Title(title))
		} else {
			_ = zenity.Error(err.Error(), zenity.Title(title))
		}
		return
	}
	t := &trayApp{log: logfile.Open()}
	t.log.Printf("companion %s started", version.Version)
	systray.Run(t.ready, t.stopAgent)
	release()
	switch {
	case t.relaunch != "":
		// Installed into its program folder: that copy takes over.
		if err := exec.Command(t.relaunch).Start(); err != nil {
			t.log.Printf("starting %s: %v", t.relaunch, err)
		}
	case t.restartAfterQuit:
		// The icon is gone: start the updated program in place of this one.
		_ = update.Restart()
	}
}

type trayApp struct {
	mu                                 sync.Mutex
	stop                               context.CancelFunc
	busy                               bool
	status                             *systray.MenuItem
	pair                               *systray.MenuItem
	unpair                             *systray.MenuItem
	openWeb                            *systray.MenuItem
	rootItems                          []*systray.MenuItem
	noRoots                            *systray.MenuItem
	exportNow, exportOpen, exportClear *systray.MenuItem
	toolItems                          map[string]*systray.MenuItem
	installItem                        *systray.MenuItem
	statusText                         string
	activity                           *systray.MenuItem
	activityRow                        []*systray.MenuItem
	ag                                 *agent.Agent
	updStatus                          *systray.MenuItem
	updNow                             *systray.MenuItem
	// set before systray.Quit when an update was installed
	restartAfterQuit bool
	// the installed tray program to start once this one has closed
	relaunch  string
	log       *logfile.Log
	loginItem *systray.MenuItem
	webRoots  *systray.MenuItem
}

func (t *trayApp) ready() {
	systray.SetIcon(assets.TrayIcon())
	systray.SetTitle("RMC")
	systray.SetTooltip(title + " companion " + version.Version)

	header := systray.AddMenuItem(title+" "+version.Version, "")
	header.Disable()
	t.status = systray.AddMenuItem("Not linked", "Link to the server")
	t.status.Disable()
	// What the companion is doing now: the jobs the web app asked for.
	t.activity = systray.AddMenuItem("Idle", "What the companion is doing")
	for i := 0; i < maxActivityItems; i++ {
		row := t.activity.AddSubMenuItem("", "")
		row.Disable()
		row.Hide()
		t.activityRow = append(t.activityRow, row)
	}
	systray.AddSeparator()

	t.pair = systray.AddMenuItem("Link account…", "Link this computer to your account")
	t.openWeb = systray.AddMenuItem("Open ReleaseMaker in the browser", "")

	folders := systray.AddMenuItem("Approved folders", "The only folders the web app can read")
	t.noRoots = folders.AddSubMenuItem("(none)", "")
	t.noRoots.Disable()
	for i := 0; i < maxRootItems; i++ {
		it := folders.AddSubMenuItem("", "")
		it.Disable()
		it.Hide()
		t.rootItems = append(t.rootItems, it)
	}
	addRoot := folders.AddSubMenuItem("Add folder…", "")
	removeRoot := folders.AddSubMenuItem("Remove folder…", "")

	exports := systray.AddMenuItem("Export folder", "Where exported releases are saved on this computer")
	t.exportNow = exports.AddSubMenuItem("(not chosen)", "")
	t.exportNow.Disable()
	chooseExport := exports.AddSubMenuItem("Choose folder…", "")
	t.exportOpen = exports.AddSubMenuItem("Open folder", "")
	t.exportClear = exports.AddSubMenuItem("Stop using", "The files in it stay")

	toolsMenu := systray.AddMenuItem("Local tools", "ffmpeg, ffprobe, MediaInfo")
	t.toolItems = map[string]*systray.MenuItem{}
	for _, name := range tools.All {
		it := toolsMenu.AddSubMenuItem(name+": …", "")
		it.Disable()
		t.toolItems[name] = it
	}
	t.installItem = toolsMenu.AddSubMenuItem("Install tools", "Download the verified builds")
	recheck := toolsMenu.AddSubMenuItem("Check again", "")

	updates := systray.AddMenuItem("Updates", "Keep the companion at the server's version")
	t.updStatus = updates.AddSubMenuItem("Version "+version.Version, "")
	t.updStatus.Disable()
	t.updNow = updates.AddSubMenuItem("Update now", "")
	t.updNow.Hide()
	checkUpdates := updates.AddSubMenuItem("Check for updates", "")
	cfgNow, _ := config.Load()
	autoItem := updates.AddSubMenuItemCheckbox("Update automatically", "Follow the server's version", cfgNow == nil || cfgNow.AutoUpdates())

	settings := systray.AddMenuItem("Settings", "")
	startup, _ := autostart.Current()
	t.loginItem = settings.AddSubMenuItemCheckbox("Start at sign-in", "Open the companion when you sign in", startup.Enabled)
	loginItem := t.loginItem
	t.webRoots = settings.AddSubMenuItemCheckbox("Let the website stop sharing folders",
		"The website can never add a folder; off: it cannot remove one either", cfgNow == nil || !cfgNow.LocalOnly)
	details := settings.AddSubMenuItem("Details…", "Link, folders, tools and where the files are")
	openLog := settings.AddSubMenuItem("Open the log", "What the companion did, for troubleshooting")
	t.unpair = settings.AddSubMenuItem("Unlink this computer", "")
	remove := settings.AddSubMenuItem("Remove from this computer…", "Unlink, stop starting at sign-in, delete the program")

	systray.AddSeparator()
	quit := systray.AddMenuItem("Quit", "Close the companion")

	t.refreshAll()
	if cfgNow != nil && cfgNow.Linked() {
		go t.startAgent()
		go t.offerTools()
	} else {
		go t.welcome()
	}

	go func() {
		for {
			select {
			case <-t.pair.ClickedCh:
				go t.doPair()
			case <-t.openWeb.ClickedCh:
				if cfg, err := config.Load(); err == nil && cfg.Server != "" {
					openURL(cfg.Server)
				}
			case <-addRoot.ClickedCh:
				go t.doAddRoot()
			case <-removeRoot.ClickedCh:
				go t.doRemoveRoot()
			case <-chooseExport.ClickedCh:
				go t.doChooseExport()
			case <-t.exportOpen.ClickedCh:
				if cfg, err := config.Load(); err == nil && cfg.ExportPath != "" {
					openURL(cfg.ExportPath)
				}
			case <-t.exportClear.ClickedCh:
				t.setExport("")
			case <-t.installItem.ClickedCh:
				go t.doInstall(true)
			case <-recheck.ClickedCh:
				t.refreshTools()
			case <-loginItem.ClickedCh:
				if loginItem.Checked() {
					if err := autostart.Disable(); err == nil {
						loginItem.Uncheck()
					} else {
						t.failed("Starting at sign-in could not be turned off", err)
					}
				} else if _, err := autostart.Enable(autostart.Tray); err == nil {
					loginItem.Check()
				} else {
					t.failed("Starting at sign-in could not be turned on", err)
				}
			case <-t.unpair.ClickedCh:
				go t.doUnpair()
			case <-t.webRoots.ClickedCh:
				t.toggleWebRoots()
			case <-details.ClickedCh:
				go t.showDetails()
			case <-openLog.ClickedCh:
				if p := logPath(); p != "" {
					openURL(p)
				} else {
					go zenity.Info("Nothing has been logged yet.", zenity.Title(title))
				}
			case <-remove.ClickedCh:
				go t.doRemove()
			case <-t.updNow.ClickedCh:
				go t.doUpdate(false)
			case <-checkUpdates.ClickedCh:
				go t.doUpdate(true)
			case <-autoItem.ClickedCh:
				if cfg, err := config.Load(); err == nil {
					cfg.ManualUpdates = autoItem.Checked()
					if config.Save(cfg) == nil {
						if cfg.ManualUpdates {
							autoItem.Uncheck()
						} else {
							autoItem.Check()
						}
					}
				}
			case <-quit.ClickedCh:
				systray.Quit()
				return
			}
		}
	}()
}

// ------------------------------------------------------------------ state

func (t *trayApp) setStatus(text string) {
	t.mu.Lock()
	t.statusText = text
	t.mu.Unlock()
	t.status.SetTitle(text)
	t.updateTooltip(nil)
}

// showActivity puts the running jobs in the menu and the icon's tooltip.
func (t *trayApp) showActivity(list []agent.Activity) {
	t.activity.SetTitle(shorten(agent.Summary(list), 70))
	for i, row := range t.activityRow {
		if i < len(list) {
			row.SetTitle(shorten(list[i].Label, 80))
			row.Show()
		} else {
			row.Hide()
		}
	}
	t.updateTooltip(list)
}

func (t *trayApp) updateTooltip(list []agent.Activity) {
	t.mu.Lock()
	status := t.statusText
	t.mu.Unlock()
	tip := title + ": " + status
	if len(list) > 0 {
		tip += "\n" + agent.Summary(list)
	}
	systray.SetTooltip(shorten(tip, 120))
}

func (t *trayApp) refreshAll() {
	cfg, _ := config.Load()
	if cfg == nil {
		cfg = &config.Config{}
	}
	if cfg.Linked() {
		t.pair.Hide()
		t.unpair.Show()
		t.openWeb.Show()
	} else {
		t.pair.Show()
		t.unpair.Hide()
		t.openWeb.Hide()
		t.setStatus("Not linked")
	}
	t.refreshRoots(cfg)
	t.refreshExport(cfg)
	t.refreshTools()
}

func (t *trayApp) refreshRoots(cfg *config.Config) {
	if len(cfg.Roots) == 0 {
		t.noRoots.Show()
	} else {
		t.noRoots.Hide()
	}
	for i, it := range t.rootItems {
		if i < len(cfg.Roots) {
			label := cfg.Roots[i].Name + "  —  " + cfg.Roots[i].Path
			if i == len(t.rootItems)-1 && len(cfg.Roots) > len(t.rootItems) {
				label = fmt.Sprintf("… and %d more (Settings → Details…)", len(cfg.Roots)-i)
			}
			it.SetTitle(label)
			it.Show()
		} else {
			it.Hide()
		}
	}
}

func (t *trayApp) refreshExport(cfg *config.Config) {
	if cfg.ExportPath == "" {
		t.exportNow.SetTitle("(not chosen)")
		t.exportOpen.Hide()
		t.exportClear.Hide()
		return
	}
	t.exportNow.SetTitle(cfg.ExportPath)
	t.exportOpen.Show()
	t.exportClear.Show()
}

func (t *trayApp) refreshTools() {
	for _, st := range doctor.Run(context.Background()) {
		label := st.Name + ": missing"
		if st.OK() {
			label = st.Name + ": ok"
		}
		if it := t.toolItems[st.Name]; it != nil {
			it.SetTitle(label)
			it.SetTooltip(strings.TrimSpace(st.Path + " " + st.Version))
		}
	}
}

func (t *trayApp) stopAgent() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stop != nil {
		t.stop()
		t.stop = nil
	}
	t.ag = nil // an update asked for now must not go through a stopped connection
}

func (t *trayApp) startAgent() {
	t.stopAgent()
	ag, cfg, err := app.NewAgent(t.log.Printf, func(s agent.State, detail string) {
		t.log.Printf("state: %v %s", s, detail)
		switch s {
		case agent.Connecting:
			t.setStatus("Connecting…")
		case agent.Connected:
			t.setStatus("Connected as " + accountLabel())
		case agent.Disconnected:
			if detail != "" {
				t.setStatus("Disconnected, retrying… (" + shorten(detail, 60) + ")")
			} else {
				t.setStatus("Disconnected")
			}
		case agent.Unlinked:
			t.setStatus("Unlinked on the server: link it again")
		}
	})
	if err != nil {
		if errors.Is(err, app.ErrNotLinked) {
			t.setStatus("Not linked")
		} else {
			t.setStatus("Error: " + shorten(err.Error(), 60))
		}
		return
	}
	_ = cfg
	ag.OnActivity = t.showActivity
	ag.OnUpdate = t.showUpdate
	ag.OnExportFolder = func() { // chosen on the website
		if cfg, err := config.Load(); err == nil {
			t.refreshExport(cfg)
		}
	}
	ag.Restart = func() error {
		t.mu.Lock()
		t.restartAfterQuit = true
		t.mu.Unlock()
		systray.Quit()
		return nil
	}
	t.mu.Lock()
	t.ag = ag
	t.mu.Unlock()
	t.showActivity(nil)
	ctx, cancel := context.WithCancel(context.Background())
	t.mu.Lock()
	t.stop = cancel
	t.mu.Unlock()
	go func() {
		err := ag.Run(ctx)
		if errors.Is(err, agent.ErrReplaced) {
			t.setStatus("Another companion is connected for this computer")
		}
	}()
}

// failed tells the user what did not work, without blocking the menu.
func (t *trayApp) failed(what string, err error) {
	t.log.Printf("%s: %v", what, err)
	go zenity.Error(what+":\n"+err.Error(), zenity.Title(title))
}

func accountLabel() string {
	cfg, err := config.Load()
	if err != nil || cfg.Username == "" {
		return "?"
	}
	return cfg.Username + " (" + strings.TrimPrefix(strings.TrimPrefix(cfg.Server, "https://"), "http://") + ")"
}

func shorten(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "…"
}

// ---------------------------------------------------------------- actions

func (t *trayApp) claim() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.busy {
		return false
	}
	t.busy = true
	return true
}

func (t *trayApp) release() {
	t.mu.Lock()
	t.busy = false
	t.mu.Unlock()
}

func (t *trayApp) doPair() {
	if !t.claim() {
		return
	}
	defer t.release()
	cfg, _ := config.Load()
	start := ""
	if cfg != nil {
		start = cfg.Server
	}
	server, ok := t.askServer(start, "ReleaseMaker Community server address:")
	if !ok {
		return
	}
	linked, ok := t.pairWith(server, "")
	if !ok {
		return
	}
	msg := fmt.Sprintf("Linked to the account %s.", linked.Username)
	if len(linked.Roots) == 0 {
		msg += "\n\nNow add a folder (Approved folders → Add folder…): the web app only sees files in those folders."
	}
	_ = zenity.Info(msg, zenity.Title(title))
}

func (t *trayApp) doUnpair() {
	if !t.claim() {
		return
	}
	defer t.release()
	if zenity.Question("Unlink this computer from your account?\n\nTo revoke it on the server too, remove it from Devices on the website.",
		zenity.Title(title), zenity.OKLabel("Unlink"), zenity.CancelLabel("Cancel")) != nil {
		return
	}
	t.stopAgent()
	if err := app.Unpair(); err != nil {
		_ = zenity.Error(err.Error(), zenity.Title(title))
	}
	t.refreshAll()
}

func (t *trayApp) doAddRoot() {
	dir, err := zenity.SelectFile(zenity.Title("Choose a folder to share with the web app"), zenity.Directory())
	if err != nil || dir == "" {
		return
	}
	cfg, err := config.Load()
	if err == nil {
		_, err = roots.Add(cfg, dir, "")
	}
	if err == nil {
		err = config.Save(cfg)
	}
	if err != nil {
		_ = zenity.Error(err.Error(), zenity.Title(title))
		return
	}
	t.refreshRoots(cfg)
	t.notifyAgent(false)
}

func (t *trayApp) doChooseExport() {
	options := []zenity.Option{zenity.Title("Choose the folder for exported releases"), zenity.Directory()}
	if cfg, err := config.Load(); err == nil && cfg.ExportPath != "" {
		options = append(options, zenity.Filename(cfg.ExportPath+string(os.PathSeparator)))
	}
	dir, err := zenity.SelectFile(options...)
	if err != nil || dir == "" {
		return
	}
	t.setExport(dir)
}

func (t *trayApp) setExport(dir string) {
	cfg, err := app.ChooseExportFolder(dir)
	if err != nil {
		go zenity.Error(err.Error(), zenity.Title(title))
		return
	}
	t.log.Printf("export folder: %q", cfg.ExportPath)
	t.refreshRoots(cfg) // choosing it approves it
	t.refreshExport(cfg)
	t.notifyAgent(false)
}

func (t *trayApp) doRemoveRoot() {
	cfg, err := config.Load()
	if err != nil || len(cfg.Roots) == 0 {
		return
	}
	var labels []string
	for _, r := range cfg.Roots {
		labels = append(labels, r.Path)
	}
	choice, err := zenity.List("Folder to stop sharing:", labels, zenity.Title(title))
	if err != nil || choice == "" {
		return
	}
	roots.Remove(cfg, choice)
	if err := config.Save(cfg); err != nil {
		_ = zenity.Error(err.Error(), zenity.Title(title))
		return
	}
	t.refreshRoots(cfg)
	t.notifyAgent(false)
}

// offerTools asks once at start when a tool is missing.
func (t *trayApp) offerTools() {
	missing := app.MissingTools()
	if len(missing) == 0 {
		return
	}
	if zenity.Question(
		fmt.Sprintf("Missing: %s.\n\nDownload them now from their publishers? (about 125 MB, checksum-verified)",
			strings.Join(missing, ", ")),
		zenity.Title(title), zenity.OKLabel("Download"), zenity.CancelLabel("Later")) == nil {
		t.doInstall(false)
	}
}

func (t *trayApp) doInstall(force bool) {
	if !t.claim() {
		return
	}
	defer t.release()
	t.installItem.Disable()
	defer t.installItem.Enable()
	var last time.Time
	_, err := app.InstallTools(context.Background(), force, func(pkg tools.Package, done, total int64) {
		if time.Since(last) < time.Second {
			return
		}
		last = time.Now()
		pct := int64(0)
		if total > 0 {
			pct = done * 100 / total
		}
		t.installItem.SetTitle(fmt.Sprintf("Downloading %s… %d%%", pkg.ID, pct))
	})
	t.installItem.SetTitle("Install tools")
	t.refreshTools()
	if err != nil {
		_ = zenity.Error("Installing the tools failed:\n"+err.Error(), zenity.Title(title))
		return
	}
	go t.startAgent() // tell the server the tools are there
}

func openURL(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}

// showUpdate puts the update state in the Updates menu.
func (t *trayApp) showUpdate(u agent.UpdateInfo) {
	text := "Version " + version.Version
	switch u.State {
	case agent.UpdateAvailable:
		text = "Version " + u.Target + " available"
		if u.Blocked != "" {
			text += " (" + shorten(u.Blocked, 50) + ")"
		}
	case agent.UpdateWaiting:
		text = "Updating to " + u.Target + " when the jobs finish…"
	case agent.UpdateDownloading:
		text = "Downloading " + u.Target + "…"
		if u.Total > 0 {
			text = fmt.Sprintf("Downloading %s… %d%%", u.Target, u.Done*100/u.Total)
		}
	case agent.UpdateRestarting:
		text = "Restarting with " + u.Target + "…"
	case agent.UpdateFailed:
		text = "Update failed: " + shorten(u.Error, 60)
	}
	t.updStatus.SetTitle(text)
	if u.State == agent.UpdateAvailable || u.State == agent.UpdateFailed {
		t.updNow.SetTitle("Update to " + u.Target)
		t.updNow.Show()
	} else {
		t.updNow.Hide()
	}
}

// doUpdate updates to the server's version (or the latest release when not linked).
func (t *trayApp) doUpdate(check bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	target := ""
	if cfg, err := config.Load(); err == nil && cfg.Server != "" {
		if v, err := client.ServerVersion(ctx, cfg.Server); err == nil {
			target = v
		}
	}
	if target == "" {
		v, err := update.Latest(ctx)
		if err != nil {
			_ = zenity.Error(err.Error(), zenity.Title(title))
			return
		}
		target = v
	}
	if !update.Newer(target, version.Version) {
		if check {
			_ = zenity.Info("The companion is up to date ("+version.Version+").", zenity.Title(title))
		}
		return
	}
	if why := update.Blocked(); why != "" {
		_ = zenity.Error("Version "+target+" is available, but this copy cannot update itself: "+why, zenity.Title(title))
		return
	}
	t.mu.Lock()
	ag := t.ag
	t.mu.Unlock()
	if ag != nil {
		if err := ag.StartUpdate(context.Background(), target); err != nil {
			_ = zenity.Error(err.Error(), zenity.Title(title))
		}
		return
	}
	t.updStatus.SetTitle("Downloading " + target + "…")
	if err := update.Install(ctx, target, nil); err != nil {
		t.updStatus.SetTitle("Update failed: " + shorten(err.Error(), 60))
		_ = zenity.Error(err.Error(), zenity.Title(title))
		return
	}
	t.mu.Lock()
	t.restartAfterQuit = true
	t.mu.Unlock()
	systray.Quit()
}
