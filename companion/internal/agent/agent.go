// Package agent keeps the companion connected to the server and runs the jobs it sends.
//
// The companion opens the connection (outgoing WSS only: no port is opened on the PC),
// authenticates with its device token, says hello with its approved folders and tools, and
// then answers typed jobs. It reconnects with back-off when the network drops and stops for
// good when the server says the device was unlinked.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"releasemakercommunity/companion/internal/client"
	"releasemakercommunity/companion/internal/config"
	"releasemakercommunity/companion/internal/doctor"
	"releasemakercommunity/companion/internal/jobs"
	"releasemakercommunity/companion/internal/load"
	"releasemakercommunity/companion/internal/roots"
	"releasemakercommunity/companion/internal/tools"
	"releasemakercommunity/companion/internal/version"
)

// Protocol is the message format version this companion speaks.
const Protocol = 1

// loadInterval is how often the computer's load is sent to the web app.
var loadInterval = 3 * time.Second

// ErrReplaced means another copy of this companion connected with the same device token.
var ErrReplaced = errors.New("another copy of this companion is connected for this device; close one of them")

// State is the connection state shown in the tray and by "status".
type State string

const (
	Connecting   State = "connecting"
	Connected    State = "connected"
	Disconnected State = "disconnected"
	Unlinked     State = "unlinked"
)

// Agent is one connection loop.
type Agent struct {
	Server string
	Token  string
	// LoadRoots returns the approved folders; read again before each job and every 30 s,
	// so folders added from the CLI or the tray apply at once.
	LoadRoots func() []config.Root
	// ExportFolder is this computer's export folder and whether it was changed here since the
	// server last heard of it; SetExportFolder stores the one the server has. Both optional.
	ExportFolder    func() (path string, changed bool)
	SetExportFolder func(path string)
	// OnExportFolder is told when the server's export folder was stored.
	OnExportFolder func()
	// Manage lets the web app remove approved folders and install the tools; nil = never.
	Manage  jobs.Manager
	Logf    func(format string, args ...any)
	OnState func(State, string)
	// OnActivity is told what the companion is doing whenever a shown job starts or ends.
	OnActivity func([]Activity)
	// AutoUpdate says whether to follow the server's version on its own (nil: yes).
	AutoUpdate func() bool
	// OnUpdate is told whenever the update state changes.
	OnUpdate func(UpdateInfo)
	// Restart starts the updated program in place of this one (nil: update.Restart).
	Restart func() error

	mu              sync.Mutex
	cancels         map[string]context.CancelFunc
	stops           map[string]chan struct{}
	activity        map[string]Activity
	activityVersion int
	poke            chan struct{}
	pokeOnce        sync.Once
	upd             UpdateInfo
	updating        bool
	runCtx          context.Context
}

func (a *Agent) logf(format string, args ...any) {
	if a.Logf != nil {
		a.Logf(format, args...)
	}
}

func (a *Agent) state(s State, detail string) {
	if a.OnState != nil {
		a.OnState(s, detail)
	}
}

// WSURL turns https://host into wss://host/api/device/ws.
func WSURL(server string) string {
	switch {
	case strings.HasPrefix(server, "https://"):
		return "wss://" + strings.TrimPrefix(server, "https://") + "/api/device/ws"
	case strings.HasPrefix(server, "http://"):
		return "ws://" + strings.TrimPrefix(server, "http://") + "/api/device/ws"
	}
	return server + "/api/device/ws"
}

// Run connects and serves until ctx ends or the device is unlinked (client.ErrUnauthorized).
func (a *Agent) Run(ctx context.Context) error {
	a.mu.Lock()
	a.runCtx = ctx // an update keeps going when the connection drops
	a.mu.Unlock()
	backoff := time.Second
	for {
		a.state(Connecting, "")
		started := time.Now()
		err := a.session(ctx)
		if ctx.Err() != nil {
			a.state(Disconnected, "")
			return ctx.Err()
		}
		if errors.Is(err, client.ErrUnauthorized) {
			a.state(Unlinked, err.Error())
			return err
		}
		if errors.Is(err, ErrReplaced) {
			a.state(Disconnected, err.Error())
			return err
		}
		if time.Since(started) > time.Minute {
			backoff = time.Second // it was up for a while: retry quickly
		}
		detail := ""
		if err != nil {
			detail = err.Error()
		}
		a.state(Disconnected, detail)
		a.logf("disconnected: %v (retry in %s)", err, backoff)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, time.Minute)
	}
}

