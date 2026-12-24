// Package stick lets the data partition of the USB stick grow to the end of the stick.
// The image written to a stick is small, so that it fits all of them.
package stick

import (
	"encoding/binary"
	"errors"
	"sync"
)

// Info says how much of the stick the data area uses.
type Info struct {
	Supported bool  `json:"supported"` // the data area is on a stick made from the image
	Size      int64 `json:"size"`      // bytes of the data area
	Disk      int64 `json:"disk"`      // bytes of the whole stick
	CanGrow   bool  `json:"can_grow"`

	Growing bool   `json:"growing,omitempty"` // Size rises meanwhile
	Error   string `json:"error,omitempty"`   // why the last try failed
}

// Grower grows the data area in the background; a large, slow stick takes a minute.
type Grower struct {
	Dir  string
	Done func(Info, error) // called when it ends

	mu      sync.Mutex
	growing bool
	err     error
	read    func(string) Info // for tests
	grow    func(string) (Info, error)
}

// State describes the stick and what is being done to it.
func (g *Grower) State() Info {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.state()
}

func (g *Grower) state() Info {
	read := Read
	if g.read != nil {
		read = g.read
	}
	i := read(g.Dir)
	i.Growing = g.growing
	if g.err != nil {
		i.Error = g.err.Error()
	}
	return i
}

// Start begins to grow, unless that is running already or there is nothing to gain.
func (g *Grower) Start() Info {
	g.mu.Lock()
	defer g.mu.Unlock()
	if i := g.state(); g.growing || !i.CanGrow {
		return i
	}
	grow := Grow
	if g.grow != nil {
		grow = g.grow
	}
	g.growing, g.err = true, nil
	go func() {
		i, err := grow(g.Dir)
		g.mu.Lock()
		g.growing, g.err = false, err
		g.mu.Unlock()
		if g.Done != nil {
			g.Done(i, err)
		}
	}()
	return g.state()
}

const (
	sector = 512
	align  = 2048 // sectors; as the image's partitions
	// worthIt: less than this at the end is not offered
	worthIt = 64 << 20 / sector
)

var errLayout = errors.New("the stick has other partitions than the ones it was made with")

// target returns the largest size, in sectors, that partition number part can have.
// mbr is the disk's first sector, disk its size in sectors. The partition must be a
// Linux one, start where the kernel says, and be the last on the disk.
func target(mbr []byte, part int, start, disk int64) (int64, error) {
	if len(mbr) != sector || mbr[510] != 0x55 || mbr[511] != 0xaa || part < 1 || part > 4 {
		return 0, errLayout
	}
	for i := range 4 {
		e := mbr[446+16*i:]
		first, n := int64(binary.LittleEndian.Uint32(e[8:])), int64(binary.LittleEndian.Uint32(e[12:]))
		switch {
		case i == part-1:
			if e[4] != 0x83 || first != start || n == 0 {
				return 0, errLayout
			}
		case e[4] == 0 && n == 0:
		case e[4] == 0xee || first >= start: // GPT, or something behind it
			return 0, errLayout
		}
	}
	end := min(disk, 1<<32) / align * align // what an MBR can describe
	if end <= start {
		return 0, errLayout
	}
	return min(end-start, 1<<32-1), nil
}

// withSize returns the first sector with a new size for the partition.
func withSize(mbr []byte, part int, sectors int64) []byte {
	out := append([]byte(nil), mbr...)
	e := out[446+16*(part-1):]
	copy(e[5:8], []byte{0xfe, 0xff, 0xff}) // the end in old geometry: "use the numbers"
	binary.LittleEndian.PutUint32(e[12:], uint32(sectors))
	return out
}
