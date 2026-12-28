package app

import (
	"os"
	"strings"
)

// The board has a small memory chip with its serial number and the number of its design,
// "CN1801000001 HRB77795-05", put there when it was made. Both kernels show it here.
const boardChip = "/sys/bus/i2c/devices/0-0050/eeprom"

// readSerial returns the serial number in the chip, "" if there is none.
func readSerial(file string) string {
	b, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	s := string(b)
	if i := strings.IndexFunc(s, func(r rune) bool { return r <= ' ' || r > '~' }); i >= 0 {
		s = s[:i]
	}
	if len(s) < 8 || strings.Trim(s, s[:1]) == "" { // empty or damaged
		return ""
	}
	return s
}
