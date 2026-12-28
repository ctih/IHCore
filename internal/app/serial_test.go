package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadSerial(t *testing.T) {
	f := filepath.Join(t.TempDir(), "chip")
	if s := readSerial(f); s != "" {
		t.Errorf("no chip: %q", s)
	}
	empty := strings.Repeat("\xff", 128)
	for chip, want := range map[string]string{
		"CN1801000001 HRB77795-05\n" + empty: "CN1801000001",
		"CN1801000001" + empty:               "CN1801000001",
		empty:                                "",
		strings.Repeat("\x00", 128):          "",
		"0000000000 x":                       "",
		"CN18":                               "",
		"":                                   "",
	} {
		if err := os.WriteFile(f, []byte(chip), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := readSerial(f); got != want {
			t.Errorf("%q: %q", chip, got)
		}
	}
}
