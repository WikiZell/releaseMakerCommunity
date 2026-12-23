// Package load samples how busy this computer is: CPU, memory, disk reads and network
// receive. The web app shows it next to the running activity. Numbers only: no process
// names, paths or addresses.
package load

import (
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/net"
)

// Sample is one reading. A nil field could not be read on this system.
type Sample struct {
	CPU      *float64 `json:"cpu"`      // percent of all cores
	MemUsed  *uint64  `json:"memUsed"`  // bytes
	MemTotal *uint64  `json:"memTotal"` // bytes
	DiskRead *float64 `json:"diskRead"` // bytes per second, all local disks
	NetRecv  *float64 `json:"netRecv"`  // bytes per second, busiest network interface
}

// Meter turns the system's counters into rates between two calls of Read.
type Meter struct {
	at   time.Time
	disk map[string]uint64
	net  map[string]uint64
}

// New starts measuring: the first Read gives the rates since now.
func New() *Meter {
	m := &Meter{at: time.Now(), disk: diskReads(), net: netReceived()}
	_, _ = cpu.Percent(0, false)
	return m
}

// Read samples the computer now.
func (m *Meter) Read() Sample {
	var s Sample
	if p, err := cpu.Percent(0, false); err == nil && len(p) == 1 {
		s.CPU = &p[0]
	}
	if v, err := mem.VirtualMemory(); err == nil && v.Total > 0 {
		used, total := v.Total-min(v.Available, v.Total), v.Total
		s.MemUsed, s.MemTotal = &used, &total
	}
	now, disks, nets := time.Now(), diskReads(), netReceived()
	if secs := now.Sub(m.at).Seconds(); secs > 0 {
		s.DiskRead = rate(m.disk, disks, secs, func(sum, one float64) float64 { return sum + one })
		// The same traffic counts on the card and on its virtual switches or bridges:
		// the busiest interface is the real figure, a sum would double it.
		s.NetRecv = rate(m.net, nets, secs, func(best, one float64) float64 { return max(best, one) })
	}
	m.at, m.disk, m.net = now, disks, nets
	return s
}

func rate(before, after map[string]uint64, secs float64, join func(float64, float64) float64) *float64 {
	if len(after) == 0 {
		return nil
	}
	total := 0.0
	for name, count := range after {
		// A new device or a counter that restarted has no rate yet.
		if old, ok := before[name]; ok && count >= old {
			total = join(total, float64(count-old)/secs)
		}
	}
	return &total
}

func diskReads() map[string]uint64 {
	counters, err := disk.IOCounters()
	if err != nil {
		return nil
	}
	out := map[string]uint64{}
	for name, c := range counters {
		if runtime.GOOS == "linux" && !wholeDisk(name) {
			continue
		}
		out[name] = c.ReadBytes
	}
	return out
}

// wholeDisk skips partitions and mapped devices, whose reads their disk already counts.
func wholeDisk(name string) bool {
	for _, prefix := range []string{"loop", "ram", "zram", "dm-", "md", "sr"} {
		if strings.HasPrefix(name, prefix) {
			return false
		}
	}
	_, err := os.Stat("/sys/block/" + name)
	return err == nil
}

func netReceived() map[string]uint64 {
	counters, err := net.IOCounters(true)
	if err != nil {
		return nil
	}
	out := map[string]uint64{}
	for _, c := range counters {
		if c.Name == "lo" || c.Name == "lo0" || strings.HasPrefix(c.Name, "Loopback") {
			continue
		}
		out[c.Name] = c.BytesRecv
	}
	return out
}
