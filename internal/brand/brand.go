// Package brand is the one place that holds the product's name and logo. To
// rename the product, change Name (and logo.svg) here, run the tests and follow
// what they point at: files that cannot read this package are checked there.
//
// Only what people see comes from here. Names that other things depend on stay
// as they are in a rename: the ihcd program and its paths, ihc.conf, the MQTT
// client id and the Home Assistant device name (a setting of the user's).
package brand

import (
	_ "embed"
	"io"
	"strings"
)

// Name is the product name.
const Name = "IHCore"

// Logo is the square logo as an SVG element. It is shown on pages of any
// colour and as the browser tab's icon, so it brings its own colours.
//
//go:embed logo.svg
var Logo string

// Fill puts the name and the logo in the places marked {{BRAND}} and {{LOGO}}.
func Fill(page string) string { return marks().Replace(page) }

// Write is Fill for a long page: it writes the page without holding a copy in memory.
func Write(w io.Writer, page string) error {
	_, err := marks().WriteString(w, page)
	return err
}

func marks() *strings.Replacer {
	return strings.NewReplacer("{{BRAND}}", Name, "{{LOGO}}", strings.TrimSpace(Logo))
}
