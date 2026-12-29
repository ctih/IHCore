package devices

import (
	"fmt"
	"strings"

	"ihc-fw/internal/project"
)

// generic has the names that products give their outputs and inputs by themselves. The
// name of the product says more.
var generic = map[string]bool{
	"udgang": true, "indgang": true, "output": true, "input": true, "utg\u00e5ng": true, "ing\u00e5ng": true, "ausgang": true, "eingang": true,
	"udgang for 230v": true, "output for 230v": true, "lys niveau": true, "lysniveau": true, "light level": true,
	"alarm detektion": true, "alarm detection": true, "tilstedev\u00e6relses indikering": true, "presence indication": true,
}

// Generic reports whether a name says nothing about what it belongs to: "Udgang".
func Generic(name string) bool { return generic[strings.ToLower(strings.TrimSpace(name))] }

// JoinNames puts b after a. What a ends with and b starts with is there only once:
// "1st floor Kitchen" and "Kitchen lamp".
func JoinNames(a, b string) string {
	x, y := strings.Fields(a), strings.Fields(b)
	for n := min(len(x), len(y)); n > 0; n-- {
		if plainLetters(strings.Join(x[len(x)-n:], " ")) == plainLetters(strings.Join(y[:n], " ")) {
			y = y[n:]
			break
		}
	}
	return strings.Join(append(x, y...), " ")
}

// plainLetters is for comparing: people write the same room in several ways.
func plainLetters(s string) string {
	return strings.NewReplacer(",", "", "\u00e6", "a", "\u00e4", "a", "\u00e5", "a", "\u00f8", "o", "\u00f6", "o", "\u00e9", "e", "\u00fc", "u").Replace(strings.ToLower(s))
}

// InRoom names resources the way one does inside their room: without the name of the
// room, and so that no two of a room have the same name.
func InRoom(rs []project.Resource) map[int]string {
	names, used := map[int]string{}, map[string]bool{}
	for _, r := range rs {
		room, name := strings.TrimSpace(r.Room), strings.TrimSpace(r.Name)
		product := strings.Join(strings.Fields(JoinNames(room, r.Product))[len(strings.Fields(room)):], " ")
		if product != "" && Generic(name) && r.Block == 0 { // a function block has several
			name = ""
		}
		s := JoinNames(product, name)
		if s == "" {
			s = strings.TrimSpace(r.In.Name)
		}
		if s == "" {
			continue
		}
		full := s
		for i := 2; used[strings.ToLower(room+"\x00"+full)]; i++ {
			full = fmt.Sprintf("%s %d", s, i)
		}
		used[strings.ToLower(room+"\x00"+full)] = true
		names[r.ID] = full
	}
	return names
}
