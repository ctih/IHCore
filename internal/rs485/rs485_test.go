package rs485

import (
	"bytes"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"ihc-fw/internal/driver"
)

// fakeDimmer answers like the real one (frames checked against hardware).
type fakeDimmer struct {
	mu       sync.Mutex
	dead     bool
	level    map[byte]byte
	flags    map[byte]byte
	settings map[byte][]byte
	scenes   map[byte]map[byte][]byte
	log      []string // everything but questions
	out      []byte
}

func newFake() *fakeDimmer {
	return &fakeDimmer{level: map[byte]byte{}, flags: map[byte]byte{}, settings: map[byte][]byte{},
		scenes: map[byte]map[byte][]byte{0x80: {}, 0x81: {}}}
}

func (f *fakeDimmer) Send(b []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.out = nil
	m, err := decode(b)
	if m == nil || err != nil {
		return fmt.Errorf("bad frame % x: %v", b, err)
	}
	note := func() { f.log = append(f.log, fmt.Sprintf("%02x/%d % x", m.id, m.typ, m.data)) }
	if f.dead {
		return nil
	}
	answer := func(d ...byte) { f.out = message{m.id, m.typ, d}.encode() }
	switch m.typ {
	case typeInfo:
		answer(append([]byte("PL0000000001HW08"), m.id-0x80)...)
	case typeVersion:
		answer(append([]byte("PL0000000001"), 'T', 1, 1, 12, 'T', 1, 1, 37, 2)...)
	case typeLevel:
		answer(f.level[m.id], f.flags[m.id])
	case typeSettings:
		answer(f.settings[m.id]...)
	case typeScene:
		if s := f.scenes[m.id][m.data[0]]; s != nil {
			answer(s...)
		}
	case typeSync:
		answer(m.data...)
	case typeSetSettings:
		note()
		f.settings[m.id] = bytes.Clone(m.data)
		answer(m.data...)
	case typeDeleteScenes:
		note()
		clear(f.scenes[m.id])
		answer()
	case typeAssignScene:
		note()
		f.scenes[m.id][m.data[0]] = bytes.Clone(m.data)
		answer(m.data...)
	case typeSetLevel:
		note()
		f.level[m.id] = m.data[0]
	case typeRecallScene:
		note()
		for id, s := range f.scenes {
			if v := s[m.data[0]]; v != nil {
				f.level[id] = v[1]
			}
		}
	default:
		note()
	}
	return nil
}

func (f *fakeDimmer) Read(b []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := copy(b[:min(len(b), 5)], f.out) // in pieces
	f.out = f.out[n:]
	return n, nil
}

func (f *fakeDimmer) Close() error { return nil }

func (f *fakeDimmer) taken() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := f.log
	f.log = nil
	return l
}

func testChannels() []Channel {
	s := Settings{Min: 75, Max: 100, FadeUp: 200, FadeDown: 400, Rate: 2000, LoadMode: 1}
	return []Channel{
		{ID: 0x80, Name: "one", Settings: s, Scenes: []Scene{{Num: 0, Level: 100, Ramp: 1000}, {Num: 1, Level: 60, Ramp: 10000}}},
		{ID: 0x81, Name: "two", Settings: s, Scenes: []Scene{{Num: 1, Level: 40, Ramp: 1000}}},
	}
}

func point(id int) driver.Point {
	return driver.Point{Bus: driver.Rs485, Channel: id, Output: true, Dimming: true}
}

func next(t *testing.T, a *Adapter) driver.InputEvent {
	t.Helper()
	select {
	case ev := <-a.Inputs():
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
		panic("")
	}
}

func TestFrames(t *testing.T) {
	// recorded on the controller
	if got, want := (message{id: 0x80, typ: typeLevel}).encode(), []byte{2, 0x80, 0x25, 0, 0x17, 0xbe}; !bytes.Equal(got, want) {
		t.Errorf("question % x, want % x", got, want)
	}
	answer := []byte{2, 0x81, 0x2c, 9, 0, 0xc8, 1, 0x90, 0, 2, 1, 0x64, 0x16, 0x17, 0xa5}
	m, err := decode(answer)
	if err != nil || m == nil {
		t.Fatal(m, err)
	}
	if s := (Settings{Min: 22, Max: 100, FadeUp: 200, FadeDown: 400, Rate: 2000, LoadMode: 1}); !bytes.Equal(m.data, s.encode()) {
		t.Errorf("settings % x, want % x", s.encode(), m.data)
	}
	if s := (Scene{Num: 3, Level: 100, Ramp: 10000}); !bytes.Equal(s.encode(), []byte{3, 0x64, 0, 0x0a, 0, 0}) {
		t.Errorf("scene % x", s.encode())
	}
	if m, err := decode(answer[:9]); m != nil || err != nil {
		t.Error("half a frame:", m, err)
	}
	answer[5]++
	if _, err := decode(answer); err == nil {
		t.Error("damage not seen")
	}
}

