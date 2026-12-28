package app

import (
	"bytes"
	"compress/gzip"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"ihc-fw/internal/project"
	"ihc-fw/internal/projsrc"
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
	Changed     bool       `json:"changed"` // names were changed that are used after a restart
}

type projRoom struct {
	ID       int           `json:"id"` // 0 if it cannot be renamed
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
	case (r.Measure != 0 || strings.HasPrefix(r.Kind, "dataline_")) && r.Addr > 0:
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
	a.mu.Lock()
	defer a.mu.Unlock()
	v.Changed = len(a.renamed) > 0
	name := func(id int, name string) string {
		if s, ok := a.renamed[id]; ok {
			return s
		}
		return name
	}
	// Preserve document order while grouping.
	roomIdx := map[int]int{}
	prodIdx := map[string]int{} // key = room\x00product
	for _, r := range p.Resources {
		ri, ok := roomIdx[r.Group]
		if !ok {
			ri = len(v.Rooms)
			roomIdx[r.Group] = ri
			v.Rooms = append(v.Rooms, projRoom{ID: r.Group, Name: name(r.Group, r.Room)})
		}
		pkey := fmt.Sprint(r.Group, "\x00", r.Product)
		pi, ok := prodIdx[pkey]
		if !ok {
			pi = len(v.Rooms[ri].Products)
			prodIdx[pkey] = pi
			v.Rooms[ri].Products = append(v.Rooms[ri].Products, projProduct{Name: r.Product})
		}
		v.Rooms[ri].Products[pi].Resources = append(v.Rooms[ri].Products[pi].Resources, projResource{
			ID: r.ID, Name: name(r.ID, r.Name), Kind: r.Kind, Addr: resourceAddr(r),
		})
	}
	return v
}

// ---- rename one resource or room (POST /api/project/rename) --------------

// projectRename changes the name= attribute of the resource or room with the given
// decimal id, patching the stored .vis XML text in place so every other byte —
// and the file's ISO-8859-1 encoding — is preserved, then backing up and
// rewriting ihcproject.gz. Only the changed element is checked: to read the whole
// project again takes the controller many seconds. The edit applies on the next restart (the
// running engine model is not reloaded). The previous file is kept as .bak.
func (a *App) projectRename(id int, name string) error {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, name))
	if r := []rune(name); len(r) > 120 {
		name = strings.TrimSpace(string(r[:120]))
	}
	a.projMu.Lock()
	defer a.projMu.Unlock()
	raw, err := a.projectRaw() // decompressed ISO-8859-1 bytes, byte-preserved
	if err != nil {
		return err
	}
	patched, err := patchName(raw, id, name)
	if err != nil {
		return err
	}
	if err := a.projectWrite(patched); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.renamed == nil {
		a.renamed = map[int]string{}
	}
	a.renamed[id] = name
	return nil
}

// patchName rewrites the name= attribute of the element whose _0x id has the given
// decimal value. IHC Visual writes the name of a room in note= too, so that changes
// with it unless the user wrote something else there. Element ids in a .vis project are
// globally unique, so the match is unambiguous; the function refuses if it finds zero or
// several, or if the name cannot be read back.
func patchName(doc string, id int, name string) (string, error) {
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
		return "", fmt.Errorf("id %d not found in project", id)
	}
	if count > 1 {
		return "", fmt.Errorf("id %d is ambiguous (%d matches)", id, count)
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
		return "", fmt.Errorf("id %d is not an editable resource or room", id)
	}
	value := xmlAttr(name, isLatin1(doc))
	newTag := setAttr(tag, "name", value)
	if strings.HasPrefix(tag, "<group ") {
		if name == "" {
			return "", errors.New("a room must have a name")
		}
		if old, ok := rawAttr(tag, "name"); ok {
			if note, ok := rawAttr(tag, "note"); ok && note == old {
				newTag = setAttr(newTag, "note", value)
			}
		}
	}
	if back, err := readName(newTag, isLatin1(doc)); err != nil || back != name {
		return "", fmt.Errorf("the name has characters that cannot be used: %v", err)
	}
	return doc[:lt] + newTag + doc[tagEnd:], nil
}

