//go:build linux

package sysstat

import (
	"fmt"
	"os"
	"strings"
	"syscall"
)

// Sample reads CPU/memory/storage usage now. CPU % is measured against the
// previous call, so the first call returns 0% CPU.
func (s *Sampler) Sample() Metrics {
	var m Metrics

	if f, err := os.Open("/proc/stat"); err == nil {
		cur, ok := parseProcStat(f)
		f.Close()
		if ok {
			s.mu.Lock()
			if s.havePrev {
				m.CPUPercent = cpuPercent(s.prev, cur)
			}
			s.prev, s.havePrev = cur, true
			s.mu.Unlock()
		}
	}

	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		fmt.Sscanf(string(b), "%f", &m.Load1)
	}

	if f, err := os.Open("/proc/meminfo"); err == nil {
		total, avail := parseMemInfo(f)
		f.Close()
		m.MemTotal = total
		if avail <= total {
			m.MemUsed = total - avail
		}
		m.MemPercent = pct(m.MemUsed, total)
	}

	dir := s.StorageDir
	if dir == "" {
		dir = "/"
	}
	mounts, _ := os.ReadFile("/proc/mounts")
	usb, onUSB := usbDisks(string(mounts), dir)
	// Controller data partition (the legacy "Storage" tile) + the Disks list.
	if used, total, ok := diskUsage(dir); ok {
		m.StorageTotal, m.StorageUsed, m.StoragePercent = total, used, pct(used, total)
		if !onUSB {
			m.Disks = append(m.Disks, DiskInfo{Name: "Data", Path: dir, Used: used, Total: total, Percent: pct(used, total)})
		}
	}
	for _, dirs := range usb {
		d := DiskInfo{Name: "USB stick", Path: dirs[0]}
		for _, p := range dirs {
			if used, total, ok := diskUsage(p); ok {
				d.Used, d.Total = d.Used+used, d.Total+total
			}
		}
		if d.Total > 0 {
			d.Percent = pct(d.Used, d.Total)
			m.Disks = append(m.Disks, d)
		}
	}
	// Removable SD card, if one is mounted (/dev/mmcblk*).
	if mp := sdMount(); mp != "" && mp != dir {
		if used, total, ok := diskUsage(mp); ok {
			m.Disks = append(m.Disks, DiskInfo{Name: "SD card", Path: mp, Used: used, Total: total, Percent: pct(used, total)})
		}
	}
	// System root (flash), when it isn't the data partition.
	if dir != "/" {
		if used, total, ok := diskUsage("/"); ok {
			m.Disks = append(m.Disks, DiskInfo{Name: "System", Path: "/", Used: used, Total: total, Percent: pct(used, total)})
		}
	}

	return m
}

// diskUsage returns used/total bytes for the filesystem containing path.
func diskUsage(path string) (used, total uint64, ok bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, false
	}
	bs := uint64(st.Bsize)
	total = st.Blocks * bs
	free := st.Bavail * bs
	if free <= total {
		used = total - free
	}
	return used, total, true
}

// sdMount returns the mount point of the first mounted SD/MMC card
// (/dev/mmcblk*), or "" if none is mounted.
func sdMount() string {
	b, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && strings.HasPrefix(f[0], "/dev/mmcblk") {
			return f[1]
		}
	}
	return ""
}
