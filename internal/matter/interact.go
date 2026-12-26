package matter

import (
	"slices"
	"time"
)

// Reading, writing, commands and subscriptions: the "interaction model" of Matter.

const (
	imStatus         = 0x01
	imRead           = 0x02
	imSubscribe      = 0x03
	imSubscribed     = 0x04
	imReport         = 0x05
	imWrite          = 0x06
	imWritten        = 0x07
	imInvoke         = 0x08
	imInvoked        = 0x09
	imTimed          = 0x0A
	imRevision   Tag = 0xFF

	// reportLimit is what a report may take of a packet, next to its headers.
	reportLimit = maxMessage - 60

	maxSubscriptions = 32

	// reportEvery is how long an app hears nothing at most. When the controller was
	// restarted, an app notices only after that that it must subscribe again.
	reportEvery = 60
)

// wanted is a path in a request. Without a part it means all of them.
type wanted struct {
	endpoint           uint16
	cluster, attribute uint32
	anyEndpoint        bool
	anyCluster, anyAtt bool
}

// path is one attribute.
type path struct {
	endpoint           uint16
	cluster, attribute uint32
}

func (w wanted) covers(p path) bool {
	return (w.anyEndpoint || w.endpoint == p.endpoint) && (w.anyCluster || w.cluster == p.cluster) && (w.anyAtt || w.attribute == p.attribute)
}

func parseWanted(v Value) (w wanted, good bool) {
	part := func(t Tag, limit uint64) (n uint64, any bool) {
		if !v.Get(t).Exists() {
			return 0, true
		}
		n, isNum := v.Get(t).Uint()
		if !isNum || n > limit {
			good = false
		}
		return n, false
	}
	good = v.kind == tlvList || v.kind == tlvStruct
	e, anyE := part(2, 0xFFFF)
	c, anyC := part(3, 0xFFFFFFFF)
	a, anyA := part(4, 0xFFFFFFFF)
	return wanted{uint16(e), uint32(c), uint32(a), anyE, anyC, anyA}, good
}

func imStatusBody(s status) []byte {
	var w Writer
	w.Struct(Anon)
	w.Uint(0, uint64(s))
	w.Uint(imRevision, interactionRevision)
	w.End()
	return w.Bytes()
}

// interact handles the first message of a request.
func (n *Node) interact(x *exchange, m payload) {
	req, err := Decode(m.body)
	if err != nil || m.protocol != protoIM {
		x.last(protoIM, imStatus, imStatusBody(invalidAction))
		return
	}
	switch m.opcode {
	case imRead:
		n.readRequest(x, req)
	case imSubscribe:
		n.subscribeRequest(x, req)
	case imWrite:
		n.writeRequest(x, req, false)
	case imInvoke:
		n.invokeRequest(x, req, false)
	case imTimed:
		ms, _ := req.Get(0).Uint()
		until := n.now().Add(time.Duration(min(ms, 60000)) * time.Millisecond)
		x.handle = func(m payload) {
			req, err := Decode(m.body)
			switch {
			case err != nil || m.protocol != protoIM:
				x.last(protoIM, imStatus, imStatusBody(invalidAction))
			case n.now().After(until):
				x.last(protoIM, imStatus, imStatusBody(timedOut))
			case m.opcode == imWrite:
				n.writeRequest(x, req, true)
			case m.opcode == imInvoke:
				n.invokeRequest(x, req, true)
			default:
				x.last(protoIM, imStatus, imStatusBody(invalidAction))
			}
		}
		x.send(protoIM, imStatus, imStatusBody(ok))
	default:
		x.last(protoIM, imStatus, imStatusBody(invalidAction))
	}
}

// report sends attributes, in as many messages as it takes.
type report struct {
	x        *exchange
	sub      uint32 // of a subscription, or 0
	filtered bool
	paths    []path
	ready    [][]byte // written, not sent yet
	end      func()   // after the last one, if it is acknowledged with a status
}

