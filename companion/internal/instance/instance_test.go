package instance

import (
	"errors"
	"testing"
	"time"

	"releasemakercommunity/companion/internal/config"
)

func TestOnlyOneCompanionPerSettingsFolder(t *testing.T) {
	config.SetDir(t.TempDir())
	t.Cleanup(func() { config.SetDir("") })
	release, err := Acquire(0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(300 * time.Millisecond); !errors.Is(err, ErrRunning) {
		t.Fatalf("second companion: got %v, want ErrRunning", err)
	}
	// Another settings folder is another companion.
	config.SetDir(t.TempDir())
	other, err := Acquire(0)
	if err != nil {
		t.Fatalf("other folder: %v", err)
	}
	other()
	release()
}

func TestWaitsForACompanionThatIsClosing(t *testing.T) {
	config.SetDir(t.TempDir())
	t.Cleanup(func() { config.SetDir("") })
	release, err := Acquire(0)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		release()
	}()
	next, err := Acquire(5 * time.Second)
	if err != nil {
		t.Fatalf("after the first one closed: %v", err)
	}
	next()
}
