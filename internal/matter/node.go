// Package matter makes the house known to Apple Home, Google Home, Alexa and Home
// Assistant over Matter, as a bridge with a device for every lamp, outlet, contact and
// sensor. See docs/matter.md.
//
// Everything runs in one goroutine (Node.run): packets, timers and changes in the house
// are handed to it, so nothing here needs a lock.
package matter

import (
	"log"
	"net"
	"net/netip"
	"sync"
	"time"
)

// Port is the usual one for Matter.
const Port = 5540

const (
	dataModelRevision   = 18
	interactionRevision = 12
	specVersion         = 0x01040000
)

// Node is the controller in the world of Matter.
type Node struct {
	cfg   Config
	conn  *net.UDPConn
	jobs  chan func()
	wake  chan struct{} // there is something in fresh
	quit  chan struct{}
	ended chan struct{}
	once  sync.Once
	now   func() time.Time
	write func(p []byte, to netip.AddrPort)

	mu    sync.Mutex
	fresh map[int]int64 // values that the goroutine has not taken yet

	counter    uint32
	exchangeID uint16
	sessions   map[uint16]*session
	plain      map[uint64]*session // without keys yet, by what they call themselves
	reserved   map[uint16]bool     // session numbers of connections being made
	exchanges  map[exchangeKey]*exchange
	timers     map[*timer]bool
	subs       map[uint32]*subscription

	st     state // what is stored
	proof  *attestation
	setup  pairing
	safe   failSafe
	model  model
	news   *mdns
	booted time.Time
}

// Config is what the rest of the program tells about the controller.
type Config struct {
	Name     string // shown in the apps
	Serial   string
	Version  string
	Vendor   uint16
	Product  uint16
	Port     int
	Load     func() ([]byte, error) // what Save stored; an error = nothing yet
	Save     func([]byte) error
	Changed  func() // the list of apps or the pairing window changed
	NoNotice bool   // do not announce anything on the network (tests)
}

// Start opens the controller for Matter.
func Start(cfg Config, devices []Device) (*Node, error) {
	n, err := newNode(cfg, devices)
	if err != nil {
		return nil, err
	}
	switch cfg.Port {
	case 0:
		cfg.Port = Port
	case -1: // any, for tests
		cfg.Port = 0
	}
	n.conn, err = listenBoth(cfg.Port)
	if err != nil {
		return nil, err
	}
	n.write = func(p []byte, to netip.AddrPort) { n.conn.WriteToUDPAddrPort(p, to) }
	if !cfg.NoNotice {
		n.news, err = startMDNS(n.conn.LocalAddr().(*net.UDPAddr).Port)
		if err != nil { // the apps cannot find it, but those that know it stay connected
			log.Printf("matter: not announced on the network: %v", err)
		}
	}
	n.announce()
	go n.read()
	go n.run()
	return n, nil
}

func newNode(cfg Config, devices []Device) (*Node, error) {
	n := &Node{cfg: cfg, jobs: make(chan func(), 64), wake: make(chan struct{}, 1), fresh: map[int]int64{}, quit: make(chan struct{}), ended: make(chan struct{}), now: time.Now,
		counter: newCounter(), exchangeID: uint16(newCounter()), sessions: map[uint16]*session{}, plain: map[uint64]*session{},
		reserved: map[uint16]bool{}, exchanges: map[exchangeKey]*exchange{}, timers: map[*timer]bool{}, subs: map[uint32]*subscription{},
		write: func([]byte, netip.AddrPort) {}, booted: time.Now()}
	if err := n.load(); err != nil {
		return nil, err
	}
	n.build(devices)
	return n, nil
}

// Close says goodbye and stops. Nothing of the node runs afterwards.
func (n *Node) Close() {
	n.once.Do(func() { close(n.quit) })
	<-n.ended
}

func (n *Node) run() {
	defer close(n.ended)
	for {
		select {
		case f := <-n.jobs:
			n.take()
			f()
		case <-n.wake:
			n.take()
		case <-n.quit:
			for _, s := range n.sessions {
				n.closeSession(s, true)
			}
			if n.news != nil {
				n.news.close()
			}
			n.conn.Close()
			for t := range n.timers {
				t.stop()
			}
			return
		}
	}
}

func (n *Node) read() {
	buf := make([]byte, 2048)
	for {
		c, from, err := n.conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			select {
			case <-n.quit:
				return
			case <-time.After(100 * time.Millisecond): // an interface went away
				continue
			}
		}
		p := append([]byte(nil), buf[:c]...)
		n.post(func() { n.packet(p, from) })
	}
}

// post hands f to the goroutine of the node.
func (n *Node) post(f func()) {
	select {
	case n.jobs <- f:
	case <-n.quit:
	}
}

// take applies the new values.
func (n *Node) take() {
	n.mu.Lock()
	fresh := n.fresh
	if len(fresh) == 0 {
		n.mu.Unlock()
		return
	}
	n.fresh = map[int]int64{}
	n.mu.Unlock()
	for id, v := range fresh {
		n.update(id, v)
	}
}

// call runs f in the goroutine of the node and waits. It returns false when the node is
// closed.
func (n *Node) call(f func()) bool {
	done := make(chan struct{})
	n.post(func() { f(); close(done) })
	select {
	case <-done:
		return true
	case <-n.ended:
		return false
	}
}

type timer struct {
	n    *Node
	t    *time.Timer
	dead bool
}

// after runs f later, in the goroutine of the node.
func (n *Node) after(d time.Duration, f func()) *timer {
	t := &timer{n: n}
	n.timers[t] = true // so that a closed node does not stay in the memory until they ring
	t.t = time.AfterFunc(d, func() {
		n.post(func() {
			if !t.dead {
				t.stop()
				f()
			}
		})
	})
	return t
}

func (t *timer) stop() {
	if t != nil {
		t.dead = true
		t.t.Stop()
		delete(t.n.timers, t)
	}
}
