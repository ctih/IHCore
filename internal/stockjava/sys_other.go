//go:build !linux

package stockjava

import (
	"errors"
	"os"
)

var sigTerm = os.Kill

func startDetached(string, ...string) error { return errors.New("Linux only") }

// OpenHeartbeat needs Linux.
func OpenHeartbeat(string) (<-chan struct{}, error) { return nil, errors.New("Linux only") }
