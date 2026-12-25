package spi

import (
	"bytes"
	"encoding/hex"
	"errors"
	"reflect"
	"strings"
	"testing"

	"ihc-fw/internal/driver"
)

// fakeBoard behaves like the coprocessor: SetOutputs replaces the whole picture.
type fakeBoard struct {
	in, out [16]byte
	silent  bool
	refuse  int // SetOutputs calls to fail
	writes  int
	singles int
	resets  int

	sensors [16]byte
	data    map[int][]byte // what a sensor sends
}

func (f *fakeBoard) SetSensors(p [16]byte) error { f.sensors = p; return f.err() }
func (f *fakeBoard) ReadSensor(p int) ([]byte, error) {
	if d := f.data[p]; d != nil && BitSet(f.sensors, p) {
		return d, f.err()
	}
	return nil, errSilent
}

func (f *fakeBoard) err() error {
	if f.silent {
		return errSilent
	}
	return nil
}
func (f *fakeBoard) Version() (string, error)      { return "IOB.T", f.err() }
func (f *fakeBoard) GetInputs() ([16]byte, error)  { return f.in, f.err() }
func (f *fakeBoard) GetOutputs() ([16]byte, error) { return f.out, f.err() }
func (f *fakeBoard) Reset() error                  { f.resets++; return nil }
func (f *fakeBoard) SetOutputs(p [16]byte) error {
	if f.refuse > 0 {
		f.refuse--
		return errors.New("refused")
	}
	if f.silent {
		return errSilent
	}
	f.writes++
	f.out = p
	return nil
}

func (f *fakeBoard) SetOutput(p int, on bool) error {
	if f.refuse > 0 {
		f.refuse--
		return errors.New("refused")
	}
	if f.silent {
		return errSilent
	}
	f.singles++
	SetBit(&f.out, p, on)
	return nil
}

func points(ps ...int) (b [16]byte) {
	for _, p := range ps {
		SetBit(&b, p, true)
	}
	return b
}

func wired(n int) driver.Point { return driver.Point{Bus: driver.Wired, Num: n, Output: true} }

func newTest(f *fakeBoard) *Adapter {
	a := NewAdapter(f, 0)
	a.ch = make(chan driver.InputEvent, 1024)
	return a
}

func drain(a *Adapter) (evs []driver.InputEvent) {
	for {
		select {
		case ev := <-a.ch:
			evs = append(evs, ev)
		default:
			return evs
		}
	}
}

func TestFirstContactOnlyReports(t *testing.T) {
	f := &fakeBoard{in: points(2, 19), out: points(6, 85)}
	a := newTest(f)
	a.step()
	evs := drain(a)
	if len(evs) != 257 || !evs[256].Ready || f.writes != 0 || f.resets != 0 {
		t.Fatalf("%d events, %d writes, %d resets", len(evs), f.writes, f.resets)
	}
	var in, out []int
	for _, ev := range evs {
		if !ev.Init {
			t.Fatalf("not marked as Init: %+v", ev)
		}
		if ev.On && ev.Point.Output {
			out = append(out, ev.Point.Num)
		} else if ev.On {
			in = append(in, ev.Point.Num)
		}
	}
	if !reflect.DeepEqual(in, []int{2, 19}) || !reflect.DeepEqual(out, []int{6, 85}) {
		t.Fatalf("in %v out %v", in, out)
	}
	// a real change afterwards is an ordinary event
	f.in = points(2)
	a.step()
	if evs = drain(a); len(evs) != 1 || evs[0].Init || evs[0].On || evs[0].Point.Num != 19 {
		t.Fatalf("change: %+v", evs)
	}
}

