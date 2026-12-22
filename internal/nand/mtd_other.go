//go:build !linux

package nand

import "errors"

var errNoMTD = errors.New("flash access needs Linux")

// Partitions lists the flash partitions (Linux only).
func Partitions() (map[string]string, error) { return nil, errNoMTD }

// Open opens a flash partition (Linux only).
func Open(string, bool) (Dev, error) { return nil, errNoMTD }
