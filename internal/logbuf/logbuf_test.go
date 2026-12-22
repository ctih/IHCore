package logbuf

import (
	"sync"
	"testing"
)

func TestRingWrapsAndOrders(t *testing.T) {
	r := NewRing(3)
	for _, s := range []string{"a", "b", "c", "d"} { // d evicts a
		r.Add(s)
	}
	got := r.Lines(0)
	if len(got) != 3 || got[0].Text != "b" || got[2].Text != "d" {
		t.Fatalf("lines = %+v", got)
	}
	if n := r.Lines(2); len(n) != 2 || n[0].Text != "c" || n[1].Text != "d" {
		t.Fatalf("newest-2 = %+v", n)
	}
}

func TestRingLevelInference(t *testing.T) {
	r := NewRing(4)
	r.Add("ntp: sync failed")
	r.Add("something warn here")
	r.Add("plain info")
	got := r.Lines(0)
	if got[0].Level != "error" || got[1].Level != "warn" || got[2].Level != "info" {
		t.Fatalf("levels = %q/%q/%q", got[0].Level, got[1].Level, got[2].Level)
	}
}

func TestIORecorderGated(t *testing.T) {
	r := NewIORecorder(4)
	r.Record("in", "wired", "#7", "on") // disabled -> dropped
	if len(r.Events(0)) != 0 {
		t.Fatal("recorded while disabled")
	}
	r.SetEnabled(true)
	r.Record("in", "wired", "#7", "on")
	r.Record("out", "airlink", "0x11/ch2", "100")
	ev := r.Events(0)
	if len(ev) != 2 || ev[0].Dir != "in" || ev[1].Value != "100" {
		t.Fatalf("events = %+v", ev)
	}
}

func TestRingConcurrent(t *testing.T) {
	r := NewRing(100)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				r.Add("line")
			}
		}()
	}
	wg.Wait()
	if got := r.Lines(0); len(got) != 100 {
		t.Fatalf("size = %d", len(got))
	}
}