func (a *Agent) roots() []config.Root {
	if a.LoadRoots == nil {
		return nil
	}
	return a.LoadRoots()
}

func toolInfo() []map[string]any {
	out := []map[string]any{}
	for _, st := range doctor.Run(context.Background()) {
		out = append(out, map[string]any{
			"name": st.Name, "ok": st.OK(), "version": st.Version, "source": st.Source,
		})
	}
	return out
}

func (a *Agent) session(ctx context.Context) error {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+a.Token)
	header.Set("User-Agent", "rmc-companion/"+version.Version)
	dialCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	conn, resp, err := websocket.Dial(dialCtx, WSURL(a.Server), &websocket.DialOptions{HTTPHeader: header})
	cancel()
	if err != nil {
		if resp != nil && (resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized) {
			// The socket is refused before it opens: ask why over plain HTTPS.
			if _, merr := client.GetMe(ctx, a.Server, a.Token); errors.Is(merr, client.ErrUnauthorized) {
				return client.ErrUnauthorized
			}
		}
		return err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(8 << 20)

	ctx, stop := context.WithCancel(ctx)
	defer stop()
	defer a.cancelAll()

	sentRoots := a.roots()
	hostname, _ := os.Hostname()
	hello := map[string]any{
		"type":     "hello",
		"protocol": Protocol,
		"version":  version.Version,
		"platform": runtime.GOOS + "/" + runtime.GOARCH,
		"hostname": hostname,
		"roots":    sentRoots,
		"tools":    toolInfo(),
		"jobs":     JobKinds,
		"remote":   a.remote(),
		"update":   a.UpdateStatus(),
	}
	if err := writeJSON(ctx, conn, hello); err != nil {
		return err
	}

	sentRemote := a.remote()
	var ready atomic.Bool // the server said welcome and knows about export folders
	var sentExport atomic.Value
	syncExport := func() {
		if !ready.Load() || a.ExportFolder == nil {
			return
		}
		if path, changed := a.ExportFolder(); changed {
			sentExport.Store(path)
			_ = writeJSON(ctx, conn, map[string]any{"type": "exportFolder", "path": path})
		}
	}
	keepExport := func(path string) {
		if a.SetExportFolder != nil {
			a.SetExportFolder(path)
			if a.OnExportFolder != nil {
				a.OnExportFolder()
			}
		}
	}
	go func() { // tell the web app what is running, at most once a second
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		sent := a.activityStamp()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if now := a.activityStamp(); now != sent {
					sent = now
					_ = a.sendInfo(ctx, conn)
				}
			}
		}
	}()
	go func() { // how busy this computer is, for the web app's status bar
		meter := load.New()
		tick := time.NewTicker(loadInterval)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				_ = writeJSON(ctx, conn, map[string]any{"type": "load", "load": meter.Read()})
			}
		}
	}()
	go func() { // keep the server's view of the approved folders current
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-a.pokes():
				if now, remote := a.roots(), a.remote(); !reflect.DeepEqual(now, sentRoots) || remote != sentRemote {
					sentRoots, sentRemote = now, remote
					_ = a.sendInfo(ctx, conn)
				}
				syncExport() // after the folders: the server checks it is inside them
			case <-tick.C:
				if now, remote := a.roots(), a.remote(); !reflect.DeepEqual(now, sentRoots) || remote != sentRemote {
					sentRoots, sentRemote = now, remote
					_ = a.sendInfo(ctx, conn)
				}
				syncExport()
			}
		}
	}()

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			switch websocket.CloseStatus(err) {
			case 4001, 4401:
				return client.ErrUnauthorized
			case 4000:
				return ErrReplaced
			}
			return err
		}
		var msg map[string]any
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		switch msg["type"] {
		case "welcome":
			a.state(Connected, "")
			a.logf("connected to %s", a.Server)
			if c, ok := msg["companion"].(map[string]any); ok {
				if v, ok := c["version"].(string); ok {
					a.serverVersion(a.lifetime(ctx), v)
				}
			}
			if path, ok := msg["exportPath"].(string); ok {
				ready.Store(true)
				if a.ExportFolder != nil {
					if _, changed := a.ExportFolder(); changed {
						a.SettingsChanged() // chosen here while offline: this side wins
					} else {
						keepExport(path)
					}
				}
			}
		case "exportFolder":
			if path, ok := msg["path"].(string); ok {
				if a.ExportFolder != nil {
					if now, changed := a.ExportFolder(); changed && sentExport.Load() != any(now) {
						continue // chosen again here meanwhile: that choice is on its way
					}
				}
				keepExport(path)
			}
		case "ping":
			_ = writeJSON(ctx, conn, map[string]any{"type": "pong"})
		case "job":
			go a.runJob(ctx, conn, msg)
		case "cancel":
			if id, ok := msg["jobId"].(string); ok {
				a.cancel(id)
			}
		case "stop":
			if id, ok := msg["jobId"].(string); ok {
				a.stop(id)
			}
		}
	}
}

