//go:build !linux

package ubootenv

import "errors"

var errNoMTD = errors.New("ubootenv: only on the controller (linux)")

// Get is a stub off the controller.
func Get() (map[string]string, error) { return nil, errNoMTD }

// Set is a stub off the controller.
func Set(changes map[string]string) (bool, error) { return false, errNoMTD }