func TestOutputKeepsTheOthers(t *testing.T) {
	f := &fakeBoard{out: points(6, 85)}
	a := newTest(f)
	a.step()
	a.SetOutput(wired(29), true)
	a.SetOutput(wired(30), true)
	a.step()
	if f.out != points(6, 29, 30, 85) || f.writes != 1 {
		t.Fatalf("on: %v in %d writes", BitmapPoints(f.out), f.writes)
	}
	a.SetOutput(wired(29), false)
	a.step()
	if f.out != points(6, 30, 85) {
		t.Fatalf("off: %v", BitmapPoints(f.out))
	}
	a.SetOutput(wired(30), true) // already on: nothing to send
	a.step()
	if f.writes != 2 || len(a.chg) != 0 {
		t.Fatalf("%d writes, waiting %v", f.writes, a.chg)
	}
}

func TestSingleOutputs(t *testing.T) {
	f := &fakeBoard{out: points(6, 85)}
	a := newTest(f)
	a.SetSingle(true)
	a.step()
	a.SetOutput(wired(29), true)
	a.SetOutput(wired(6), true) // already on
	f.refuse = 1
	a.step()
	a.step()
	if f.out != points(6, 29, 85) || f.singles != 1 || f.writes != 0 {
		t.Fatalf("%v in %d+%d writes", BitmapPoints(f.out), f.singles, f.writes)
	}
	for _, p := range []int{6, 29, 85} { // many at once: one picture
		a.SetOutput(wired(p), false)
	}
	a.step()
	if f.out != points() || f.singles != 1 || f.writes != 1 {
		t.Fatalf("%v in %d+%d writes", BitmapPoints(f.out), f.singles, f.writes)
	}
	if got := SetOutputFrame(29, true); !bytes.Equal(got, []byte{2, 0x34, 0xff, 3, 2, 28, 1, 0x17, 0x6e}) {
		t.Fatalf("frame % x", got)
	}
}

func TestOutputIsRepeatedUntilAccepted(t *testing.T) {
	f := &fakeBoard{out: points(6), refuse: 3}
	a := newTest(f)
	a.step()
	a.SetOutput(wired(29), true)
	for i := 0; i < 3; i++ {
		if a.step(); BitSet(f.out, 29) {
			t.Fatal("accepted too early")
		}
	}
	if a.step(); f.out != points(6, 29) {
		t.Fatalf("not repeated: %v", BitmapPoints(f.out))
	}
}

func TestSilentBoard(t *testing.T) {
	f := &fakeBoard{silent: true, in: points(3), out: points(6)}
	a := newTest(f)
	a.SetOutput(wired(29), true)
	for i := 0; i < 100; i++ {
		a.step()
	}
	if f.resets != 1 || len(drain(a)) != 0 {
		t.Fatalf("%d resets", f.resets) // the next only after resetGapMin
	}
	f.silent = false
	a.step()
	if f.out != points(6, 29) {
		t.Fatalf("request lost: %v", BitmapPoints(f.out))
	}
	for _, ev := range drain(a) {
		if ev.Point.Output && ev.Point.Num == 29 {
			t.Fatal("the old state of an output with a waiting request was reported")
		}
	}
}

// Replies recorded on the production controller, 2026-12-22.
func TestRealReplies(t *testing.T) {
	rx := func(s string) []byte {
		b, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
		if err != nil {
			t.Fatal(err)
		}
		return append(append(make([]byte, 11), b...), make([]byte, 20)...)
	}
	d, ok := ExtractGatewayReply(rx("02 43 ff 12 44 01 60 04 00 4c 48 00 00 00 00 08 10 00 00 00 00 00 17 c2"))
	out, ok2 := StatusBitmap(d, subOutputStatus)
	if !ok || !ok2 || !reflect.DeepEqual(BitmapPoints(out), []int{6, 7, 11, 27, 28, 31, 36, 39, 76, 85}) {
		t.Fatalf("outputs %v", BitmapPoints(out))
	}
	d, ok = ExtractGatewayReply(rx("02 43 ff 12 45 00 22 00 4c 00 25 00 00 00 20 00 00 00 03 08 00 78 17 e8"))
	if _, ok2 = StatusBitmap(d, subInputStatus); !ok || !ok2 {
		t.Fatal("inputs")
	}
	if !acked([]byte{0x43}) || !acked([]byte{0xc3}) || acked([]byte{0x44}) || acked(nil) {
		t.Fatal("ack numbers")
	}
}
