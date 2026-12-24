package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"releasemakercommunity/companion/internal/jobs"
)

// The server can neither list nor approve folders that are not approved yet.
func TestServerCannotLookOutsideApprovedFolders(t *testing.T) {
	for _, kind := range []string{"host.browse", "roots.add"} {
		_, err := Handle(context.Background(), jobs.Env{}, kind, map[string]any{"path": t.TempDir()}, nil)
		if e, ok := err.(*jobs.Error); !ok || e.Code != "unknown_job" {
			t.Fatalf("%s must not exist: %v", kind, err)
		}
	}
}

func TestExportFolderFollowsBothSides(t *testing.T) {
	told := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		read(t, r.Context(), c) // hello
		write(r.Context(), c, map[string]any{"type": "welcome", "exportPath": "old"})
		for {
			if m := read(t, r.Context(), c); m["type"] == "exportFolder" {
				told <- m["path"].(string)
				break
			}
		}
		write(r.Context(), c, map[string]any{"type": "exportFolder", "path": "here"})
		write(r.Context(), c, map[string]any{"type": "exportFolder", "path": "from the web"})
		time.Sleep(200 * time.Millisecond)
		c.Close(4001, "done")
	}))
	defer srv.Close()

	var mu sync.Mutex
	path, changed := "here", true // chosen while the companion was offline
	a := &Agent{
		Server: srv.URL, Token: "x",
		ExportFolder:    func() (string, bool) { mu.Lock(); defer mu.Unlock(); return path, changed },
		SetExportFolder: func(p string) { mu.Lock(); defer mu.Unlock(); path, changed = p, false },
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = a.Run(ctx)
	if got := <-told; got != "here" {
		t.Fatalf("the choice made here must win over the server's: %q", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if path != "from the web" || changed {
		t.Fatalf("a later choice on the website must arrive: %q %v", path, changed)
	}
}
