package client

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestServerVersionIsTheCompanionsOwn(t *testing.T) {
	for body, want := range map[string]string{
		`{"status":"ok","version":"0.6.0","companion":"0.4.7"}`: "0.4.7",
		// Servers before 0.4.7 had one version for everything.
		`{"status":"ok","version":"0.4.6"}`: "0.4.6",
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, body)
		}))
		got, err := ServerVersion(context.Background(), srv.URL)
		srv.Close()
		if err != nil || got != want {
			t.Fatalf("%s: %q %v", body, got, err)
		}
	}
}
