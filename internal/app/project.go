package app

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"ihc-fw/internal/project"
)

// projectFile is the gzip'd utcs_project XML the daemon loads at boot.
func (a *App) projectFile() string { return filepath.Join(a.storage, "ihcproject.gz") }

// ---- structured project view (GET /api/project) --------------------------

type projView struct {
	Customer    string     `json:"customer"`
	Installer   string     `json:"installer"`
	VisualMajor int        `json:"visual_major"`
	VisualMinor int        `json:"visual_minor"`
	Resources   int        `json:"resources"`
	Links       int        `json:"links"`
	Programs    int        `json:"programs"`
	Rooms       []projRoom `json:"rooms"`
}

type projRoom struct {
	Name     string        `json:"name"`
	Products []projProduct `json:"products"`
}

type projProduct struct {
	Name      string         `json:"name"`
	Resources []projResource `json:"resources"`
}

type projResource struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	Addr string `json:"addr"` // human hardware address, or "" for logic-only
}

func resourceAddr(r project.Resource) string {
	switch {
	case r.Dimmer != 0:
		return fmt.Sprintf("RS485 %02X", r.Dimmer)
	case strings.HasPrefix(r.Kind, "dataline_") && r.Addr > 0:
		return fmt.Sprintf("Dataline #%d", r.Addr)
	case strings.HasPrefix(r.Kind, "airlink_") && r.Serial != 0:
		if r.Channel > 0 {
			return fmt.Sprintf("RF %012X ch%d", r.Serial, r.Channel)
		}
		return fmt.Sprintf("RF %012X", r.Serial)
	}
	return ""
}

// projectView groups the parsed project by room → product → resource for the UI.
func (a *App) projectView() any {
	p := a.proj
	v := projView{
		Customer: p.Customer, Installer: p.Installer,
		VisualMajor: p.VisualMajor, VisualMinor: p.VisualMinor,
		Resources: len(p.Resources), Links: len(p.Links), Programs: len(p.Programs),
	}
	// Preserve document order while grouping.
	roomIdx := map[string]int{}
	prodIdx := map[string]int{} // key = room\x00product
	for _, r := range p.Resources {
		ri, ok := roomIdx[r.Room]
		if !ok {
			ri = len(v.Rooms)
			roomIdx[r.Room] = ri
			v.Rooms = append(v.Rooms, projRoom{Name: r.Room})
		}
		pkey := r.Room + "\x00" + r.Product
		pi, ok := prodIdx[pkey]
		if !ok {
			pi = len(v.Rooms[ri].Products)
			prodIdx[pkey] = pi
			v.Rooms[ri].Products = append(v.Rooms[ri].Products, projProduct{Name: r.Product})
		}
		v.Rooms[ri].Products[pi].Resources = append(v.Rooms[ri].Products[pi].Resources, projResource{
			ID: r.ID, Name: r.Name, Kind: r.Kind, Addr: resourceAddr(r),
		})
	}
	return v
}

// ---- rename one resource (POST /api/project/rename) ----------------------

// projectRename changes the name= attribute of the resource with the given
// decimal id, patching the stored .vis XML text in place so every other byte —
// and the file's ISO-8859-1 encoding — is preserved, then validating, backing
// up and rewriting ihcproject.gz. The edit applies on the next restart (the
// running engine model is not reloaded). The previous file is kept as .bak.
func (a *App) projectRename(id int, name string) error {
	name = strings.TrimSpace(name)
	if len(name) > 120 {
		name = name[:120]
	}
	raw, err := a.projectRaw() // decompressed ISO-8859-1 bytes, byte-preserved
	if err != nil {
		return err
	}
	patched, err := patchResourceName(raw, id, name)
	if err != nil {
		return err
	}
	return a.projectSave(patched) // validates + backs up + gzips
}

