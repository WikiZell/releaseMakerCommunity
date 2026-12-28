package jobs

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
)

// fakeQbt is a qBittorrent 4 WebUI: login with a cookie, Referer check, resume (not start).
type fakeQbt struct {
	mu       sync.Mutex
	calls    []string
	added    map[string]string
	deleteFs string
	created  url.Values
	// v52 answers the login like qBittorrent 5.2+: 204, cookie QBT_SID_<port>.
	v52 bool
}

func (f *fakeQbt) cookieName() string {
	if f.v52 {
		return "QBT_SID_8080"
	}
	return "SID"
}

func (f *fakeQbt) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	if !strings.HasPrefix(r.Header.Get("Referer"), "http://"+r.Host) {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if r.URL.Path == "/api/v2/auth/login" {
		_ = r.ParseForm()
		if r.PostForm.Get("username") == "admin" && r.PostForm.Get("password") == "secret" {
			http.SetCookie(w, &http.Cookie{Name: f.cookieName(), Value: "s1", Path: "/"})
			if f.v52 {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			_, _ = io.WriteString(w, "Ok.")
			return
		}
		_, _ = io.WriteString(w, "Fails.")
		return
	}
	if c, err := r.Cookie(f.cookieName()); err != nil || c.Value != "s1" {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	switch r.URL.Path {
	case "/api/v2/app/version":
		_, _ = io.WriteString(w, "v4.6.7")
	case "/api/v2/app/webapiVersion":
		_, _ = io.WriteString(w, "2.9.3")
	case "/api/v2/torrents/categories":
		_, _ = io.WriteString(w, `{"movies":{"name":"movies","savePath":"/data/movies"}}`)
	case "/api/v2/app/defaultSavePath":
		_, _ = io.WriteString(w, "/data")
	case "/api/v2/torrents/add":
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		file, _, _ := r.FormFile("torrents")
		data, _ := io.ReadAll(file)
		f.added = map[string]string{
			"torrent": string(data), "category": r.FormValue("category"),
			"paused": r.FormValue("paused"), "autoTMM": r.FormValue("autoTMM"),
			"skip_checking": r.FormValue("skip_checking"), "savepath": r.FormValue("savepath"),
			"contentLayout": r.FormValue("contentLayout"),
		}
		_, _ = io.WriteString(w, "Ok.")
	case "/api/v2/torrents/info":
		_, _ = io.WriteString(w, `[{"hash":"`+r.URL.Query().Get("hashes")+`","progress":1}]`)
	case "/api/v2/torrents/resume", "/api/v2/torrents/recheck":
		w.WriteHeader(http.StatusOK)
	case "/api/v2/torrents/delete":
		_ = r.ParseForm()
		f.deleteFs = r.PostForm.Get("deleteFiles")
	case "/api/v2/app/getDirectoryContent":
		if strings.HasPrefix(r.URL.Query().Get("dirPath"), `\\`) {
			http.Error(w, "Invalid directory path", http.StatusBadRequest)
			return
		}
		if r.URL.Query().Get("dirPath") != "/releases/SEED/X" || r.URL.Query().Get("withMetadata") != "true" {
			http.Error(w, "Directory does not exist", http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, `[{"name":"a.mkv","size":3,"type":"file"}]`)
	case "/api/v2/torrentcreator/addTask":
		_ = r.ParseForm()
		f.created = r.PostForm
		_, _ = io.WriteString(w, `{"taskID":"`+testTask+`"}`)
	case "/api/v2/torrentcreator/status":
		_, _ = io.WriteString(w, `[{"taskID":"`+r.URL.Query().Get("taskID")+`","status":"Finished"}]`)
	case "/api/v2/torrentcreator/torrentFile":
		_, _ = w.Write([]byte{'d', 0xff, 0x00, 'e'})
	case "/api/v2/torrentcreator/deleteTask":
		http.NotFound(w, r)
	default:
		http.NotFound(w, r)
	}
}

const testTask = "012ac1d2-b0ce-41ec-9e63-b735d0550cf6"

func TestQbittorrentCreatesTheHashes(t *testing.T) {
	fake := &fakeQbt{}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	create := func(op string, extra map[string]any) (map[string]any, error) {
		params := map[string]any{
			"client": "qbittorrent", "url": srv.URL, "username": "admin", "password": "secret", "op": op,
		}
		for k, v := range extra {
			params[k] = v
		}
		return TorrentClientCreate(context.Background(), Env{}, params)
	}
	out, err := create("list", map[string]any{"path": "/releases/SEED/X"})
	if err != nil || out["exists"] != true || !strings.Contains(out["body"].(string), "a.mkv") {
		t.Fatalf("list: %v %v", out, err)
	}
	if out, err = create("list", map[string]any{"path": "/nope"}); err != nil || out["exists"] != false {
		t.Fatalf("missing folder: %v %v", out, err)
	}
	if out, err = create("list", map[string]any{"path": `\\nas\x`}); err != nil || out["exists"] != false {
		t.Fatalf("a path of another system: %v %v", out, err)
	}
	out, err = create("start", map[string]any{"path": "/releases/SEED/X", "pieceLength": float64(1 << 20)})
	if err != nil || !strings.Contains(out["body"].(string), testTask) {
		t.Fatalf("start: %v %v", out, err)
	}
	for k, v := range map[string]string{
		"sourcePath": "/releases/SEED/X", "pieceSize": "1048576", "format": "v1", "private": "true",
		"startSeeding": "false", "optimizeAlignment": "false", "paddedFileSizeLimit": "-1",
		"ignoreDotfiles": "false", "trackers": "",
	} {
		if fake.created.Get(k) != v {
			t.Fatalf("addTask %s = %q, want %q", k, fake.created.Get(k), v)
		}
	}
	task := map[string]any{"task": testTask}
	if out, err = create("status", task); err != nil || !strings.Contains(out["body"].(string), "Finished") {
		t.Fatalf("status: %v %v", out, err)
	}
	out, err = create("file", task)
	if err != nil || out["torrent"] != base64.StdEncoding.EncodeToString([]byte{'d', 0xff, 0x00, 'e'}) {
		t.Fatalf("file: %v %v", out, err)
	}
	// A task the client no longer knows is already gone.
	if _, err = create("cancel", task); err != nil {
		t.Fatal(err)
	}
	for op, bad := range map[string]map[string]any{
		"list":   {"path": "relative/x"},
		"start":  {"path": "/x", "pieceLength": float64(1000)},
		"status": {"task": "../x"},
		"delete": {},
	} {
		if _, err := create(op, bad); err == nil || err.(*Error).Code != "bad_params" {
			t.Fatalf("%s accepted %v: %v", op, bad, err)
		}
	}
	// Seeding what the client hashed: in its own folder, without a second check.
	torrent := base64.StdEncoding.EncodeToString([]byte("d4:infod4:name1:aee"))
	if _, err := call(t, srv, "add", map[string]any{
		"torrent": torrent, "category": "movies", "savePath": "/releases/SEED", "hashedHere": true,
	}); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"skip_checking": "true", "savepath": "/releases/SEED", "autoTMM": "false", "paused": "true",
	} {
		if fake.added[k] != v {
			t.Fatalf("add %s = %q, want %q", k, fake.added[k], v)
		}
	}
}

const testHash = "0123456789abcdef0123456789abcdef01234567"

func call(t *testing.T, srv *httptest.Server, op string, extra map[string]any) (map[string]any, error) {
	t.Helper()
	params := map[string]any{
		"client": "qbittorrent", "url": srv.URL + "/", "username": "admin", "password": "secret",
		"op": op, "hash": testHash,
	}
	for k, v := range extra {
		params[k] = v
	}
	return TorrentClientCall(context.Background(), Env{}, params)
}

func TestQbittorrentProbeAddStartRemove(t *testing.T) {
	fake := &fakeQbt{}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	out, err := call(t, srv, "probe", nil)
	if err != nil {
		t.Fatal(err)
	}
	if out["version"] != "v4.6.7" || !strings.Contains(out["categories"].(string), "/data/movies") {
		t.Fatalf("probe: %v", out)
	}

	torrent := base64.StdEncoding.EncodeToString([]byte("d4:infod4:name1:aee"))
	if _, err := call(t, srv, "add", map[string]any{"torrent": torrent, "category": "movies"}); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"torrent": "d4:infod4:name1:aee", "category": "movies", "paused": "true",
		"autoTMM": "true", "skip_checking": "false", "contentLayout": "",
	}
	for k, v := range want {
		if fake.added[k] != v {
			t.Fatalf("add %s = %q, want %q", k, fake.added[k], v)
		}
	}

	// A torrent whose folder has another name on the disk: only its content is looked for.
	if out["canSkipRoot"] != true {
		t.Fatalf("probe does not announce skipRoot: %v", out)
	}
	for _, hashedHere := range []bool{false, true} {
		if _, err := call(t, srv, "add", map[string]any{
			"torrent": torrent, "category": "movies", "skipRoot": true, "savePath": "/data/movies/x",
			"hashedHere": hashedHere,
		}); err != nil {
			t.Fatal(err)
		}
		if fake.added["contentLayout"] != "NoSubfolder" || fake.added["savepath"] != "/data/movies/x" {
			t.Fatalf("skipRoot: %v", fake.added)
		}
	}

	info, err := call(t, srv, "info", nil)
	if err != nil || !strings.Contains(info["body"].(string), testHash) {
		t.Fatalf("info: %v %v", info, err)
	}
	// qBittorrent 4 has no torrents/start: the companion falls back to resume.
	if _, err := call(t, srv, "start", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, srv, "remove", map[string]any{"deleteFiles": "true"}); err != nil {
		t.Fatal(err)
	}
	if fake.deleteFs != "false" {
		t.Fatalf("remove must keep the files, sent deleteFiles=%q", fake.deleteFs)
	}
	joined := strings.Join(fake.calls, "\n")
	if !strings.Contains(joined, "POST /api/v2/torrents/start") || !strings.Contains(joined, "POST /api/v2/torrents/resume") {
		t.Fatalf("start fallback not used:\n%s", joined)
	}
}

func TestQbittorrentRefusesBadInput(t *testing.T) {
	fake := &fakeQbt{}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	if _, err := call(t, srv, "probe", map[string]any{"password": "wrong"}); err == nil || err.(*Error).Code != "client_auth" {
		t.Fatalf("wrong password: %v", err)
	}
	for _, bad := range []string{"ftp://x", "http://user:pw@host", "http://host/?a=1", "not a url"} {
		if _, err := call(t, srv, "probe", map[string]any{"url": bad}); err == nil || err.(*Error).Code != "bad_params" {
			t.Fatalf("url %q accepted: %v", bad, err)
		}
	}
	if _, err := call(t, srv, "info", map[string]any{"hash": "../../etc"}); err == nil {
		t.Fatal("bad hash accepted")
	}
	if _, err := call(t, srv, "shutdown", nil); err == nil {
		t.Fatal("unknown op accepted")
	}
	if _, err := TorrentClientCall(context.Background(), Env{}, map[string]any{"client": "other"}); err == nil {
		t.Fatal("unknown client accepted")
	}
	// A closed port is reported as unreachable, with the address.
	srv.Close()
	if _, err := call(t, srv, "probe", nil); err == nil || err.(*Error).Code != "client_unreachable" {
		t.Fatalf("closed port: %v", err)
	}
}

func TestQbittorrentLoginOfVersion52(t *testing.T) {
	fake := &fakeQbt{v52: true}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	if _, err := call(t, srv, "probe", nil); err != nil {
		t.Fatalf("a 204 login must be accepted: %v", err)
	}
	bad := map[string]any{"client": "qbittorrent", "url": srv.URL, "op": "probe",
		"username": "admin", "password": "wrong"}
	_, err := TorrentClientCall(context.Background(), Env{}, bad)
	if e, ok := err.(*Error); !ok || e.Code != "client_auth" {
		t.Fatalf("wrong password: %v", err)
	}
}

// TestQbittorrentLive reads (never changes) a real qBittorrent when RMC_QBT_URL is set.
func TestQbittorrentLive(t *testing.T) {
	url := os.Getenv("RMC_QBT_URL")
	if url == "" {
		t.Skip("RMC_QBT_URL not set")
	}
	out, err := TorrentClientCall(context.Background(), Env{}, map[string]any{
		"client": "qbittorrent", "url": url, "op": "probe",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"version", "webapiVersion", "defaultSavePath"} {
		t.Logf("%s = %v", k, out[k])
	}
	t.Logf("categories bytes = %d", len(out["categories"].(string)))
	if _, err := TorrentClientCall(context.Background(), Env{}, map[string]any{
		"client": "qbittorrent", "url": url, "op": "info", "hash": strings.Repeat("0", 40),
	}); err != nil {
		t.Fatal(err)
	}
}