func TestSetUpWritesOnlyWhatDiffers(t *testing.T) {
	t.Parallel()
	f := newFake()
	for i, want := range []int{2 + 2 + 3, 0} { // settings, delete, scenes; then nothing
		a := NewAdapter(f)
		a.Start(testChannels())
		next(t, a)
		next(t, a)
		a.Close()
		if l := f.taken(); len(l) != want {
			t.Errorf("round %d wrote %q", i, l)
		}
	}
	// a scene that the project no longer has
	f.scenes[0x81][0] = []byte{0, 100, 0, 0, 0, 0}
	a := NewAdapter(f)
	a.Start(testChannels())
	next(t, a)
	next(t, a)
	a.Close()
	if want := []string{"81/41 ", "81/35 01 28 00 01 00 00"}; !slices.Equal(f.taken(), want) {
		t.Error("the old scene stayed")
	}
}

func TestLevelsAndFaults(t *testing.T) {
	t.Parallel()
	f := newFake()
	f.level[0x80] = 30
	a := NewAdapter(f)
	defer a.Close()
	a.Start(testChannels())
	if ev := next(t, a); ev.Point != point(0x80) || ev.Level != 30 || !ev.On {
		t.Error(ev)
	}
	next(t, a)
	f.taken()

	a.SetLevel(point(0x81), 10)
	a.SetLevel(point(0x81), 20)
	if ev := next(t, a); ev.Point != point(0x81) || ev.Level != 20 {
		t.Error(ev)
	}
	l := f.taken()
	if l[len(l)-1] != "81/38 14" {
		t.Errorf("%q", l)
	}
	f.mu.Lock()
	f.flags[0x80] = 0x20
	f.mu.Unlock()
	if ev := next(t, a); ev.Point.Num != PointFault+2 || ev.Point.Output || !ev.On {
		t.Error(ev)
	}
	if s := a.Fault(0x80); s != "overheating" {
		t.Error(s)
	}
	if n, ok := FaultPoint("loadfailure"); !ok || n != PointFault+3 {
		t.Error(n, ok)
	}
}

func TestSceneRecall(t *testing.T) {
	t.Parallel()
	f := newFake()
	a := NewAdapter(f)
	defer a.Close()
	a.Start(testChannels())
	next(t, a)
	next(t, a)
	f.taken()
	a.RecallScene(1)
	got := map[int]int{}
	for range 2 {
		ev := next(t, a)
		got[ev.Point.Channel] = ev.Level
	}
	if got[0x80] != 60 || got[0x81] != 40 {
		t.Error(got)
	}
	if l := f.taken(); !slices.Equal(l, []string{"ff/36 01"}) {
		t.Errorf("%q", l)
	}
}

func TestShortAndLongPress(t *testing.T) {
	t.Parallel()
	f := newFake()
	a := NewAdapter(f)
	defer a.Close()
	a.Start(testChannels())
	next(t, a)
	next(t, a)
	f.taken()
	up := driver.Point{Bus: driver.Rs485, Channel: 0x80, Num: PointUp, Output: true}
	down := up
	down.Num = PointDown
	a.SetOutput(up, true)
	a.SetOutput(up, false)
	a.SetOutput(down, false) // never pressed
	a.SetOutput(down, true)
	time.Sleep(shortPress + 100*time.Millisecond)
	a.SetOutput(down, false)
	a.DimScene(1, true)
	time.Sleep(shortPress + 100*time.Millisecond)
	a.StopScene(1)
	time.Sleep(100 * time.Millisecond)
	want := []string{"80/50 01", "80/42 01", "80/42 00", "80/42 09", "81/42 09", "80/42 08", "81/42 08"}
	got := f.taken()
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%q\nwant %q", got, want)
	}
}

func TestOfflineAndBack(t *testing.T) {
	t.Parallel()
	f := newFake()
	a := NewAdapter(f)
	defer a.Close()
	c := &channel{Channel: testChannels()[0], online: true, level: unknown}
	a.chans = []*channel{c}
	a.poll(c)
	f.dead = true
	for range offlineTry {
		if a.Fault(0x80) != "" {
			t.Error("offline too early")
		}
		a.poll(c)
	}
	if a.Fault(0x80) != "offline" {
		t.Error("still online")
	}
	f.dead = false
	f.settings = map[byte][]byte{} // a new dimmer was put in
	a.poll(c)
	if a.Fault(0x80) != "" || f.settings[0x80] == nil {
		t.Error("not set up again")
	}
}
