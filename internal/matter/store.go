package matter

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"
)

// state is what must survive a restart. It holds secret keys.
type state struct {
	Passcode      uint32
	Discriminator uint16
	Salt          []byte
	Verifier      []byte // w0 and L, so that they need not be worked out at every start
	Unique        string // of the controller, random
	Proof         *attestation
	Fabrics       []*fabric
	LastFabric    byte
	Label         string // name an app gave the controller
	Boots         uint32

	// Endpoints keeps the number of each device, by its id in the project. A number is
	// never used again for another one, or apps would mix them up.
	Endpoints    map[int]uint16
	NextEndpoint uint16
}

func hexID(b []byte) string { return strings.ToUpper(hex.EncodeToString(b)) }

func (n *Node) load() error {
	if b, err := n.cfg.Load(); err == nil {
		if err := json.Unmarshal(b, &n.st); err != nil {
			return fmt.Errorf("matter: what was stored cannot be read: %v", err)
		}
	}
	s := &n.st
	if !ValidPasscode(s.Passcode) {
		for !ValidPasscode(s.Passcode) {
			b := random(4)
			s.Passcode = (uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24) & (1<<27 - 1)
		}
		b := random(2)
		s.Discriminator = (uint16(b[0]) | uint16(b[1])<<8) & 0xFFF
		s.Salt, s.Unique, s.Verifier = random(32), hexID(random(16)), nil
	}
	if s.Proof == nil {
		p, err := newAttestation(n.cfg.Vendor, n.cfg.Product)
		if err != nil {
			return err
		}
		s.Proof = p
	}
	s.Proof.key = keyFrom(s.Proof.Secret)
	n.proof = s.Proof
	good := s.Fabrics[:0]
	for _, f := range s.Fabrics {
		if err := f.ready(); err != nil {
			log.Printf("matter: an app is left out: %v", err)
			continue
		}
		good = append(good, f)
	}
	s.Fabrics = good
	if s.Endpoints == nil {
		s.Endpoints = map[int]uint16{}
	}
	s.NextEndpoint = max(s.NextEndpoint, firstDevice)
	s.Boots++
	return nil
}

func (n *Node) save() {
	b, err := json.Marshal(&n.st)
	if err == nil {
		err = n.cfg.Save(b)
	}
	if err != nil {
		log.Printf("matter: not stored: %v", err)
	}
}

// fabrics returns the apps, also one that is being added.
func (n *Node) fabrics() []*fabric {
	if n.safe.fabric != nil {
		return append(n.st.Fabrics[:len(n.st.Fabrics):len(n.st.Fabrics)], n.safe.fabric)
	}
	return n.st.Fabrics
}

// Code is what the user gives to an app.
func (n *Node) Code() SetupCode {
	return SetupCode{Vendor: n.cfg.Vendor, Product: n.cfg.Product, Discriminator: n.st.Discriminator, Passcode: n.st.Passcode}
}

// OpenWindow lets a new app in with the code, for the time of Window.
func (n *Node) OpenWindow() error {
	var err error
	n.call(func() {
		if n.st.Verifier == nil {
			var v pakeVerifier
			if v, err = newVerifier(n.st.Passcode, n.st.Salt, pakeRounds); err != nil {
				return
			}
			n.st.Verifier = append(append([]byte(nil), v.w0...), v.l.bytes()...)
			n.save()
		}
		v, ok := parseVerifier(n.st.Verifier)
		if !ok {
			err = errPake
			return
		}
		n.openWindow(pairing{own: true, verifier: v, salt: n.st.Salt, rounds: pakeRounds, discr: n.st.Discriminator}, Window)
	})
	return err
}

// CloseWindow lets no new app in any more.
func (n *Node) CloseWindow() { n.call(n.closeWindow) }

func parseVerifier(b []byte) (v pakeVerifier, ok bool) {
	if len(b) != 32+65 {
		return v, false
	}
	v.w0 = append([]byte(nil), b[:32]...)
	v.l, ok = parsePoint(b[32:])
	return v, ok
}

// App is one that the controller was added to.
type App struct {
	Index  byte   `json:"index"`
	Name   string `json:"name"` // "" if the app did not give one
	Vendor uint16 `json:"vendor"`
	Active bool   `json:"active"` // it is there right now
}

// Status is for the web page.
type Status struct {
	Open    bool      `json:"open"`
	Until   time.Time `json:"until,omitzero"`
	Apps    []App     `json:"apps"`
	Devices int       `json:"devices"`
}

func (n *Node) Status() (st Status) {
	n.call(func() {
		st = Status{Open: n.setup.open && n.setup.own, Until: n.setup.until, Apps: []App{}, Devices: len(n.model.devices)}
		for _, f := range n.st.Fabrics {
			a := App{Index: f.Index, Name: f.Label, Vendor: f.Vendor}
			for _, sub := range n.subs { // an app that is there wants to hear the news
				a.Active = a.Active || sub.s.fabric == f
			}
			st.Apps = append(st.Apps, a)
		}
	})
	return st
}

// Remove takes the controller out of an app.
func (n *Node) Remove(index byte) bool {
	ok := false
	n.call(func() { ok = n.removeFabric(index, nil) })
	return ok
}