// patchResourceName rewrites the name= attribute of the element whose _0x id has
// the given decimal value. Element ids in a .vis project are globally unique, so
// the match is unambiguous; the function refuses if it finds zero or several.
func patchResourceName(doc string, id int, name string) (string, error) {
	const idAttr = `id="`
	found, count := -1, 0
	for i := 0; i < len(doc); {
		j := strings.Index(doc[i:], idAttr)
		if j < 0 {
			break
		}
		vs := i + j + len(idAttr)
		ve := strings.IndexByte(doc[vs:], '"')
		if ve < 0 {
			break
		}
		val := doc[vs : vs+ve]
		if strings.HasPrefix(val, "_0x") && idHexValue(val) == id {
			count++
			found = i + j // index of `id="` inside the start tag
		}
		i = vs + ve + 1
	}
	if count == 0 {
		return "", fmt.Errorf("resource id %d not found in project", id)
	}
	if count > 1 {
		return "", fmt.Errorf("resource id %d is ambiguous (%d matches)", id, count)
	}
	lt := strings.LastIndexByte(doc[:found], '<')
	if lt < 0 {
		return "", fmt.Errorf("malformed element for id %d", id)
	}
	rel := strings.IndexByte(doc[found:], '>')
	if rel < 0 {
		return "", fmt.Errorf("malformed element for id %d", id)
	}
	tagEnd := found + rel + 1
	tag := doc[lt:tagEnd]
	if !isRenameableTag(tag) {
		return "", fmt.Errorf("id %d is not an editable resource", id)
	}
	newTag := setNameAttr(tag, xmlAttrASCII(name))
	return doc[:lt] + newTag + doc[tagEnd:], nil
}

// idHexValue converts an "_0x1eff5b" id string to its decimal value.
func idHexValue(s string) int {
	s = strings.TrimPrefix(s, "_0x")
	if s == "" {
		return 0
	}
	v, err := strconv.ParseInt(s, 16, 64)
	if err != nil {
		return 0
	}
	return int(v)
}

// isRenameableTag reports whether a start tag is a resource element (the only
// things the UI may rename): resource_* / dataline_* / airlink_*.
func isRenameableTag(tag string) bool {
	p := 1
	for p < len(tag) && (tag[p] == '/' || tag[p] == ' ') {
		p++
	}
	rest := tag[p:]
	return strings.HasPrefix(rest, "resource_") ||
		strings.HasPrefix(rest, "dataline_") ||
		strings.HasPrefix(rest, "airlink_")
}

// setNameAttr replaces the value of the name="…" attribute in a start tag, or
// inserts one right after the tag name when the element has none. value must
// already be XML-attribute-escaped and ASCII-only.
func setNameAttr(tag, value string) string {
	if k := strings.Index(tag, ` name="`); k >= 0 {
		vs := k + len(` name="`)
		if ve := strings.IndexByte(tag[vs:], '"'); ve >= 0 {
			return tag[:vs] + value + tag[vs+ve:]
		}
	}
	// No name attribute: insert after the tag name token (`<dataline_output`).
	p := 1
	for p < len(tag) && tag[p] != ' ' && tag[p] != '>' && tag[p] != '/' {
		p++
	}
	return tag[:p] + ` name="` + value + `"` + tag[p:]
}

// xmlAttrASCII escapes a string for an XML double-quoted attribute and emits any
// non-ASCII rune as a numeric character reference, so the result is pure ASCII
// and can be spliced into the ISO-8859-1 project file without re-encoding.
func xmlAttrASCII(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\t', '\n', '\r':
			b.WriteByte(' ')
		default:
			switch {
			case r < 0x20:
				// drop other control characters
			case r < 0x80:
				b.WriteByte(byte(r))
			default:
				fmt.Fprintf(&b, "&#%d;", r)
			}
		}
	}
	return b.String()
}

// ---- raw .vis view / edit (GET/POST /api/project/raw) --------------------

// projectRaw returns the decompressed utcs_project XML.
func (a *App) projectRaw() (string, error) {
	f, err := os.Open(a.projectFile())
	if err != nil {
		return "", err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return "", fmt.Errorf("gunzip: %w", err)
	}
	defer zr.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(zr); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// projectSave validates, backs up and writes a new project XML. It does NOT
// reload the running engine — the new project takes effect on the next restart
// (the caller tells the user). The previous file is kept as ihcproject.gz.bak so
// a bad edit can be rolled back.
func (a *App) projectSave(xml string) error {
	// 1. Validate: it must parse and contain resources, so a broken edit can't
	// replace a working project.
	p, err := project.Parse(strings.NewReader(xml))
	if err != nil {
		return fmt.Errorf("invalid project XML: %w", err)
	}
	if len(p.Resources) == 0 {
		return fmt.Errorf("project has no resources — refusing to save")
	}
	// 2. Back up the current file.
	cur := a.projectFile()
	if b, err := os.ReadFile(cur); err == nil {
		_ = os.WriteFile(cur+".bak", b, 0o644)
	}
	// 3. Gzip and write atomically.
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte(xml)); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	tmp := cur + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, cur)
}
