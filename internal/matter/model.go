package matter

import (
	"slices"
)

// The model of what the controller shows: endpoints (devices) with clusters (groups of
// attributes and commands). Endpoint 0 is the controller itself, 1 the bridge, and the
// lamps and sensors follow.

const (
	firstDevice    = 2
	typeRoot       = 0x0016
	typeAggregator = 0x000E
	typeBridged    = 0x0013
	typePower      = 0x0011
)

// Results of reading, writing and commands. The upper byte is a result that only the
// cluster knows.
type status uint16

const (
	ok                   status = 0x00
	failure              status = 0x01
	unsupportedAccess    status = 0x7E
	unsupportedEndpoint  status = 0x7F
	invalidAction        status = 0x80
	unsupportedCommand   status = 0x81
	invalidCommand       status = 0x85
	unsupportedAttribute status = 0x86
	constraintError      status = 0x87
	unsupportedWrite     status = 0x88
	resourceExhausted    status = 0x89
	notFound             status = 0x8B
	timedOut             status = 0x94
	unsupportedCluster   status = 0xC3
	needsTimed           status = 0xC6
	failsafeRequired     status = 0xCA
	noStatus             status = 0xFF // the command answers with data
)

// What someone may do, each including the ones before.
type privilege uint8

const (
	view privilege = iota + 1
	proxyView
	operate
	manage
	administer
)

// ctx is who asks, and for which endpoint.
type ctx struct {
	n        *Node
	e        *endpoint
	s        *session
	filtered bool // only what belongs to the app that asks
	cluster  uint32
}

// attribute is a value of a cluster. write gets add=true for one more entry of a list.
type attribute struct {
	id     uint32
	read   func(c *ctx, w *Writer, t Tag)
	write  func(c *ctx, v Value, add bool) status
	reads  privilege // 0 = view
	writes privilege // 0 = operate
}

// command is something a cluster can do. It writes the fields of its answer to w, if it
// has one.
type command struct {
	id     uint32
	answer int // number of the answer, or none
	needs  privilege
	timed  bool
	run    func(c *ctx, v Value, w *Writer) status
}

const none = -1

type cluster struct {
	id       uint32
	revision uint16
	features uint32
	attrs    []attribute
	commands []command
}

type endpoint struct {
	id       uint16
	types    []uint32
	clusters []*cluster
	versions []uint32 // of the data of each cluster; changes with it
	device   *device
}

type model struct {
	endpoints []*endpoint // sorted by id
	devices   map[int]*device
	rooms     []room
}

type room struct {
	name      string
	endpoints []uint16
}

func newEndpoint(id uint16, types []uint32, clusters ...*cluster) *endpoint {
	e := &endpoint{id: id, types: types, clusters: append([]*cluster{descriptor}, clusters...)}
	slices.SortFunc(e.clusters, func(a, b *cluster) int { return int(a.id) - int(b.id) })
	for range e.clusters {
		e.versions = append(e.versions, newCounter())
	}
	return e
}

func (n *Node) endpoint(id uint16) *endpoint {
	i, found := slices.BinarySearchFunc(n.model.endpoints, id, func(e *endpoint, id uint16) int { return int(e.id) - int(id) })
	if !found {
		return nil
	}
	return n.model.endpoints[i]
}

func (e *endpoint) cluster(id uint32) (*cluster, int) {
	for i, c := range e.clusters {
		if c.id == id {
			return c, i
		}
	}
	return nil, -1
}

func (c *cluster) attribute(id uint32) *attribute {
	for i := range c.attrs {
		if c.attrs[i].id == id {
			return &c.attrs[i]
		}
	}
	for i := range everyCluster {
		if everyCluster[i].id == id {
			return &everyCluster[i]
		}
	}
	return nil
}

func (c *cluster) command(id uint32) *command {
	for i := range c.commands {
		if c.commands[i].id == id {
			return &c.commands[i]
		}
	}
	return nil
}

// Attributes that every cluster has. They need to know their cluster.
var everyCluster []attribute

