// Package yaffs reads the stock firmware's yaffs2 file systems (rootFS, userFS)
// from the internal flash. The new kernel has no yaffs2 driver, and the stock
// Java application has to be copied from the box it is installed on.
//
// yaffs2 is a log: every page carries tags in its OOB bytes (which object, which
// 2 KiB piece of it), every block a sequence number. Reading all tags in the
// order they were written, later ones replacing earlier ones, gives the current
// state. This package only reads.
package yaffs

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"

	"ihc-fw/internal/nand"
)

const (
	tagsAt = 2 // tags follow the bad-block marker

	seqLowest  = 0x1000
	seqHighest = 0xefffff00

	extraInfo = 0x80000000 // chunk id: this is an object header with extras
	objMask   = 0x0fffffff

	idRoot      = 1
	idLostFound = 2
	idFirst     = 0x100 // below: root, lost+found, unlinked, deleted, checkpoint, summary
)

// Types of an Entry.
const (
	File     = 1
	Symlink  = 2
	Dir      = 3
	Hardlink = 4
	Special  = 5
)

// Entry is one name in the file system.
type Entry struct {
	Path string // relative, e.g. "utcs/controller/controller.jar"
	Type int
	Mode os.FileMode // permission bits only
	UID  int
	GID  int
	Time int64  // modification time, Unix seconds
	Size int64  // files
	Link string // symlinks: target; hard links: path of the file

	obj *object
}

type object struct {
	id, parent, typ uint32
	name, alias     string
	mode, uid, gid  uint32
	mtime           uint32
	size            int64
	equiv           uint32
	pages           []int32 // per 2 KiB piece: page number + 1, 0 = hole
	gone            bool
}

// FS is an opened file system.
type FS struct {
	dev  nand.Dev
	in   nand.Info
	objs map[uint32]*object

	// one-block read cache
	block     int
	data, oob []byte
}

type blockRef struct {
	seq uint32
	no  int
}

// Open reads all tags of the partition. progress may be nil.
func Open(dev nand.Dev, progress nand.Progress) (*FS, error) {
	in := dev.Info()
	fs := &FS{dev: dev, in: in, objs: map[uint32]*object{}, block: -1,
		data: make([]byte, in.BlockSize), oob: make([]byte, in.BlockSize/in.PageSize*in.OOBSize)}
	// First pass: the order of the blocks. Only the tags are kept, so that the
	// second pass needs no more flash reads than the object headers.
	tags := map[int][]byte{}
	var order []blockRef
	for b := 0; b < in.Blocks(); b++ {
		bad, err := dev.IsBad(b)
		if err != nil {
			return nil, err
		}
		if !bad {
			if err := fs.load(b); err != nil {
				return nil, err
			}
			if seq := binary.LittleEndian.Uint32(fs.oob[tagsAt:]); seq >= seqLowest && seq <= seqHighest {
				order = append(order, blockRef{seq, b})
				t := make([]byte, 0, len(fs.oob)/in.OOBSize*16)
				for p := 0; p < len(fs.oob); p += in.OOBSize {
					t = append(t, fs.oob[p+tagsAt:p+tagsAt+16]...)
				}
				tags[b] = t
			}
		}
		if progress != nil {
			progress(int64(b+1)*int64(in.BlockSize), in.Size)
		}
	}
	if len(order) == 0 {
		return nil, fmt.Errorf("%s: no yaffs2 file system found", in.Name)
	}
	sort.Slice(order, func(i, j int) bool { return order[i].seq < order[j].seq })
	for _, r := range order {
		if err := fs.replay(r, tags[r.no]); err != nil {
			return nil, err
		}
	}
	return fs, nil
}

func (fs *FS) load(b int) error {
	if fs.block == b {
		return nil
	}
	fs.block = -1
	if _, err := fs.dev.ReadBlock(b, fs.data, fs.oob); err != nil {
		return fmt.Errorf("%s block %d: %w", fs.in.Name, b, err)
	}
	fs.block = b
	return nil
}

func (fs *FS) page(n int) ([]byte, error) {
	per := fs.in.BlockSize / fs.in.PageSize
	if err := fs.load(n / per); err != nil {
		return nil, err
	}
	at := n % per * fs.in.PageSize
	return fs.data[at : at+fs.in.PageSize], nil
}

func (fs *FS) object(id uint32) *object {
	o := fs.objs[id]
	if o == nil {
		o = &object{id: id}
		fs.objs[id] = o
	}
	return o
}

