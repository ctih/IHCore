package brand

import (
	"encoding/xml"
	"os"
	"strings"
	"testing"
)

func TestFill(t *testing.T) {
	got := Fill("<b>{{BRAND}}</b>{{LOGO}}")
	if !strings.HasPrefix(got, "<b>"+Name+"</b><svg ") || !strings.HasSuffix(got, "</svg>") {
		t.Errorf("got %q", got)
	}
	var b strings.Builder
	if err := Write(&b, "<b>{{BRAND}}</b>{{LOGO}}"); err != nil || b.String() != got {
		t.Errorf("written: %q %v", b.String(), err)
	}
	if err := xml.Unmarshal([]byte(Logo), new(struct{})); err != nil {
		t.Errorf("logo.svg: %v", err)
	}
}

// Files that cannot take the name from this package must carry the same one.
func TestNameElsewhere(t *testing.T) {
	for file, want := range map[string]string{
		"../../deploy/install-switch.sh": "\nPRODUCT=\"" + Name + "\"",
		"../../README.md":                "# " + Name + " ",
	} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), want) {
			t.Errorf("%s does not have the name: want %q", file, strings.TrimSpace(want))
		}
	}
}
