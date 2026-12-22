//go:build !linux

package recovery

// Host stubs so the package builds and unit-tests on non-linux dev machines.
// The real behavior lives in recovery_linux.go.

func fsyncDir(string) error { return nil }
func sysReboot() error      { return nil }
func ihcdRunning() bool     { return false }
