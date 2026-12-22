package agent

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"releasemakercommunity/companion/internal/update"
	"releasemakercommunity/companion/internal/version"
)

func fakeUpdates(t *testing.T, fail error) (installed *atomic.Value, restarted *atomic.Bool) {
	t.Helper()
	installed, restarted = &atomic.Value{}, &atomic.Bool{}
	oldInstall, oldBlocked, oldWait, oldVersion := installUpdate, blockedReason, idleWait, version.Version
	installUpdate = func(_ context.Context, v string, p update.Progress) error {
		if p != nil {
			p(5, 10)
		}
		installed.Store(v)
		return fail
	}
	blockedReason = func() string { return "" }
	idleWait = 10 * time.Millisecond
	version.Version = "0.3.0"
	t.Cleanup(func() {
		installUpdate, blockedReason, idleWait, version.Version = oldInstall, oldBlocked, oldWait, oldVersion
	})
	return installed, restarted
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for i := 0; i < 300; i++ {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out")
}

func TestFollowsTheServersVersion(t *testing.T) {
	installed, restarted := fakeUpdates(t, nil)
	a := &Agent{Restart: func() error { restarted.Store(true); return nil }}
	a.serverVersion(context.Background(), "0.4.0")
	waitFor(t, restarted.Load)
	if installed.Load() != "0.4.0" {
		t.Fatalf("installed %v", installed.Load())
	}
}

func TestNoUpdateWhenTheServerIsNotNewer(t *testing.T) {
	installed, _ := fakeUpdates(t, nil)
	a := &Agent{}
	a.serverVersion(context.Background(), "0.3.0")
	a.serverVersion(context.Background(), "0.2.0")
	time.Sleep(50 * time.Millisecond)
	if installed.Load() != nil || a.UpdateStatus().State != UpdateNone {
		t.Fatalf("nothing to do, got %v %v", installed.Load(), a.UpdateStatus())
	}
}

func TestAutomaticUpdatesOffOnlyReports(t *testing.T) {
	installed, restarted := fakeUpdates(t, nil)
	a := &Agent{AutoUpdate: func() bool { return false }, Restart: func() error { restarted.Store(true); return nil }}
	a.serverVersion(context.Background(), "0.4.0")
	time.Sleep(50 * time.Millisecond)
	if installed.Load() != nil {
		t.Fatal("automatic updates are off")
	}
	if st := a.UpdateStatus(); st.State != UpdateAvailable || st.Target != "0.4.0" || st.Auto {
		t.Fatalf("status %+v", st)
	}
	// Asked by hand (web app button), it updates to the server's version.
	if err := a.StartUpdate(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, restarted.Load)
}

func TestUpdateWaitsForRunningJobs(t *testing.T) {
	_, restarted := fakeUpdates(t, nil)
	a := &Agent{Restart: func() error { restarted.Store(true); return nil }}
	a.track("job-1", func() {})
	a.serverVersion(context.Background(), "0.4.0")
	time.Sleep(100 * time.Millisecond)
	if restarted.Load() || a.UpdateStatus().State != UpdateWaiting {
		t.Fatalf("must wait for the job: %+v", a.UpdateStatus())
	}
	a.cancel("job-1")
	waitFor(t, restarted.Load)
}

func TestFailedUpdateIsReported(t *testing.T) {
	fakeUpdates(t, errors.New("boom"))
	a := &Agent{Restart: func() error { t.Error("no restart after a failure"); return nil }}
	a.serverVersion(context.Background(), "0.4.0")
	waitFor(t, func() bool { return a.UpdateStatus().State == UpdateFailed })
	if st := a.UpdateStatus(); st.Error != "boom" || st.Target != "0.4.0" {
		t.Fatalf("status %+v", st)
	}
}

func TestBlockedCopyDoesNotUpdate(t *testing.T) {
	installed, _ := fakeUpdates(t, nil)
	blockedReason = func() string { return "no write access" }
	a := &Agent{}
	a.serverVersion(context.Background(), "0.4.0")
	time.Sleep(50 * time.Millisecond)
	if installed.Load() != nil {
		t.Fatal("blocked")
	}
	if st := a.UpdateStatus(); st.Blocked != "no write access" || st.State != UpdateAvailable {
		t.Fatalf("status %+v", st)
	}
}
