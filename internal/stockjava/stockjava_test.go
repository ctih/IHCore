package stockjava

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type fakeProc struct {
	done    chan struct{}
	stopped bool
}

func (p *fakeProc) Done() <-chan struct{} { return p.done }
func (p *fakeProc) Stop()                 { p.stopped = true }

const ms = time.Millisecond

// sup returns a supervisor with short limits and the processes it started.
func sup(start func(n int, p *fakeProc) error) (*Supervisor, *[]*fakeProc, chan struct{}, chan struct{}) {
	var ps []*fakeProc
	beat, gaveUp := make(chan struct{}, 1), make(chan struct{})
	s := &Supervisor{
		Beat: beat, GiveUp: func() { close(gaveUp) },
		StartLimit: 200 * ms, HangLimit: 80 * ms, GoodRun: time.Hour, Pause: ms, MaxFails: 3,
	}
	s.Start = func() (Proc, error) {
		p := &fakeProc{done: make(chan struct{})}
		ps = append(ps, p)
		return p, start(len(ps), p)
	}
	return s, &ps, beat, gaveUp
}

func within(t *testing.T, c <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout: ", what)
	}
}

func run(s *Supervisor, stop chan struct{}) chan struct{} {
	ended := make(chan struct{})
	go func() { s.Run(stop); close(ended) }()
	return ended
}

func TestGivesUpAfterThreeDeaths(t *testing.T) {
	s, ps, _, gaveUp := sup(func(_ int, p *fakeProc) error { close(p.done); return nil })
	ended := run(s, make(chan struct{}))
	within(t, gaveUp, "give up")
	within(t, ended, "end")
	if len(*ps) != 3 {
		t.Errorf("%d starts, want 3", len(*ps))
	}
}

func TestGivesUpWhenItCannotStart(t *testing.T) {
	s, _, _, gaveUp := sup(func(int, *fakeProc) error { return errors.New("no such file") })
	within(t, run(s, make(chan struct{})), "end")
	within(t, gaveUp, "give up")
}

func TestHangingJavaIsStopped(t *testing.T) {
	s, ps, beat, gaveUp := sup(func(int, *fakeProc) error { return nil })
	beat <- struct{}{} // one sign of life, then silence
	within(t, run(s, make(chan struct{})), "end")
	within(t, gaveUp, "give up")
	for i, p := range *ps {
		if !p.stopped {
			t.Errorf("hanging process %d was not stopped", i)
		}
	}
}

func TestHeartbeatKeepsItRunning(t *testing.T) {
	s, ps, beat, _ := sup(func(int, *fakeProc) error { return nil })
	stop := make(chan struct{})
	ended := run(s, stop)
	for i := 0; i < 30; i++ { // well beyond both limits
		beat <- struct{}{}
		time.Sleep(10 * ms)
	}
	close(stop)
	within(t, ended, "end")
	if len(*ps) != 1 || !(*ps)[0].stopped {
		t.Errorf("%d starts, stopped %v; want 1, true", len(*ps), (*ps)[0].stopped)
	}
}

func TestLongRunClearsTheFailureCount(t *testing.T) {
	s, ps, _, gaveUp := sup(func(n int, p *fakeProc) error {
		if n < 6 {
			go func() { time.Sleep(5 * ms); close(p.done) }()
		} else {
			close(p.done)
		}
		return nil
	})
	s.GoodRun = 4 * ms
	within(t, run(s, make(chan struct{})), "end")
	within(t, gaveUp, "give up")
	if len(*ps) < 7 {
		t.Errorf("gave up after %d starts", len(*ps))
	}
}

func TestReadStatus(t *testing.T) {
	dir := t.TempDir()
	if Read(dir).Selected {
		t.Error("selected without the flag")
	}
	os.WriteFile(filepath.Join(dir, Flag), nil, 0o644)
	if !Read(dir).Selected {
		t.Error("flag not seen")
	}
	if err := Switch("something", dir); err == nil {
		t.Error("unknown target accepted")
	}
}
