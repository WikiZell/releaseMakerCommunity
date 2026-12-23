package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/websocket"

	"releasemakercommunity/companion/internal/client"
	"releasemakercommunity/companion/internal/config"
)

func TestWSURL(t *testing.T) {
	if got := WSURL("https://rm.example.com"); got != "wss://rm.example.com/api/device/ws" {
		t.Fatal(got)
	}
	if got := WSURL("http://127.0.0.1:8000"); got != "ws://127.0.0.1:8000/api/device/ws" {
		t.Fatal(got)
	}
}

func read(t *testing.T, ctx context.Context, c *websocket.Conn) map[string]any {
	t.Helper()
	_, data, err := c.Read(ctx)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var m map[string]any
	_ = json.Unmarshal(data, &m)
	return m
}

func write(ctx context.Context, c *websocket.Conn, v any) {
	data, _ := json.Marshal(v)
	_ = c.Write(ctx, websocket.MessageText, data)
}

func TestAgentAnswersJobsInsideRootsOnly(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "a.mkv"), []byte("x"), 0o644)
	got := make(chan []map[string]any, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer rmcd_good" {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		hello := read(t, ctx, c)
		write(ctx, c, map[string]any{"type": "welcome"})
		write(ctx, c, map[string]any{"type": "job", "jobId": "j1", "kind": "fs.list", "params": map[string]any{"path": root}})
		write(ctx, c, map[string]any{"type": "job", "jobId": "j2", "kind": "fs.list", "params": map[string]any{"path": os.TempDir()}})
		write(ctx, c, map[string]any{"type": "job", "jobId": "j3", "kind": "shell.exec", "params": map[string]any{"cmd": "rm"}})
		replies := []map[string]any{hello}
		for len(replies) < 4 {
			replies = append(replies, read(t, ctx, c))
		}
		got <- replies
		c.Close(4001, "unlinked")
	}))
	defer srv.Close()

	var states []State
	a := &Agent{
		Server:    srv.URL,
		Token:     "rmcd_good",
		LoadRoots: func() []config.Root { return []config.Root{{ID: "r1", Name: "m", Path: root}} },
		OnState:   func(s State, _ string) { states = append(states, s) },
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := a.Run(ctx)
	if !errors.Is(err, client.ErrUnauthorized) {
		t.Fatalf("close 4001 must stop the agent as unlinked, got %v", err)
	}
	replies := <-got
	hello := replies[0]
	if hello["type"] != "hello" || hello["roots"] == nil || hello["tools"] == nil {
		t.Fatalf("hello: %v", hello)
	}
	byJob := map[string]map[string]any{}
	for _, r := range replies[1:] {
		byJob[r["jobId"].(string)] = r
	}
	if byJob["j1"]["type"] != "result" {
		t.Fatalf("j1: %v", byJob["j1"])
	}
	if byJob["j2"]["type"] != "error" || byJob["j2"]["code"] != "outside_roots" {
		t.Fatalf("j2 must be refused: %v", byJob["j2"])
	}
	if byJob["j3"]["type"] != "error" || byJob["j3"]["code"] != "unknown_job" {
		t.Fatalf("j3 must be refused: %v", byJob["j3"])
	}
	if len(states) < 2 || states[1] != Connected || states[len(states)-1] != Unlinked {
		t.Fatalf("states: %v", states)
	}
}

func TestRevokedTokenStopsTheAgent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/device/me" {
			http.Error(w, `{"detail":{"code":"unauthorized"}}`, http.StatusUnauthorized)
			return
		}
		http.Error(w, "no", http.StatusForbidden) // the socket is refused before accept
	}))
	defer srv.Close()
	a := &Agent{Server: srv.URL, Token: "rmcd_revoked"}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := a.Run(ctx); !errors.Is(err, client.ErrUnauthorized) {
		t.Fatalf("got %v", err)
	}
}

func TestAgentReportsTheComputerLoad(t *testing.T) {
	old := loadInterval
	loadInterval = 50 * time.Millisecond
	defer func() { loadInterval = old }()
	got := make(chan map[string]any, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		read(t, r.Context(), c) // hello
		for {
			if m := read(t, r.Context(), c); m["type"] == "load" {
				got <- m
				break
			}
		}
		c.Close(4001, "unlinked")
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = (&Agent{Server: srv.URL, Token: "x"}).Run(ctx)
	sample, _ := (<-got)["load"].(map[string]any)
	if total, _ := sample["memTotal"].(float64); total <= 0 {
		t.Fatalf("load: %v", sample)
	}
}
