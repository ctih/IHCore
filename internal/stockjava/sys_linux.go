package stockjava

import (
	"os"
	"os/exec"
	"syscall"
	"time"
)

const sigTerm = syscall.SIGTERM

// StartDetached starts a program that goes on when this one ends.
func StartDetached(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() //nolint:errcheck // only to reap it if we live that long
	return nil
}

// OpenHeartbeat creates the FIFO and reports every write to it.
func OpenHeartbeat(path string) (<-chan struct{}, error) {
	_ = os.Remove(path)
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		return nil, err
	}
	// Read-write: the FIFO then never reports end-of-file, and Java can open it
	// for writing at any time without blocking.
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	beat := make(chan struct{}, 1)
	go func() {
		buf := make([]byte, 256)
		for {
			if _, err := f.Read(buf); err != nil {
				time.Sleep(time.Second)
				continue
			}
			select {
			case beat <- struct{}{}:
			default:
			}
		}
	}()
	return beat, nil
}
