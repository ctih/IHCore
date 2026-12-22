//go:build !linux

package led

// No-op stubs so the firmware builds and unit-tests on non-Linux hosts. The real
// sysfs writes are in led_linux.go.

func Set(name string, on bool) error           { return nil }
func Blink(name string, onMs, offMs int) error { return nil }
func Heartbeat(name string) error              { return nil }
func Flash(name string, ms int) error          { return nil }
