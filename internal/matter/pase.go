package matter

import (
	"crypto/hmac"
	"crypto/sha256"
	"log"
	"time"
)

// Pairing with the setup code. It makes a connection with which an app may set up the
// controller, as long as the user has opened it for that.

const (
	pakeRounds  = 2000
	maxAttempts = 20 // wrong codes until the controller closes itself again

	// Window is how long the controller stays open for a new app.
	Window = 15 * time.Minute
)

// pairing is the state of being open for a new app.
type pairing struct {
	open     bool
	own      bool // with our own code; otherwise an app that is connected gave one
	verifier pakeVerifier
	salt     []byte
	rounds   int
	discr    uint16
	attempts int
	busy     *exchange
	closes   *timer
	until    time.Time
	byFabric byte // which app opened it
	byVendor uint16
	id       string // random name on the network
}

func (n *Node) openWindow(p pairing, d time.Duration) {
	n.setup.closes.stop()
	p.open, p.until = true, n.now().Add(d)
	p.id = hexID(random(8))
	p.closes = n.after(d, n.closeWindow)
	n.setup = p
	n.changed(0, clAdmin)
	n.announce()
	n.tell()
}

func (n *Node) closeWindow() {
	n.setup.closes.stop()
	n.setup = pairing{}
	n.changed(0, clAdmin)
	n.announce()
	n.tell()
}

func (n *Node) tell() {
	if n.cfg.Changed != nil {
		n.cfg.Changed()
	}
}

// pair answers the first message of an app that knows the setup code.
func (n *Node) pair(x *exchange, m payload) {
	refuse := func(why string) {
		log.Printf("matter: pairing: %s", why)
		if n.setup.busy == x {
			n.setup.busy = nil
		}
		x.last(protoSecure, opStatus, statusReport(statusFailure, secureInvalid))
	}
	req, err := Decode(m.body)
	theirs, ok1 := req.Get(1).Data()
	peerID, ok2 := req.Get(2).Uint()
	if err != nil || !ok1 || len(theirs) != 32 || !ok2 || peerID > 0xFFFF {
		refuse("damaged request")
		return
	}
	switch {
	case !n.setup.open:
		refuse("the controller is not open for a new app")
		return
	case n.setup.busy != nil && !n.setup.busy.finished || n.safe.armed():
		x.last(protoSecure, opStatus, statusReport(statusBusy, secureBusy))
		return
	}
	n.setup.busy = x
	id := n.freeSessionID()
	n.reserved[id] = true
	n.after(time.Minute, func() { delete(n.reserved, id) })
	x.failed = func() { n.setup.busy = nil }

	var w Writer
	w.Struct(Anon)
	w.Data(1, theirs)
	w.Data(2, random(32))
	w.Uint(3, uint64(id))
	if known, _ := req.Get(4).Bool(); !known {
		w.Struct(4)
		w.Uint(1, uint64(n.setup.rounds))
		w.Data(2, n.setup.salt)
		w.End()
	}
	ownTiming(&w, 5)
	w.End()
	h := sha256.New()
	h.Write([]byte("CHIP PAKE V1 Commissioning"))
	h.Write(m.body)
	h.Write(w.Bytes())
	context := h.Sum(nil)
	x.send(protoSecure, opPbkdfResponse, w.Bytes())

	x.handle = func(m payload) {
		v, err := Decode(m.body)
		point, ok := v.Get(1).Data()
		if m.opcode != opPake1 || err != nil || !ok || !n.setup.open {
			refuse("unexpected answer")
			return
		}
		x.ackNow()
		y, keys, err := n.setup.verifier.answer(context, point)
		if err != nil {
			refuse(err.Error())
			return
		}
		var w Writer
		w.Struct(Anon)
		w.Data(1, y)
		w.Data(2, keys.toProver)
		w.End()
		x.send(protoSecure, opPake2, w.Bytes())
		x.handle = func(m payload) {
			v, err := Decode(m.body)
			proof, _ := v.Get(1).Data()
			if m.opcode != opPake3 || err != nil || !hmac.Equal(proof, keys.toDevice) {
				n.setup.attempts++
				refuse("wrong setup code")
				if n.setup.attempts >= maxAttempts {
					log.Printf("matter: too many wrong codes, closed for new apps")
					n.closeWindow()
				}
				return
			}
			n.setup.busy = nil
			n.newSession(id, uint16(peerID), keys.session, nil, x.key.s, req.Get(5))
			x.last(protoSecure, opStatus, statusReport(statusOK, secureDone))
			// An app that does not go on must not block the next one.
			n.safe.arm(n, n.sessions[id], time.Minute)
			log.Printf("matter: an app is pairing")
		}
	}
}