func init() {
	list := func(w *Writer, t Tag, ids []uint32) {
		slices.Sort(ids)
		w.Array(t)
		for _, id := range slices.Compact(ids) {
			w.Uint(Anon, uint64(id))
		}
		w.End()
	}
	own := func(c *ctx) *cluster { k, _ := c.e.cluster(c.cluster); return k }
	everyCluster = []attribute{
		{id: 0xFFF8, read: func(c *ctx, w *Writer, t Tag) {
			var ids []uint32
			for _, k := range own(c).commands {
				if k.answer != none {
					ids = append(ids, uint32(k.answer))
				}
			}
			list(w, t, ids)
		}},
		{id: 0xFFF9, read: func(c *ctx, w *Writer, t Tag) {
			var ids []uint32
			for _, k := range own(c).commands {
				ids = append(ids, k.id)
			}
			list(w, t, ids)
		}},
		{id: 0xFFFB, read: func(c *ctx, w *Writer, t Tag) {
			ids := []uint32{0xFFF8, 0xFFF9, 0xFFFB, 0xFFFC, 0xFFFD}
			for _, a := range own(c).attrs {
				ids = append(ids, a.id)
			}
			list(w, t, ids)
		}},
		{id: 0xFFFC, read: func(c *ctx, w *Writer, t Tag) { w.Uint(t, uint64(own(c).features)) }},
		{id: 0xFFFD, read: func(c *ctx, w *Writer, t Tag) { w.Uint(t, uint64(own(c).revision)) }},
	}
}

// Shorthands for attributes that are always the same.
func fixed(id uint32, v uint64) attribute {
	return attribute{id: id, read: func(_ *ctx, w *Writer, t Tag) { w.Uint(t, v) }}
}

func fixedNull(id uint32) attribute {
	return attribute{id: id, read: func(_ *ctx, w *Writer, t Tag) { w.Null(t) }}
}

func fixedBool(id uint32, v bool) attribute {
	return attribute{id: id, read: func(_ *ctx, w *Writer, t Tag) { w.Bool(t, v) }}
}

func text(id uint32, f func(c *ctx) string) attribute {
	return attribute{id: id, read: func(c *ctx, w *Writer, t Tag) { w.Text(t, f(c)) }}
}

func number(id uint32, f func(c *ctx) uint64) attribute {
	return attribute{id: id, read: func(c *ctx, w *Writer, t Tag) { w.Uint(t, f(c)) }}
}

// access is an entry of who may do what. An app writes them for itself.
type access struct {
	Privilege privilege
	Mode      uint8 // 2 = connection with certificates, 3 = group
	Subjects  []uint64
	Targets   []target
}

type target struct {
	Cluster  *uint32
	Endpoint *uint16
	Type     *uint32
}

const byCertificate = 2

// may reports whether the one who asks may do this. Whoever knows the setup code may
// do everything until the controller is set up.
func (c *ctx) may(p privilege, cluster uint32) bool {
	if p == 0 {
		p = view
	}
	if c.s.peerNode == 0 {
		return true
	}
	if c.s.fabric == nil {
		return false
	}
	for _, a := range c.s.fabric.ACL {
		if a.Mode != byCertificate || !a.Privilege.covers(p) {
			continue
		}
		if len(a.Subjects) > 0 && !slices.ContainsFunc(a.Subjects, c.s.isSubject) {
			continue
		}
		if len(a.Targets) == 0 || slices.ContainsFunc(a.Targets, func(t target) bool {
			return (t.Cluster == nil || *t.Cluster == cluster) && (t.Endpoint == nil || *t.Endpoint == c.e.id) &&
				(t.Type == nil || slices.Contains(c.e.types, *t.Type))
		}) {
			return true
		}
	}
	return false
}

func (p privilege) covers(need privilege) bool {
	if p == proxyView {
		return need == view || need == proxyView
	}
	return p >= need
}

// isSubject: a subject is the number of a node, or a group of them with a version.
func (s *session) isSubject(id uint64) bool {
	if id>>32 != 0xFFFFFFFD {
		return id == s.peerNode
	}
	for _, t := range s.tags {
		if t>>16 == uint32(id)>>16 && t&0xFFFF >= uint32(id)&0xFFFF {
			return true
		}
	}
	return false
}
