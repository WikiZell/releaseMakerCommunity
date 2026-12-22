package logfile

import (
	"os"
	"strings"
	"testing"

	"releasemakercommunity/companion/internal/config"
)

func TestLogWritesAndRotates(t *testing.T) {
	config.SetDir(t.TempDir())
	t.Cleanup(func() { config.SetDir("") })
	l := Open()
	l.Printf("connected to %s", "https://example.test")
	p, _ := Path()
	data, err := os.ReadFile(p)
	if err != nil || !strings.Contains(string(data), "connected to https://example.test") {
		t.Fatalf("log: %q %v", data, err)
	}
	big := strings.Repeat("x", 1<<20)
	l.Printf("%s", big)
	l.Printf("after rotation")
	if _, err := os.Stat(p + ".1"); err != nil {
		t.Fatalf("not rotated: %v", err)
	}
	data, _ = os.ReadFile(p)
	if !strings.Contains(string(data), "after rotation") || len(data) > 1000 {
		t.Fatalf("new log: %d bytes", len(data))
	}
}
