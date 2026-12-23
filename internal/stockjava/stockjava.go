// Package stockjava runs the original LK IHC Java application as a fallback on
// the new kernel. The stock files live in their own directory tree and Java runs
// chrooted into it; only the storage directory (project, users) is shared with
// ihcd. The mounts and the java command line are in the ihc-java script of the
// 6.18 image; this package decides when Java runs and watches it.
//
// Exactly one of ihcd and Java drives the hardware. The choice is a flag file in
// the storage directory, so it survives a restart.
package stockjava

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const (
	// Flag in the storage directory: run stock Java instead of ihcd.
	Flag = "run-stock-java"
	// Root is the stock file tree Java is chrooted into.
	Root = "/mnt/fsuser-1/stock"
	// SwitchCmd changes between the two (`ihc-switch java|ihcd`): it copies the
	// project, sets the flag and restarts the daemon. It exists only on 6.18.
	SwitchCmd = "/usr/bin/ihc-switch"
	// DaemonCmd starts, stops and restarts the daemon on 6.18.
	DaemonCmd = "/usr/bin/ihc-ihcd"
	// RunCmd prepares the chroot and becomes the java process.
	RunCmd = "/usr/bin/ihc-java"
	// Heartbeat is the FIFO Java sees as its /dev/watchdog.
	Heartbeat = "/run/ihc-java.watchdog"
)

// Status is what the web pages show.
type Status struct {
	Supported bool `json:"supported"` // this system can switch without a restart (6.18)
	Installed bool `json:"installed"` // the stock files are present
	Selected  bool `json:"selected"`  // Java is chosen
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// Read returns the current status.
func Read(storage string) Status {
	return Status{
		Supported: exists(SwitchCmd),
		Installed: exists(Root + "/mnt/fsuser-1/j8/bin/java"),
		Selected:  exists(filepath.Join(storage, Flag)),
	}
}

// Switch starts the change to "java" or "ihcd" and returns at once: the caller
// may be the very daemon that is about to be stopped.
func Switch(to, storage string) error {
	st := Read(storage)
	switch {
	case to != "java" && to != "ihcd":
		return fmt.Errorf("cannot switch to %q", to)
	case !st.Supported:
		return errors.New("this system cannot switch without a restart")
	case to == "java" && !st.Installed:
		return errors.New("the stock Java files are not installed")
	}
	return StartDetached(SwitchCmd, to)
}

// Proc is a running Java process.
type Proc interface {
	Done() <-chan struct{} // closed when it has ended
	Stop()                 // ask it to end, force it if needed, wait for it
}

// Supervisor keeps Java running. Java proves it is alive by writing to its
// watchdog; when that stops, it is restarted. When it keeps failing, GiveUp is
// called, so the house is not left without a controller.
type Supervisor struct {
	Start  func() (Proc, error)
	Beat   <-chan struct{}
	GiveUp func()

	StartLimit time.Duration // until the first heartbeat
	HangLimit  time.Duration // between heartbeats
	GoodRun    time.Duration // a run this long clears the failure count
	Pause      time.Duration // before a restart
	MaxFails   int
}

// Defaults fills in the production limits.
func (s *Supervisor) Defaults() {
	s.StartLimit, s.HangLimit = 4*time.Minute, 90*time.Second
	s.GoodRun, s.Pause, s.MaxFails = 10*time.Minute, 3*time.Second, 3
}

// Run supervises until stop is closed (Java is then stopped too) or it gives up.
func (s *Supervisor) Run(stop <-chan struct{}) {
	fails := 0
	for {
		began := time.Now()
		why := s.once(stop)
		if why == "" {
			return
		}
		if time.Since(began) >= s.GoodRun {
			fails = 0
		}
		fails++
		log.Printf("stock java: %s after %s (failure %d of %d)", why, time.Since(began).Round(time.Second), fails, s.MaxFails)
		if fails >= s.MaxFails {
			log.Print("stock java: keeps failing, going back to ihcd")
			s.GiveUp()
			return
		}
		select {
		case <-stop:
			return
		case <-time.After(s.Pause):
		}
	}
}

// once runs Java once and returns why it ended ("" when stop was closed).
func (s *Supervisor) once(stop <-chan struct{}) string {
	p, err := s.Start()
	if err != nil {
		return "could not start: " + err.Error()
	}
	limit, up := s.StartLimit, false
	t := time.NewTimer(limit)
	defer t.Stop()
	for {
		select {
		case <-stop:
			p.Stop()
			return ""
		case <-p.Done():
			return "ended"
		case <-s.Beat:
			if !up {
				up = true
				log.Print("stock java: running")
			}
			limit = s.HangLimit
			if !t.Stop() {
				select {
				case <-t.C:
				default:
				}
			}
			t.Reset(limit)
		case <-t.C:
			p.Stop()
			return fmt.Sprintf("no sign of life for %s", limit)
		}
	}
}

// proc is the real Java process.
type proc struct {
	cmd  *exec.Cmd
	done chan struct{}
}

func (p *proc) Done() <-chan struct{} { return p.done }

func (p *proc) Stop() {
	_ = p.cmd.Process.Signal(sigTerm)
	select {
	case <-p.done:
	case <-time.After(10 * time.Second):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}

// StartJava starts `ihc-java run`, which execs java in the chroot.
func StartJava() (Proc, error) {
	cmd := exec.Command(RunCmd, "run")
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &proc{cmd: cmd, done: make(chan struct{})}
	go func() {
		err := cmd.Wait()
		if err != nil {
			log.Printf("stock java: process ended: %v", err)
		}
		close(p.done)
	}()
	return p, nil
}

// Cleanup undoes the chroot's mounts, so the data area can be unmounted.
func Cleanup() {
	if out, err := exec.Command(RunCmd, "umount").CombinedOutput(); err != nil {
		log.Printf("stock java: unmounting: %v: %s", err, out)
	}
}