func (a *Agent) remote() bool { return a.Manage != nil && a.Manage.Remote() }

// SettingsChanged tells the server at once that the approved folders or the folder lock
// changed on this computer (otherwise it notices within 30 seconds).
func (a *Agent) SettingsChanged() {
	select {
	case a.pokes() <- struct{}{}:
	default:
	}
}

func (a *Agent) pokes() chan struct{} {
	a.pokeOnce.Do(func() { a.poke = make(chan struct{}, 1) })
	return a.poke
}

func (a *Agent) sendInfo(ctx context.Context, conn *websocket.Conn) error {
	return writeJSON(ctx, conn, map[string]any{
		"type": "info",
		"info": map[string]any{
			"roots": a.roots(), "tools": toolInfo(), "remote": a.remote(), "activity": a.Activities(),
			"update": a.UpdateStatus(),
		},
	})
}

func writeJSON(ctx context.Context, conn *websocket.Conn, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	wctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return conn.Write(wctx, websocket.MessageText, data)
}

func (a *Agent) track(id string, cancel context.CancelFunc) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancels == nil {
		a.cancels = map[string]context.CancelFunc{}
	}
	a.cancels[id] = cancel
}

// dropTrack stops counting a job as running (the update job must not wait for itself).
func (a *Agent) dropTrack(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.cancels, id)
}

func (a *Agent) cancel(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if c, ok := a.cancels[id]; ok {
		c()
		delete(a.cancels, id)
	}
}

func (a *Agent) stopChan(id string) <-chan struct{} {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stops == nil {
		a.stops = map[string]chan struct{}{}
	}
	ch := make(chan struct{})
	a.stops[id] = ch
	return ch
}

func (a *Agent) stop(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ch, ok := a.stops[id]; ok {
		close(ch)
		delete(a.stops, id)
	}
}

func (a *Agent) dropStop(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.stops, id)
}

func (a *Agent) cancelAll() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, c := range a.cancels {
		c()
		delete(a.cancels, id)
	}
}

// JobKinds are the jobs this companion runs; the server checks them before sending one.
var JobKinds = []string{
	"fs.list", "fs.stat", "fs.read", "fs.write", "fs.delete", "fs.hash",
	"media.scan", "media.analyze", "media.frame", "media.ffprobe", "torrent.pieces",
	"roots.remove", "tools.install", "companion.update",
	"torrentclient.call", "torrentclient.create",
}

// changesInfo are the jobs after which the server's view of this companion is refreshed.
var changesInfo = map[string]bool{"roots.remove": true, "tools.install": true}

