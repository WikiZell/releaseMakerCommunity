package load

import (
	"testing"
	"time"
)

func TestReadGivesPlausibleNumbers(t *testing.T) {
	m := New()
	time.Sleep(300 * time.Millisecond)
	s := m.Read()
	if s.CPU == nil || *s.CPU < 0 || *s.CPU > 100 {
		t.Fatalf("cpu: %v", s.CPU)
	}
	if s.MemTotal == nil || s.MemUsed == nil || *s.MemUsed == 0 || *s.MemUsed > *s.MemTotal {
		t.Fatalf("memory: %v of %v", s.MemUsed, s.MemTotal)
	}
	for name, v := range map[string]*float64{"disk": s.DiskRead, "net": s.NetRecv} {
		if v != nil && *v < 0 {
			t.Fatalf("%s: %v", name, *v)
		}
		if v != nil {
			t.Logf("%s: %.0f B/s", name, *v)
		}
	}
}

func TestRates(t *testing.T) {
	before := map[string]uint64{"a": 100, "b": 50, "reset": 900}
	after := map[string]uint64{"a": 300, "b": 150, "reset": 10, "new": 5000}
	sum := rate(before, after, 2, func(x, y float64) float64 { return x + y })
	if *sum != 150 {
		t.Fatalf("a restarted counter or a new disk must not count: %v", *sum)
	}
	best := rate(before, after, 2, func(x, y float64) float64 { return max(x, y) })
	if *best != 100 {
		t.Fatalf("busiest: %v", *best)
	}
	if rate(before, nil, 2, nil) != nil {
		t.Fatal("nothing readable must be unknown, not zero")
	}
}
