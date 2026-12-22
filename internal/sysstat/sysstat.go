// Package sysstat samples the controller's CPU, memory and storage usage for the
// web "System" view — a task-manager-style readout. OS-specific reads live in
// sysstat_linux.go; this file holds the sampler state and the pure parsers of the
// /proc formats, which are unit-tested on the host.
package sysstat

import (
	"bufio"
	"io"
	"strconv"
	"strings"
	"sync"
)

// Metrics is one snapshot, JSON-encoded for GET /api/metrics.
type Metrics struct {
	CPUPercent     float64 `json:"cpu_percent"`
	Load1          float64 `json:"load1"`
	MemUsed        uint64  `json:"mem_used"`
	MemTotal       uint64  `json:"mem_total"`
	MemPercent     float64 `json:"mem_percent"`
	StorageUsed    uint64  `json:"storage_used"` // the controller data partition (legacy tile)
	StorageTotal   uint64  `json:"storage_total"`
	StoragePercent float64 `json:"storage_percent"`
	// Disks lists each mounted filesystem worth showing: the controller data
	// partition, the removable SD card (if present) and the system root.
	Disks []DiskInfo `json:"disks"`
}

// DiskInfo is usage for one filesystem.
type DiskInfo struct {
	Name    string  `json:"name"` // "Data" | "SD card" | "System"
	Path    string  `json:"path"`
	Used    uint64  `json:"used"`
	Total   uint64  `json:"total"`
	Percent float64 `json:"percent"`
}

// Sampler holds the previous CPU reading so it can report busy % over the
// interval between calls. Safe for concurrent use.
type Sampler struct {
	StorageDir string

	mu       sync.Mutex
	prev     cpuSample
	havePrev bool
}

// New returns a Sampler measuring free space on storageDir (and "/").
func New(storageDir string) *Sampler { return &Sampler{StorageDir: storageDir} }

type cpuSample struct{ total, idle uint64 }

// parseProcStat reads the aggregate "cpu" line of /proc/stat.
func parseProcStat(r io.Reader) (cpuSample, bool) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 5 || f[0] != "cpu" {
			continue
		}
		var s cpuSample
		for i, v := range f[1:] {
			n, _ := strconv.ParseUint(v, 10, 64)
			s.total += n
			if i == 3 || i == 4 { // idle + iowait
				s.idle += n
			}
		}
		return s, true
	}
	return cpuSample{}, false
}

// parseMemInfo reads MemTotal and an "available" figure (MemAvailable if present,
// else MemFree+Buffers+Cached) from /proc/meminfo, in bytes.
func parseMemInfo(r io.Reader) (total, available uint64) {
	var memFree, buffers, cached uint64
	haveAvail := false
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 {
			continue
		}
		v, _ := strconv.ParseUint(f[1], 10, 64) // kB
		switch strings.TrimSuffix(f[0], ":") {
		case "MemTotal":
			total = v * 1024
		case "MemAvailable":
			available = v * 1024
			haveAvail = true
		case "MemFree":
			memFree = v * 1024
		case "Buffers":
			buffers = v * 1024
		case "Cached":
			cached = v * 1024
		}
	}
	if !haveAvail {
		available = memFree + buffers + cached
	}
	return total, available
}

// cpuPercent is the busy fraction between two samples, clamped to [0,100].
func cpuPercent(prev, cur cpuSample) float64 {
	dt := cur.total - prev.total
	di := cur.idle - prev.idle
	if dt == 0 || di > dt {
		return 0
	}
	busy := float64(dt-di) / float64(dt) * 100
	if busy < 0 {
		busy = 0
	} else if busy > 100 {
		busy = 100
	}
	return busy
}

func pct(used, total uint64) float64 {
	if total == 0 {
		return 0
	}
	return float64(used) / float64(total) * 100
}
