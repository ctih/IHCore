//go:build !linux

package kmod

import "errors"

// errUnsupported is returned by all module operations off the controller, so host
// builds and tests compile and the web handlers degrade gracefully.
var errUnsupported = errors.New("kmod: kernel modules are only supported on the controller (linux)")

// Manager is a no-op stand-in on non-linux hosts.
type Manager struct{}

// New returns a stub manager. driversDir/manifestPath are accepted for signature
// parity with the linux build.
func New(driversDir, manifestPath string) *Manager { return &Manager{} }

func (m *Manager) List() []DriverView { return nil }

func (m *Manager) Test(name string, ko []byte) (TestResult, error) {
	return TestResult{}, errUnsupported
}

func (m *Manager) Install(name string) (Entry, error) { return Entry{}, errUnsupported }

func (m *Manager) Remove(name string) error { return errUnsupported }

func (m *Manager) Restore(name string) error { return errUnsupported }

func (m *Manager) Purge(name string) error { return errUnsupported }

func (m *Manager) UseVersion(name, id string) error { return errUnsupported }

func (m *Manager) DeleteVersion(name, id string) error { return errUnsupported }

func (m *Manager) Load(name string) error { return errUnsupported }

func (m *Manager) Unload(name string) error { return errUnsupported }

func (m *Manager) SetAutoload(name string, on bool) error { return errUnsupported }

func (m *Manager) LoadAutoAtBoot() {}

func (m *Manager) Library() Library { return Library{} }

func (m *Manager) LibraryLoad(name string) error { return errUnsupported }

func (m *Manager) LibraryUnload(name string) error { return errUnsupported }

// KeepCost is what copying a driver to the internal memory takes.
type KeepCost struct{}

func (m *Manager) LibraryKeepCost(name string) (KeepCost, error) { return KeepCost{}, errUnsupported }

func (m *Manager) LibraryKeep(name string, on bool) error { return errUnsupported }