// collect finds the attributes for the paths of a request. have holds versions of
// clusters that the app knows already.
func (r *report) collect(all []wanted, have map[path]uint32) {
	n, s := r.x.n, r.x.key.s
	seen := map[path]bool{}
	for _, w := range all {
		found := status(unsupportedEndpoint)
		for _, e := range n.model.endpoints {
			if !w.anyEndpoint && w.endpoint != e.id {
				continue
			}
			found = max(found, unsupportedCluster)
			c := &ctx{n: n, e: e, s: s}
			for i, k := range e.clusters {
				if !w.anyCluster && w.cluster != k.id {
					continue
				}
				found = unsupportedAttribute
				if v, known := have[path{e.id, k.id, 0}]; known && v == e.versions[i] {
					found = ok
					continue
				}
				add := func(a *attribute) {
					switch p := (path{e.id, k.id, a.id}); {
					case !w.anyAtt && w.attribute != a.id:
					case !c.may(a.reads, k.id):
						found = unsupportedAccess
					default:
						found = ok
						if !seen[p] {
							seen[p] = true
							r.paths = append(r.paths, p)
						}
					}
				}
				for j := range k.attrs {
					add(&k.attrs[j])
				}
				for j := range everyCluster {
					add(&everyCluster[j])
				}
			}
			if found == unsupportedCluster && w.anyCluster {
				found = ok
			}
		}
		if found != ok && !w.anyEndpoint && !w.anyCluster && !w.anyAtt {
			var o Writer
			o.Struct(Anon)
			o.Struct(0)
			writePath(&o, 0, path{w.endpoint, w.cluster, w.attribute}, false)
			writeStatus(&o, 1, found)
			o.End()
			o.End()
			r.ready = append(r.ready, o.Bytes())
		}
	}
}

func writePath(w *Writer, t Tag, p path, add bool) {
	w.List(t)
	w.Uint(2, uint64(p.endpoint))
	w.Uint(3, uint64(p.cluster))
	w.Uint(4, uint64(p.attribute))
	if add {
		w.Null(5)
	}
	w.End()
}

func writeStatus(w *Writer, t Tag, s status) {
	w.Struct(t)
	w.Uint(0, uint64(s&0xFF))
	if s > 0xFF {
		w.Uint(1, uint64(s>>8))
	}
	w.End()
}

// encode writes one attribute. A list that is too long for a message is sent as an
// empty one and then entry by entry.
func (r *report) encode(p path) [][]byte {
	n := r.x.n
	e := n.endpoint(p.endpoint)
	if e == nil {
		return nil
	}
	k, i := e.cluster(p.cluster)
	if k == nil {
		return nil
	}
	a := k.attribute(p.attribute)
	c := &ctx{n: n, e: e, s: r.x.key.s, filtered: r.filtered, cluster: p.cluster}
	if a == nil || !c.may(a.reads, k.id) {
		return nil
	}
	entry := func(add bool, data func(w *Writer)) []byte {
		var w Writer
		w.Struct(Anon)
		w.Struct(1)
		w.Uint(0, uint64(e.versions[i]))
		writePath(&w, 1, p, add)
		data(&w)
		w.End()
		w.End()
		return w.Bytes()
	}
	whole := entry(false, func(w *Writer) { a.read(c, w, 2) })
	if len(whole) < reportLimit {
		return [][]byte{whole}
	}
	var w Writer
	a.read(c, &w, Anon)
	v, err := Decode(w.Bytes())
	if err != nil || v.kind != tlvArray {
		return nil
	}
	all := [][]byte{entry(false, func(w *Writer) { w.Array(2); w.End() })}
	for _, item := range v.Items() {
		all = append(all, entry(true, func(w *Writer) { w.Value(2, item) }))
	}
	return all
}

