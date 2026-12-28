package agent

import (
	"context"
	"errors"
	"time"

	"releasemakercommunity/companion/internal/update"
	"releasemakercommunity/companion/internal/version"
)

// UpdateState is where an update stands, shown in the web app and the tray.
type UpdateState string

const (
	UpdateNone        UpdateState = ""            // up to date, or the server did not say
	UpdateAvailable   UpdateState = "available"   // the server runs a newer version
	UpdateWaiting     UpdateState = "waiting"     // waits for the running jobs to finish
	UpdateDownloading UpdateState = "downloading" // downloading and checking the signature
	UpdateRestarting  UpdateState = "restarting"
	UpdateFailed      UpdateState = "failed"
)

// UpdateInfo is the update part of the companion's info message.
type UpdateInfo struct {
	State   UpdateState `json:"state"`
	Target  string      `json:"target,omitempty"`
	Auto    bool        `json:"auto"`
	Blocked string      `json:"blocked,omitempty"`
	Error   string      `json:"error,omitempty"`
	Done    int64       `json:"done,omitempty"`
	Total   int64       `json:"total,omitempty"`
}

// Overridable in tests.
var (
	installUpdate = update.Install
	blockedReason = update.Blocked
	idleWait      = 2 * time.Second
	idleLimit     = time.Hour
)

func (a *Agent) autoUpdate() bool { return a.AutoUpdate == nil || a.AutoUpdate() }

// UpdateStatus is the current update state.
func (a *Agent) UpdateStatus() UpdateInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	info := a.upd
	info.Auto = a.autoUpdate()
	if info.State == UpdateNone || info.State == UpdateAvailable {
		info.Blocked = blockedReason()
	}
	return info
}

func (a *Agent) setUpdate(change func(*UpdateInfo)) {
	a.mu.Lock()
	change(&a.upd)
	a.activityVersion++ // the info goes to the server with the next tick
	info := a.upd
	a.mu.Unlock()
	if a.OnUpdate != nil {
		info.Auto = a.autoUpdate()
		a.OnUpdate(info)
	}
}

// serverVersion is told the companion version the server goes with (in its welcome message):
// the companion follows it. The web app's own version is separate.
func (a *Agent) serverVersion(ctx context.Context, v string) {
	if !update.Valid(v) || !update.Newer(v, version.Version) {
		a.setUpdate(func(u *UpdateInfo) {
			if u.State == UpdateAvailable {
				*u = UpdateInfo{}
			}
		})
		return
	}
	a.setUpdate(func(u *UpdateInfo) {
		if u.State == UpdateNone || u.State == UpdateFailed && u.Target != v {
			*u = UpdateInfo{State: UpdateAvailable, Target: v}
		}
	})
	if a.autoUpdate() && blockedReason() == "" {
		if err := a.StartUpdate(ctx, v); err != nil && !errors.Is(err, errUpdating) {
			a.logf("update: %v", err)
		}
	}
}

var errUpdating = errors.New("an update is already running")

// StartUpdate installs version v (the server's when empty) once no job is running, then
// restarts the companion. It returns at once; progress is in UpdateStatus.
func (a *Agent) StartUpdate(ctx context.Context, v string) error {
	a.mu.Lock()
	if v == "" {
		v = a.upd.Target
	}
	switch {
	case a.updating:
		a.mu.Unlock()
		return errUpdating
	case v == "":
		a.mu.Unlock()
		return errors.New("no newer version is known: the server runs this version")
	case !update.Newer(v, version.Version):
		a.mu.Unlock()
		return errors.New("version " + v + " is not newer than " + version.Version)
	}
	if why := blockedReason(); why != "" {
		a.mu.Unlock()
		return errors.New(why)
	}
	a.updating = true
	a.mu.Unlock()

	go func() {
		defer func() {
			a.mu.Lock()
			a.updating = false
			a.mu.Unlock()
		}()
		a.setUpdate(func(u *UpdateInfo) { *u = UpdateInfo{State: UpdateWaiting, Target: v} })
		deadline := time.Now().Add(idleLimit)
		for a.runningJobs() > 0 && time.Now().Before(deadline) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(idleWait):
			}
		}
		a.setUpdate(func(u *UpdateInfo) { u.State = UpdateDownloading })
		a.logf("updating to %s", v)
		err := installUpdate(ctx, v, func(done, total int64) {
			a.setUpdate(func(u *UpdateInfo) { u.Done, u.Total = done, total })
		})
		if err != nil {
			a.logf("update to %s failed: %v", v, err)
			a.setUpdate(func(u *UpdateInfo) { *u = UpdateInfo{State: UpdateFailed, Target: v, Error: err.Error()} })
			return
		}
		a.setUpdate(func(u *UpdateInfo) { u.State = UpdateRestarting })
		time.Sleep(1500 * time.Millisecond) // let the web app see it
		restart := a.Restart
		if restart == nil {
			restart = update.Restart
		}
		if err := restart(); err != nil {
			a.setUpdate(func(u *UpdateInfo) {
				*u = UpdateInfo{State: UpdateFailed, Target: v, Error: "installed, but restarting failed: " + err.Error()}
			})
		}
	}()
	return nil
}

// lifetime is the context of Run, which outlives one connection.
func (a *Agent) lifetime(fallback context.Context) context.Context {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.runCtx != nil {
		return a.runCtx
	}
	return fallback
}

func (a *Agent) runningJobs() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.cancels)
}
