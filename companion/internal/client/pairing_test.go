package client

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// answers replies to each request with the next status and body; the last one repeats.
func answers(t *testing.T, list ...[2]any) (*httptest.Server, *int) {
	t.Helper()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		next := list[min(calls, len(list)-1)]
		calls++
		if next[0].(int) == 0 { // the connection drops
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		w.WriteHeader(next[0].(int))
		_, _ = io.WriteString(w, next[1].(string))
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestPairingSurvivesARestartOfTheServer(t *testing.T) {
	srv, calls := answers(t,
		[2]any{0, ""},
		[2]any{502, "<html>bad gateway</html>"},
		[2]any{200, `{"status":"approved","token":"t","username":"ann"}`},
	)
	got, err := WaitForApproval(context.Background(), srv.URL, &Pairing{ExpiresIn: 60, Interval: 1})
	if err != nil || got.Username != "ann" || *calls != 3 {
		t.Fatalf("%v %v after %d calls", got, err, *calls)
	}
}

func TestPairingStopsWhenTheCodeIsRefused(t *testing.T) {
	srv, calls := answers(t, [2]any{404, `{"detail":{"code":"unknown_pairing","message":"unknown code"}}`})
	_, err := WaitForApproval(context.Background(), srv.URL, &Pairing{ExpiresIn: 60, Interval: 1})
	if err == nil || err.Error() != "unknown code" || *calls != 1 {
		t.Fatalf("%v after %d calls", err, *calls)
	}
}

func TestPlainErrorSentencesAreShown(t *testing.T) {
	srv, _ := answers(t, [2]any{403, `{"detail":"Not from here"}`})
	_, err := StartPairing(context.Background(), srv.URL, "pc", "windows", "1")
	if err == nil || !strings.Contains(err.Error(), "Not from here") {
		t.Fatal(err)
	}
}