// next sends the next message of the report.
func (r *report) next() {
	var w Writer
	w.Struct(Anon)
	if r.sub != 0 {
		w.Uint(0, uint64(r.sub))
	}
	w.Array(1)
	for {
		if len(r.ready) == 0 && len(r.paths) > 0 {
			r.ready = r.encode(r.paths[0])
			r.paths = r.paths[1:]
			continue
		}
		if len(r.ready) == 0 || len(w.b)+len(r.ready[0]) > reportLimit {
			break
		}
		w.b = append(w.b, r.ready[0]...)
		r.ready = r.ready[1:]
	}
	w.End()
	more := len(r.ready)+len(r.paths) > 0
	silent := !more && r.end == nil
	if more {
		w.Bool(3, true)
	}
	if silent {
		w.Bool(4, true)
	}
	w.Uint(imRevision, interactionRevision)
	w.End()
	if silent {
		r.x.last(protoIM, imReport, w.Bytes())
		return
	}
	r.x.handle = func(m payload) {
		v, err := Decode(m.body)
		s, isNum := v.Get(0).Uint()
		if m.protocol != protoIM || m.opcode != imStatus || err != nil || !isNum || s != uint64(ok) {
			failed := r.x.failed
			r.x.done()
			if failed != nil {
				failed()
			}
			return
		}
		if more {
			r.next()
		} else {
			r.end()
		}
	}
	r.x.send(protoIM, imReport, w.Bytes())
}

// paths reads the attributes of a read or subscribe request, and the versions the app
// has already.
func requested(req Value, attrs, versions Tag) (all []wanted, have map[path]uint32, good bool) {
	for _, v := range req.Get(attrs).Items() {
		w, good := parseWanted(v)
		if !good {
			return nil, nil, false
		}
		all = append(all, w)
	}
	have = map[path]uint32{}
	for _, v := range req.Get(versions).Items() {
		e, ok1 := v.Get(0).Get(1).Uint()
		c, ok2 := v.Get(0).Get(2).Uint()
		n, ok3 := v.Get(1).Uint()
		if ok1 && ok2 && ok3 {
			have[path{uint16(e), uint32(c), 0}] = uint32(n)
		}
	}
	return all, have, true
}

func (n *Node) readRequest(x *exchange, req Value) {
	all, have, good := requested(req, 0, 4)
	if !good {
		x.last(protoIM, imStatus, imStatusBody(invalidAction))
		return
	}
	filtered, _ := req.Get(3).Bool()
	r := &report{x: x, filtered: filtered}
	r.collect(all, have)
	r.next()
}

// subscription tells an app about changes.
type subscription struct {
	id       uint32
	s        *session
	wanted   []wanted
	filtered bool
	min, max time.Duration
	changed  map[path]bool
	busy     bool
	sent     time.Time
	timer    *timer
}

func (n *Node) subscribeRequest(x *exchange, req Value) {
	s := x.key.s
	all, have, good := requested(req, 3, 8)
	low, ok1 := req.Get(1).Uint()
	high, ok2 := req.Get(2).Uint()
	if !good || !ok1 || !ok2 || low > high {
		x.last(protoIM, imStatus, imStatusBody(invalidAction))
		return
	}
	if keep, _ := req.Get(0).Bool(); !keep {
		n.dropSubscriptions(func(o *subscription) bool {
			return o.s == s || s.fabric != nil && o.s.fabric == s.fabric && o.s.peerNode == s.peerNode
		})
	}
	if len(n.subs) >= maxSubscriptions {
		x.last(protoIM, imStatus, imStatusBody(resourceExhausted))
		return
	}
	filtered, _ := req.Get(7).Bool()
	sub := &subscription{id: newCounter(), s: s, wanted: all, filtered: filtered, busy: true, changed: map[path]bool{},
		min: time.Duration(low) * time.Second, max: time.Duration(max(low, min(high, reportEvery))) * time.Second}
	sub.max = max(sub.max, 2*time.Second)
	n.subs[sub.id] = sub
	r := &report{x: x, sub: sub.id, filtered: filtered}
	x.failed = func() { n.dropSubscriptions(func(o *subscription) bool { return o == sub }) }
	r.end = func() {
		var w Writer
		w.Struct(Anon)
		w.Uint(0, uint64(sub.id))
		w.Uint(2, uint64(sub.max/time.Second))
		w.Uint(imRevision, interactionRevision)
		w.End()
		x.last(protoIM, imSubscribed, w.Bytes())
		sub.busy, sub.sent = false, n.now()
		sub.plan(n)
	}
	r.collect(all, have)
	r.next()
}

func (n *Node) dropSubscriptions(which func(*subscription) bool) {
	for id, sub := range n.subs {
		if which(sub) {
			sub.timer.stop()
			delete(n.subs, id)
		}
	}
}

