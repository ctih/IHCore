package sysstat

import (
	"fmt"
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

func TestUSBDisks(t *testing.T) {
	const storage = "/mnt/fsuser-1/utcs/controller/storage"
	for _, c := range []struct {
		name, mounts string
		want         string
		on           bool
	}{
		{"from the stick", "rootfs / rootfs rw 0 0\n/dev/sda1 /mnt/stick vfat ro 0 0\n/dev/sda2 /mnt/fsuser-1 ext4 rw 0 0\n/dev/mmcblk0p1 /mnt/mmcblk0p1 vfat rw 0 0\n", "[[/mnt/stick /mnt/fsuser-1]]", true},
		{"stock Java's second mount", "/dev/sda2 /mnt/fsuser-1 ext4 rw 0 0\n/dev/sda2 /mnt/fsuser-1/stock/x ext4 rw 0 0\n", "[[/mnt/fsuser-1]]", true},
		{"internal memory, stick plugged in", "ubi0:data /mnt/fsuser-1 ubifs rw 0 0\n/dev/sda1 /mnt/stick vfat ro 0 0\n", "[[/mnt/stick]]", false},
		{"internal memory only", "/dev/mtdblock6 /mnt/fsuser-1 yaffs2 rw 0 0\n", "[]", false},
		{"two disks", "/dev/sdb1 /run/other vfat rw 0 0\n/dev/sda2 /mnt/fsuser-1 ext4 rw 0 0\n", "[[/mnt/fsuser-1] [/run/other]]", true},
		{"a name that only begins alike", "/dev/sda2 /mnt/fsuser ext4 rw 0 0\nrootfs / rootfs rw 0 0\n", "[[/mnt/fsuser]]", false},
	} {
		d, on := usbDisks(c.mounts, storage)
		if fmt.Sprint(d) != c.want || on != c.on {
			t.Errorf("%s: %v, %v", c.name, d, on)
		}
	}
}