// Handle runs one job and returns its result; exported for tests.
func Handle(ctx context.Context, env jobs.Env, kind string, params map[string]any, progress jobs.Progress) (map[string]any, error) {
	switch kind {
	case "fs.list":
		return jobs.FSList(ctx, env, params)
	case "media.scan":
		return jobs.MediaScan(ctx, env, params)
	case "media.analyze":
		return jobs.MediaAnalyze(ctx, env, params, progress)
	case "media.frame":
		return jobs.MediaFrame(ctx, env, params)
	case "media.ffprobe":
		return jobs.MediaFFprobe(ctx, env, params, progress)
	case "fs.stat":
		return jobs.FSStat(ctx, env, params)
	case "fs.read":
		return jobs.FSRead(ctx, env, params)
	case "fs.write":
		return jobs.FSWrite(ctx, env, params)
	case "fs.delete":
		return jobs.FSDelete(ctx, env, params)
	case "fs.hash":
		return jobs.FSHash(ctx, env, params, progress)
	case "torrent.pieces":
		return jobs.TorrentPieces(ctx, env, params, progress)
	case "roots.remove":
		return jobs.RootsRemove(ctx, env, params)
	case "tools.install":
		return jobs.ToolsInstall(ctx, env, params, progress)
	case "torrentclient.call":
		return jobs.TorrentClientCall(ctx, env, params)
	case "torrentclient.create":
		return jobs.TorrentClientCreate(ctx, env, params)
	}
	return nil, &jobs.Error{Code: "unknown_job", Message: fmt.Sprintf("this companion cannot run %q: update it", kind)}
}

func toolPath(name string) string {
	p, _ := tools.Find(name)
	return p
}

func (a *Agent) runJob(ctx context.Context, conn *websocket.Conn, msg map[string]any) {
	id, _ := msg["jobId"].(string)
	kind, _ := msg["kind"].(string)
	params, _ := msg["params"].(map[string]any)
	if id == "" {
		return
	}
	jobCtx, cancel := context.WithCancel(ctx)
	a.track(id, cancel)
	defer a.cancel(id)
	a.begin(id, kind, params)
	defer a.end(id)

	env := jobs.Env{Roots: roots.New(a.roots()), Tool: toolPath, Stop: a.stopChan(id), Manage: a.Manage}
	defer a.dropStop(id)
	var lastSent time.Time
	progress := func(done, total int, detail string) {
		if time.Since(lastSent) < 200*time.Millisecond && done < total {
			return
		}
		lastSent = time.Now()
		_ = writeJSON(ctx, conn, map[string]any{
			"type": "progress", "jobId": id, "done": done, "total": total, "detail": detail,
		})
	}
	a.logf("job %s %s", kind, id)
	var result map[string]any
	var err error
	if kind == "companion.update" {
		// Asked from the web app: update now, whatever the automatic setting says. The job
		// itself is done once the update has started (it waits for the other jobs).
		target, _ := params["version"].(string)
		a.dropTrack(id)
		if err = a.StartUpdate(a.lifetime(ctx), target); err == nil {
			result = map[string]any{"started": true}
		} else if errors.Is(err, errUpdating) {
			result, err = map[string]any{"started": true}, nil
		} else {
			err = &jobs.Error{Code: "update_failed", Message: err.Error()}
		}
	} else {
		result, err = Handle(jobCtx, env, kind, params, progress)
	}
	if jobCtx.Err() != nil && ctx.Err() == nil {
		_ = writeJSON(ctx, conn, map[string]any{
			"type": "error", "jobId": id, "code": "cancelled", "message": "cancelled",
		})
		return
	}
	if err != nil {
		code, message := "job_failed", err.Error()
		var jerr *jobs.Error
		if errors.As(err, &jerr) {
			code, message = jerr.Code, jerr.Message
		}
		_ = writeJSON(ctx, conn, map[string]any{"type": "error", "jobId": id, "code": code, "message": message})
		return
	}
	if changesInfo[kind] {
		_ = a.sendInfo(ctx, conn) // before the result, so the web page reloads the new state
	}
	_ = writeJSON(ctx, conn, map[string]any{"type": "result", "jobId": id, "data": result})
}