// changed says that attributes of a cluster have new values. Without attributes it means
// all of them.
func (n *Node) changed(endpoint uint16, cluster uint32, attrs ...uint32) {
	e := n.endpoint(endpoint)
	if e == nil {
		return
	}
	k, i := e.cluster(cluster)
	if k == nil {
		return
	}
	e.versions[i]++
	if len(attrs) == 0 {
		for _, a := range k.attrs {
			attrs = append(attrs, a.id)
		}
	}
	for _, sub := range n.subs {
		news := false
		for _, a := range attrs {
			p := path{endpoint, cluster, a}
			if slices.ContainsFunc(sub.wanted, func(w wanted) bool { return w.covers(p) }) {
				sub.changed[p], news = true, true
			}
		}
		if news {
			sub.plan(n)
		}
	}
}

// plan sets when the next report goes out: soon after a change, but not more often than
// the app wants, and from time to time without one.
func (sub *subscription) plan(n *Node) {
	if sub.busy {
		return
	}
	wait := sub.sent.Add(sub.max - sub.max/10).Sub(n.now())
	if len(sub.changed) > 0 {
		wait = max(20*time.Millisecond, sub.sent.Add(sub.min).Sub(n.now())) // what changes together goes together
	}
	sub.timer.stop()
	sub.timer = n.after(max(0, wait), func() { sub.report(n) })
}

func (sub *subscription) report(n *Node) {
	sub.busy = true
	x := n.newExchange(sub.s, nil)
	r := &report{x: x, sub: sub.id, filtered: sub.filtered}
	for p := range sub.changed {
		r.paths = append(r.paths, p)
	}
	sub.changed = map[path]bool{}
	x.failed = func() { // it is gone; it will connect again when it is back
		n.dropSubscriptions(func(o *subscription) bool { return o == sub })
	}
	r.end = func() {
		x.done()
		sub.busy, sub.sent = false, n.now()
		sub.plan(n)
	}
	r.next()
}

func (n *Node) writeRequest(x *exchange, req Value, timed bool) {
	if t, _ := req.Get(1).Bool(); t != timed {
		x.last(protoIM, imStatus, imStatusBody(needsTimed))
		return
	}
	var out Writer
	out.Struct(Anon)
	out.Array(0)
	for _, v := range req.Get(2).Items() {
		w, good := parseWanted(v.Get(1))
		if !good || w.anyCluster || w.anyAtt {
			x.last(protoIM, imStatus, imStatusBody(invalidAction))
			return
		}
		index := v.Get(1).Get(5)
		for _, e := range n.model.endpoints {
			if !w.anyEndpoint && w.endpoint != e.id {
				continue
			}
			p := path{e.id, w.cluster, w.attribute}
			s := n.writeOne(x.key.s, e, p, v.Get(2), index.Exists())
			if s != ok && w.anyEndpoint {
				continue
			}
			writeResult(&out, p, s)
		}
		if !w.anyEndpoint && n.endpoint(w.endpoint) == nil {
			writeResult(&out, path{w.endpoint, w.cluster, w.attribute}, unsupportedEndpoint)
		}
	}
	out.End()
	out.Uint(imRevision, interactionRevision)
	out.End()
	quiet, _ := req.Get(0).Bool()
	more, _ := req.Get(3).Bool()
	switch {
	case more:
		x.handle = func(m payload) {
			req, err := Decode(m.body)
			if err != nil || m.protocol != protoIM || m.opcode != imWrite {
				x.last(protoIM, imStatus, imStatusBody(invalidAction))
				return
			}
			n.writeRequest(x, req, timed)
		}
		x.send(protoIM, imWritten, out.Bytes())
	case quiet:
		x.done()
	default:
		x.last(protoIM, imWritten, out.Bytes())
	}
}

func writeResult(w *Writer, p path, s status) {
	w.Struct(Anon)
	writePath(w, 0, p, false)
	writeStatus(w, 1, s)
	w.End()
}

func (n *Node) writeOne(s *session, e *endpoint, p path, v Value, add bool) status {
	c := &ctx{n: n, e: e, s: s, cluster: p.cluster}
	k, _ := e.cluster(p.cluster)
	if k == nil {
		return unsupportedCluster
	}
	a := k.attribute(p.attribute)
	switch {
	case a == nil:
		return unsupportedAttribute
	case a.write == nil:
		return unsupportedWrite
	case !c.may(max(a.writes, operate), k.id):
		return unsupportedAccess
	}
	r := a.write(c, v, add)
	if r == ok {
		n.changed(e.id, k.id, a.id)
	}
	return r
}

