package led

import (
	"path/filepath"
	"testing"
)

func TestValid(t *testing.T) {
	for _, n := range []string{Green, Red, Blue} {
		if !Valid(n) {
			t.Errorf("Valid(%q) = false, want true", n)
		}
	}
	if Valid("led-purple") {
		t.Error("Valid(led-purple) = true, want false")
	}
}

func TestPath(t *testing.T) {
	want := filepath.Join(sysBase, "power-green", "brightness")
	if got := path(Green, "brightness"); got != want {
		t.Errorf("path = %q, want %q", got, want)
	}
}