// readName reads the name from a start tag with the XML decoder.
func readName(tag string, latin1 bool) (string, error) {
	if latin1 {
		r := make([]rune, len(tag))
		for i := range r {
			r[i] = rune(tag[i])
		}
		tag = string(r)
	}
	t, err := xml.NewDecoder(strings.NewReader(tag)).Token()
	if err != nil {
		return "", err
	}
	if se, ok := t.(xml.StartElement); ok {
		for _, a := range se.Attr {
			if a.Name.Local == "name" {
				return a.Value, nil
			}
		}
	}
	return "", errors.New("no name")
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

// isRenameableTag reports whether a start tag is something the UI may rename: a
// resource (resource_* / dataline_* / airlink_*) or a room (group).
func isRenameableTag(tag string) bool {
	p := 1
	for p < len(tag) && (tag[p] == '/' || tag[p] == ' ') {
		p++
	}
	rest := tag[p:]
	return strings.HasPrefix(rest, "group ") ||
		strings.HasPrefix(rest, "resource_") ||
		strings.HasPrefix(rest, "dataline_") ||
		strings.HasPrefix(rest, "airlink_")
}

// rawAttr returns the value of an attribute in a start tag as it is in the file.
func rawAttr(tag, attr string) (string, bool) {
	_, rest, ok := strings.Cut(tag, " "+attr+`="`)
	if !ok {
		return "", false
	}
	value, _, ok := strings.Cut(rest, `"`)
	return value, ok
}

// setAttr replaces the value of an attribute in a start tag, or inserts it right after
// the tag name when the element has none. value comes from xmlAttr.
func setAttr(tag, attr, value string) string {
	if k := strings.Index(tag, " "+attr+`="`); k >= 0 {
		vs := k + len(attr) + 3
		if ve := strings.IndexByte(tag[vs:], '"'); ve >= 0 {
			return tag[:vs] + value + tag[vs+ve:]
		}
	}
	// No name attribute: insert after the tag name token (`<dataline_output`).
	p := 1
	for p < len(tag) && tag[p] != ' ' && tag[p] != '>' && tag[p] != '/' {
		p++
	}
	return tag[:p] + " " + attr + `="` + value + `"` + tag[p:]
}

// isLatin1 reports whether the project file says that it is ISO-8859-1, as IHC Visual
// writes it.
func isLatin1(doc string) bool {
	head, _, ok := strings.Cut(doc[:min(len(doc), 200)], "?>")
	return ok && strings.Contains(strings.ToUpper(head), `ENCODING="ISO-8859-1"`)
}

// xmlAttr escapes a string for an XML double-quoted attribute of the project file. With
// latin1, letters like æ are written as IHC Visual does, one byte each; all others
// become numeric character references, which are right in every encoding.
func xmlAttr(s string, latin1 bool) string {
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
			case latin1 && r >= 0xA0 && r <= 0xFF:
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
func (a *App) projectSave(doc string) error {
	// 1. Validate: it must parse and contain resources, so a broken edit can't
	// replace a working project.
	plain, err := projsrc.Plain([]byte(doc)) // an uploaded ihcproject.gz is fine too
	if err != nil {
		return err
	}
	doc = string(plain)
	if _, err := parseProject(doc); err != nil {
		return err
	}
	a.projMu.Lock()
	defer a.projMu.Unlock()
	return a.projectWrite(doc)
}

// projectWrite is the rest of projectSave. Call it with a.projMu held.
func (a *App) projectWrite(doc string) error {
	// 2. Back up the current file.
	cur := a.projectFile()
	if b, err := os.ReadFile(cur); err == nil {
		_ = os.WriteFile(cur+".bak", b, 0o644)
	}
	// 3. Gzip and write atomically.
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte(doc)); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return writeSync(cur, buf.Bytes())
}