func (n *Node) invokeRequest(x *exchange, req Value, timed bool) {
	if t, _ := req.Get(1).Bool(); t != timed {
		x.last(protoIM, imStatus, imStatusBody(needsTimed))
		return
	}
	items := req.Get(2).Items()
	if len(items) != 1 { // we say that we take one command at a time
		x.last(protoIM, imStatus, imStatusBody(invalidAction))
		return
	}
	v := items[0]
	where := v.Get(0)
	c, ok1 := where.Get(1).Uint()
	id, ok2 := where.Get(2).Uint()
	e, one := where.Get(0).Uint()
	if !ok1 || !ok2 || c > 0xFFFFFFFF || id > 0xFFFFFFFF || e > 0xFFFF {
		x.last(protoIM, imStatus, imStatusBody(invalidAction))
		return
	}
	x.ackNow()
	var out Writer
	out.Struct(Anon)
	out.Bool(0, false)
	out.Array(1)
	for _, ep := range n.model.endpoints {
		if one && ep.id != uint16(e) {
			continue
		}
		var fields Writer
		s, answer := n.invokeOne(x.key.s, ep, uint32(c), uint32(id), v.Get(1), timed, &fields)
		if !one && s != ok && s != noStatus {
			continue
		}
		writeAnswer(&out, ep.id, uint32(c), uint32(id), v.Get(2), s, answer, fields.Bytes())
	}
	if one && n.endpoint(uint16(e)) == nil {
		writeAnswer(&out, uint16(e), uint32(c), uint32(id), v.Get(2), unsupportedEndpoint, 0, nil)
	}
	out.End()
	out.Uint(imRevision, interactionRevision)
	out.End()
	if quiet, _ := req.Get(0).Bool(); quiet {
		x.done()
		return
	}
	x.last(protoIM, imInvoked, out.Bytes())
}

func writeAnswer(w *Writer, endpoint uint16, cluster, id uint32, ref Value, s status, answer uint32, fields []byte) {
	where := func(id uint32) {
		w.List(0)
		w.Uint(0, uint64(endpoint))
		w.Uint(1, uint64(cluster))
		w.Uint(2, uint64(id))
		w.End()
	}
	w.Struct(Anon)
	if s == noStatus {
		w.Struct(0)
		where(answer)
		w.Struct(1)
		w.b = append(w.b, fields...)
		w.End()
	} else {
		w.Struct(1)
		where(id)
		writeStatus(w, 1, s)
	}
	if r, given := ref.Uint(); given {
		w.Uint(2, r)
	}
	w.End()
	w.End()
}

func (n *Node) invokeOne(s *session, e *endpoint, cluster, id uint32, v Value, timed bool, w *Writer) (status, uint32) {
	c := &ctx{n: n, e: e, s: s, cluster: cluster}
	k, _ := e.cluster(cluster)
	if k == nil {
		return unsupportedCluster, 0
	}
	m := k.command(id)
	switch {
	case m == nil:
		return unsupportedCommand, 0
	case !c.may(max(m.needs, operate), k.id):
		return unsupportedAccess, 0
	case m.timed && !timed:
		return needsTimed, 0
	}
	r := m.run(c, v, w)
	if r == ok && m.answer != none {
		return noStatus, uint32(m.answer)
	}
	return r, 0
}

// Value writes a decoded value again.
func (w *Writer) Value(t Tag, v Value) {
	switch v.kind {
	case tlvInt:
		w.Int(t, int64(v.num))
	case tlvUint:
		w.Uint(t, v.num)
	case tlvFalse:
		w.Bool(t, v.num == 1)
	case tlvText:
		w.Text(t, string(v.data))
	case tlvBytes:
		w.Data(t, v.data)
	case tlvStruct, tlvArray, tlvList:
		w.head(t, v.kind)
		for _, k := range v.kids {
			w.Value(k.Tag, k)
		}
		w.End()
	default:
		w.Null(t)
	}
}
