package sysstat

import (
	"strings"
	"testing"
)

func TestParseProcStat(t *testing.T) {
	s, ok := parseProcStat(strings.NewReader("cpu  100 0 100 700 100 0 0 0 0 0\ncpu0 ...\n"))
	if !ok {
		t.Fatal("parseProcStat not ok")
	}
	if s.total != 1000 || s.idle != 800 { // idle 700 + iowait 100
		t.Fatalf("got total=%d idle=%d want 1000/800", s.total, s.idle)
	}
}

func TestCPUPercentDelta(t *testing.T) {
	prev, _ := parseProcStat(strings.NewReader("cpu 100 0 100 700 100 0 0 0"))
	cur, _ := parseProcStat(strings.NewReader("cpu 200 0 200 1300 100 0 0 0"))
	// delta total = 1800-1000 = 800; delta idle = 1400-800 = 600; busy = 200/800 = 25%
	if got := cpuPercent(prev, cur); got < 24.9 || got > 25.1 {
		t.Fatalf("cpuPercent = %.2f, want 25", got)
	}
}

func TestParseMemInfoAvailable(t *testing.T) {
	total, avail := parseMemInfo(strings.NewReader("MemTotal: 1000 kB\nMemAvailable: 400 kB\nMemFree: 100 kB\n"))
	if total != 1000*1024 || avail != 400*1024 {
		t.Fatalf("got total=%d avail=%d", total, avail)
	}
}

func TestParseMemInfoFallback(t *testing.T) {
	// No MemAvailable -> MemFree+Buffers+Cached.
	total, avail := parseMemInfo(strings.NewReader("MemTotal: 1000 kB\nMemFree: 100 kB\nBuffers: 50 kB\nCached: 150 kB\n"))
	if total != 1000*1024 || avail != 300*1024 {
		t.Fatalf("got total=%d avail=%d want 1024000/307200", total, avail)
	}
}