func (fs *FS) replay(r blockRef, tags []byte) error {
	le := binary.LittleEndian
	for p := 0; p*16 < len(tags); p++ {
		t := tags[p*16:]
		if le.Uint32(t) != r.seq {
			continue // erased page
		}
		id, chunk, n := le.Uint32(t[4:]), le.Uint32(t[8:]), le.Uint32(t[12:])
		header := chunk == 0 || chunk&extraInfo != 0
		if header {
			id &= objMask // the top bits repeat the object type
		}
		if id < idFirst && id != idRoot && id != idLostFound {
			continue // checkpoint or block summary
		}
		pg := r.no*(fs.in.BlockSize/fs.in.PageSize) + p
		if header {
			if err := fs.header(id, pg); err != nil {
				return err
			}
			continue
		}
		if int64(chunk)*int64(fs.in.PageSize) > fs.in.Size || n > uint32(fs.in.PageSize) {
			return fmt.Errorf("%s: page %d has impossible tags", fs.in.Name, pg)
		}
		o := fs.object(id)
		for len(o.pages) < int(chunk) {
			o.pages = append(o.pages, 0)
		}
		o.pages[chunk-1] = int32(pg) + 1
		if end := int64(chunk-1)*int64(fs.in.PageSize) + int64(n); end > o.size {
			o.size = end // written after the last header
		}
	}
	return nil
}

func cstr(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}

// header applies an object header (struct yaffs_obj_hdr).
func (fs *FS) header(id uint32, pg int) error {
	h, err := fs.page(pg)
	if err != nil {
		return err
	}
	le := binary.LittleEndian
	u := func(at int) uint32 { return le.Uint32(h[at:]) }
	if u(0) < File || u(0) > Special {
		return fmt.Errorf("%s: page %d is not an object header", fs.in.Name, pg)
	}
	o := fs.object(id)
	o.typ, o.parent, o.name = u(0), u(4), cstr(h[10:266])
	o.mode, o.uid, o.gid, o.mtime = u(268), u(272), u(276), u(284)
	o.gone = false
	switch o.typ {
	case File:
		// What lies behind the size was cut off before this header was written.
		o.size = int64(u(292))
		if n := int((o.size + int64(fs.in.PageSize) - 1) / int64(fs.in.PageSize)); len(o.pages) > n {
			o.pages = o.pages[:n]
		}
	case Symlink:
		o.alias = cstr(h[300:460])
	case Hardlink:
		o.equiv = u(296)
	}
	// A rename over an existing file names the file it replaced.
	if s := u(504); s >= idFirst && s != ^uint32(0) && s != id {
		if old := fs.objs[s]; old != nil {
			old.gone = true
		}
	}
	return nil
}

// path returns the object's path; ok is false for deleted ones.
func (fs *FS) path(o *object) (string, bool) {
	p := ""
	for depth := 0; depth < 64; depth++ {
		if o == nil || o.gone || o.typ == 0 && o.id != idRoot {
			return "", false
		}
		if o.id == idRoot {
			return p, true
		}
		if o.name == "" || o.name == "." || o.name == ".." || bytes.ContainsAny([]byte(o.name), "/\\") {
			return "", false
		}
		p = path.Join(o.name, p)
		if o.parent == idRoot {
			return p, true
		}
		o = fs.objs[o.parent]
	}
	return "", false
}

// Entries lists everything, parents before their contents.
func (fs *FS) Entries() []Entry {
	var out []Entry
	for id, o := range fs.objs {
		if id < idFirst {
			continue
		}
		p, ok := fs.path(o)
		if !ok {
			continue
		}
		e := Entry{Path: p, Type: int(o.typ), Mode: os.FileMode(o.mode & 0o777), UID: int(o.uid), GID: int(o.gid),
			Time: int64(o.mtime), Size: o.size, Link: o.alias, obj: o}
		if o.typ == Hardlink {
			target := fs.objs[o.equiv]
			tp, ok := fs.path(target)
			if !ok || target.typ != File {
				// The original name is gone: this name now stands for the file.
				if target == nil || target.typ != File {
					continue
				}
				e.Type, e.obj, e.Size, e.Mode = File, target, target.size, os.FileMode(target.mode&0o777)
			} else {
				e.Link = tp
			}
		}
		if e.Type != File {
			e.Size = 0
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// Pos is where in the flash a file starts. Reading files in this order avoids
// loading the same blocks again and again.
func (e Entry) Pos() int {
	if e.Type == File && len(e.obj.pages) > 0 {
		return int(e.obj.pages[0])
	}
	return 0
}

// WriteTo copies a file's content to w.
func (fs *FS) WriteTo(w io.Writer, e Entry) error {
	if e.Type != File {
		return errors.New("not a file")
	}
	zero := make([]byte, fs.in.PageSize)
	for i, left := 0, e.obj.size; left > 0; i++ {
		buf := zero
		if i < len(e.obj.pages) && e.obj.pages[i] != 0 {
			var err error
			if buf, err = fs.page(int(e.obj.pages[i]) - 1); err != nil {
				return err
			}
		}
		n := min(left, int64(len(buf)))
		if _, err := w.Write(buf[:n]); err != nil {
			return err
		}
		left -= n
	}
	return nil
}
