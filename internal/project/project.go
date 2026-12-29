// Package project parses an IHC .vis project (the utcs_project XML stored,
// gzip'd, as storage/ihcproject.gz) into a resource model the firmware can use:
// every addressable resource with its Open-API id, name, kind, and the room +
// product/function-block it lives in, plus the logic links between resources.
//
// It streams the XML (token by token) so it stays cheap in RAM on the
// controller, and decodes the project's ISO-8859-1 bytes (Danish names) itself.
//
// Hierarchy (see memory ihc-vis-project):
//
//	utcs_project
//	  groups > group (ROOM)
//	    product_dataline | product_airlink | functionblock (PRODUCT/BLOCK)
//	      inputs|outputs (wrappers)
//	        resource_* / dataline_* / airlink_* (RESOURCE, has _0xHEX id)
//	          link_to_resource | link_from_resource (logic wiring)
//
// Resource ids are "_0x<hex>"; the Open API addresses them by the DECIMAL value.
package project

import (
	"compress/gzip"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"ihc-fw/internal/driver"
)

// Resource is one addressable project resource (a physical datapoint or a
// function-block variable).
type Resource struct {
	ID      int    // decimal id (== Open API resource id)
	HexID   string // original "_0x..." form
	Kind    string // element tag, e.g. dataline_output, resource_enum
	Name    string
	Room    string // enclosing group (room) name
	Group   int    // id of that group, 0 if none
	Product string // enclosing product position/name or function-block name
	Init    int64  // initial runtime value in engine units: timer/time → ms; enum → EnumValue id; on/off → 1/0; numbers as they are
	Backup  bool   // the value survives a power cut (backup="yes")

	// Hardware address (physical resources only; 0/"" for function-block variables):
	Addr    int    // wired dataline point (address_dataline, 1-based 1..128)
	Channel int    // RF device channel (address_channel, 1-based)
	Serial  uint64 // RF device serial (enclosing product_airlink serialnumber, 48-bit)
	Dimmer  int    // RS485 LED dimmer channel id (0x80..0xBF)

	In Product // the product it belongs to, empty for a function block

	Block int    // id of the function block it belongs to, 0 for a product or a constant in a program
	Part  string // where it is in the block: Inputs, Outputs, ...

	// What a wired sensor measures (Addr is the sensor's input), and the id of the
	// resource that is added to it, 0 if none.
	Measure driver.Measure
	Offset  int
}

// The parts of a function block.
const (
	Inputs   = "inputs"
	Outputs  = "outputs"
	Settings = "settings"
	Internal = "internalsettings"
)

// Product is the kind of device a resource belongs to, as IHC Visual knows it.
type Product struct {
	ID   int    // product_identifier, the same for all devices of a type
	Icon int    // picture in IHC Visual, tells lamps from outlets and sensors
	Name string // "FUGA Tryk 6 tast"
}

// Physical reports whether the resource is a real I/O point (has a hardware address).
func (r Resource) Physical() bool {
	switch {
	case strings.HasPrefix(r.Kind, "dataline_"):
		return r.Addr > 0
	case strings.HasPrefix(r.Kind, "airlink_"):
		return r.Serial != 0 && r.Channel > 0 || r.Dimmer != 0
	}
	return false
}

// Switchable reports whether the resource is a real on/off output.
func (r Resource) Switchable() bool { return r.Physical() && IsRelayTag(r.Kind) }

// IsRelayTag reports whether a resource tag is an output that is on or off.
func IsRelayTag(tag string) bool {
	return strings.Contains(tag, "output") || tag == "airlink_relay"
}

// Dimmable reports whether the resource is the light level of a real dimmer.
func (r Resource) Dimmable() bool { return r.Physical() && r.Kind == "airlink_dimming" }

// newResource builds a Resource from its XML element, capturing the initial
// runtime value the engine needs for operands (timer durations, enum constants)
// and the hardware address (wired point / RF channel + enclosing device serial).
func newResource(se xml.StartElement, room, product string, serial uint64) Resource {
	return Resource{
		ID: parseHexID(attrOf(se, "id")), HexID: attrOf(se, "id"), Kind: se.Name.Local,
		Name: attrOf(se, "name"), Room: room, Product: product,
		Init:    resourceInit(se),
		Backup:  strings.EqualFold(strings.TrimSpace(attrOf(se, "backup")), "yes"),
		Addr:    parseHexID(attrOf(se, "address_dataline")),
		Channel: parseHexID(attrOf(se, "address_channel")),
		Serial:  serial,
	}
}

// resourceInit extracts a resource's initial runtime value in engine units:
// timer kinds → total milliseconds; time-of-day → ms since midnight; enum →
// EnumValue reference id; on/off → 1/0; counters and levels as they are.
func resourceInit(se xml.StartElement) int64 {
	atoi := func(name string) int64 { n, _ := strconv.Atoi(attrOf(se, name)); return int64(n) }
	switch se.Name.Local {
	case "resource_timer", "resource_timertime":
		return ((atoi("hour")*60+atoi("minute"))*60+atoi("second"))*1000 + atoi("millisecond")
	case "resource_time":
		return (atoi("hour")*60+atoi("minute"))*60 + atoi("second") // seconds of day
	case "resource_date":
		return atoi("month")*100 + atoi("day") // annual key (year ignored by logic)
	case "resource_weekday":
		return weekdayNumber(attrOf(se, "inivalue")) // MONDAY=0 .. SUNDAY=6
	case "resource_enum":
		return int64(parseHexID(attrOf(se, "inivalue")))
	case "resource_temperature", "resource_humidity_level", "resource_floating_point":
		return int64(math.Round(number(attrOf(se, "inivalue")) * 100))
	case "resource_light":
		return int64(number(attrOf(se, "inivalue")))
	}
	if strings.EqualFold(strings.TrimSpace(attrOf(se, "inivalue")), "on") {
		return 1
	}
	return atoi("inivalue") // 0 for "off" and none
}

func number(s string) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(f) || math.Abs(f) > math.MaxInt32 {
		return 0
	}
	return f
}

// weekdayNumber maps an IHC weekday name to its number (MONDAY=0 .. SUNDAY=6);
// an empty/unknown name defaults to Monday (0), as the runtime does.
func weekdayNumber(name string) int64 {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "tuesday":
		return 1
	case "wednesday":
		return 2
	case "thursday":
		return 3
	case "friday":
		return 4
	case "saturday":
		return 5
	case "sunday":
		return 6
	default: // monday or unspecified
		return 0
	}
}

// AirlinkDevice is one RF (IHC Wireless) device as described by the project: its
// serial, the human name and physical position the installer gave it, its device
// type, and the room (group) it lives in. The firmware matches a paired/seen
// serial against these to show a real identity instead of a bare hex serial.
type AirlinkDevice struct {
	Serial     uint64
	Name       string // product_airlink "name" (e.g. "Tryk 4 tast")
	Position   string // product_airlink "position" (e.g. "test")
	Room       string // enclosing group (room) name
	DeviceType int    // product_airlink "device_type"
}

// FriendlyName composes a human label from room / position / name, skipping empty
// parts — e.g. "Stue / test / Tryk 4 tast".
func (d AirlinkDevice) FriendlyName() string {
	parts := make([]string, 0, 3)
	for _, s := range []string{d.Room, d.Position, d.Name} {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " / ")
}

// Link is a logic connection between resources (resource value propagation).
type Link struct {
	Kind   string // link_to_resource (into a resource) | link_from_resource (out of one)
	ID     int    // the link element's own id
	Target int    // the "link" attribute's target id
	Owner  int    // id of the enclosing resource
}

// SceneValue is what one output becomes when a scene is recalled (and what
// storing the scene overwrites).
type SceneValue struct {
	ID     int // the scene_relay / scene_dimmer element's id
	Scene  int // id of the resource_scene that recalls it
	Target int // id of the output it sets
	Value  int64
	Ramp   int // ms, dimmers only
	Delay  int // ms, dimmers only

	link int // the scene_link that names the scene
}

// LEDDimmer is one channel of an RS485 LED dimmer that is in use.
type LEDDimmer struct {
	Channel          int    // channel id on the line, 0x80..0xBF
	Name             string // room / position / channel
	Level            int    // id of its light level resource (airlink_dimming)
	Sync             bool   // the channels of the product follow each other
	Min, Max         int    // percent
	FadeUp, FadeDown int    // ms
	Rate             int    // hold-to-dim from one end to the other, ms
	LoadMode         string // auto, rc, rl
}

// DimmerScene is a scene that the LED dimmers remember, by its number there.
type DimmerScene struct {
	Scene  int // id of the resource_scene
	Values []SceneValue
}

// Project is the parsed model.
type Project struct {
	ID1, ID2                 int // identity of the project (id1, id2)
	VisualMajor, VisualMinor int
	Customer, Installer      string
	Resources                []Resource
	Links                    []Link
	Programs                 []Program
	Scenes                   []SceneValue
	Airlink                  []AirlinkDevice
	LEDDimmers               []LEDDimmer
	Indications              map[int]int // light level id -> its "light is on" resource
}

// DimmerScenes returns the scenes that LED dimmers take part in, in the order in
// which the stock software numbers them (and has stored them in the dimmers).
func (p *Project) DimmerScenes() []DimmerScene {
	level := map[int]bool{}
	for _, d := range p.LEDDimmers {
		level[d.Level] = true
	}
	var out []DimmerScene
	num := map[int]int{}
	for _, s := range p.Scenes {
		if !level[s.Target] || s.Scene == 0 {
			continue
		}
		n, ok := num[s.Scene]
		if !ok {
			n = len(out)
			num[s.Scene] = n
			out = append(out, DimmerScene{Scene: s.Scene})
		}
		out[n].Values = append(out[n].Values, s)
	}
	return out
}

// AirlinkBySerial returns the project's description of the RF device with the
// given serial, if the project knows it.
func (p *Project) AirlinkBySerial(serial uint64) (AirlinkDevice, bool) {
	for i := range p.Airlink {
		if p.Airlink[i].Serial == serial {
			return p.Airlink[i], true
		}
	}
	return AirlinkDevice{}, false
}

// FriendlyName composes a human label from room / product / name, skipping
// empty parts — e.g. "1 sal. Stue / Stor stue lys, nord top / Udgang".
func (r Resource) FriendlyName() string {
	parts := make([]string, 0, 3)
	for _, s := range []string{r.Room, r.Product, r.Name} {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " / ")
}

// ByID returns the resource with the given decimal id.
func (p *Project) ByID(id int) (*Resource, bool) {
	for i := range p.Resources {
		if p.Resources[i].ID == id {
			return &p.Resources[i], true
		}
	}
	return nil, false
}

// ParseGzip gunzips r (storage/ihcproject.gz bytes) then parses it.
func ParseGzip(r io.Reader) (*Project, error) {
	zr, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("gzip: %w", err)
	}
	defer zr.Close()
	return Parse(zr)
}

const ledChannelTag = "rs485_led_dimmer_channel"

func isResourceTag(tag string) bool {
	if strings.HasSuffix(tag, "_modules") {
		return false
	}
	return strings.HasPrefix(tag, "resource_") ||
		strings.HasPrefix(tag, "dataline_") ||
		strings.HasPrefix(tag, "airlink_") ||
		strings.HasPrefix(tag, "rs485_led_dimmer_error_state_") ||
		tag == "light_indication"
}

func isProductTag(tag string) bool {
	return tag == "functionblock" || strings.HasPrefix(tag, "product_") || tag == ledChannelTag
}

// parseHexID converts "_0x1eff5b" to its decimal value. Returns 0 for "_0x0".
func parseHexID(s string) int {
	s = strings.TrimPrefix(s, "_0x")
	s = strings.TrimPrefix(s, "0x")
	if s == "" {
		return 0
	}
	v, err := strconv.ParseInt(s, 16, 64)
	if err != nil {
		return 0
	}
	return int(v)
}

// parseHexU64 converts "_0x640111223344" to its 64-bit value (RF serials are
// 48-bit, so this must not truncate to int on a 32-bit build).
func parseHexU64(s string) uint64 {
	s = strings.TrimPrefix(s, "_0x")
	s = strings.TrimPrefix(s, "0x")
	if s == "" {
		return 0
	}
	v, err := strconv.ParseUint(s, 16, 64)
	if err != nil {
		return 0
	}
	return v
}

type frame struct {
	setRoom, setProduct, setRes, setSerial bool
	prevRoom, prevProduct                  string
	prevGroup                              int
	prevRes                                int
	prevSerial                             uint64
	setLED                                 bool
	prevIn                                 Product
	first                                  int // number of resources before this product
	setBlock, setPart                      bool
}

// Parse reads the utcs_project XML from r (ISO-8859-1) into a Project.
func Parse(r io.Reader) (*Project, error) {
	dec := xml.NewDecoder(r)
	dec.CharsetReader = charsetReader

	p := &Project{Indications: map[int]int{}}
	var stack []frame
	var curRoom, curProduct string
	var curRes, curGroup, curBlock int
	var curPart string
	var curSerial uint64
	var curIn Product
	var sceneTarget int
	var led *LEDDimmer      // the LED dimmer channel we are in
	var inLED, ledSync bool // in an LED dimmer product, and its synchronisation flag
	var lastLevel int
	sceneOf := map[int]int{} // scene_link id → resource_scene id

	attr := func(se xml.StartElement, name string) string {
		for _, a := range se.Attr {
			if a.Name.Local == name {
				return a.Value
			}
		}
		return ""
	}

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}

		switch t := tok.(type) {
		case xml.StartElement:
			tag := t.Name.Local
			// Program subtrees are consumed whole (balanced) by a recursive
			// helper, so they bypass the context stack entirely.
			if tag == "program_simple" {
				first := len(p.Resources)
				prog, err := parseProgramSimple(dec, p, curRoom, curProduct)
				if err != nil {
					return nil, err
				}
				for i := range p.Resources[first:] {
					p.Resources[first+i].Group = curGroup
				}
				p.Programs = append(p.Programs, prog)
				continue
			}
			f := frame{}
			switch {
			case tag == "utcs_project":
				p.VisualMajor, _ = strconv.Atoi(attr(t, "version_major"))
				p.VisualMinor, _ = strconv.Atoi(attr(t, "version_minor"))
				p.ID1, p.ID2 = parseHexID(attr(t, "id1")), parseHexID(attr(t, "id2"))
			case tag == "customer_info":
				p.Customer = attr(t, "name")
			case tag == "installer_info":
				p.Installer = attr(t, "name")
			case tag == "group":
				f.setRoom, f.prevRoom, f.prevGroup = true, curRoom, curGroup
				curRoom, curGroup = attr(t, "name"), parseHexID(attr(t, "id"))
			case isProductTag(tag):
				f.setProduct, f.prevProduct = true, curProduct
				f.prevIn, f.first = curIn, len(p.Resources)
				if tag != "functionblock" {
					in := Product{ID: parseHexID(attr(t, "product_identifier")), Icon: parseHexID(attr(t, "icon")), Name: attr(t, "name")}
					if tag == ledChannelTag { // the product is the dimmer around it
						in.Icon, in.Name = curIn.Icon, curIn.Name
					}
					curIn = in
				}
				if tag == "functionblock" {
					f.setBlock, curBlock = true, parseHexID(attr(t, "id"))
				}
				lastLevel = 0
				if tag != ledChannelTag {
					inLED, ledSync = tag == "product_rs485_led_dimmer", false
				}
				if tag == ledChannelTag {
					curProduct += " / " + attr(t, "name")
					led, f.setLED = &LEDDimmer{
						Channel: parseHexID(attr(t, "channel_id")), Sync: ledSync,
						Name: Resource{Room: curRoom, Product: curProduct}.FriendlyName(),
					}, true
				} else if pos := attr(t, "position"); pos != "" {
					curProduct = pos
				} else {
					curProduct = attr(t, "name")
				}
				// RF devices carry a serialnumber their airlink_* children inherit.
				if sn := attr(t, "serialnumber"); sn != "" && !strings.HasPrefix(tag, "product_rs485") {
					f.setSerial, f.prevSerial = true, curSerial
					curSerial = parseHexU64(sn)
					if tag == "product_airlink" {
						p.Airlink = append(p.Airlink, AirlinkDevice{
							Serial:     curSerial,
							Name:       attr(t, "name"),
							Position:   attr(t, "position"),
							Room:       curRoom,
							DeviceType: parseHexID(attr(t, "device_type")),
						})
					}
				}
			case isResourceTag(tag):
				r := newResource(t, curRoom, curProduct, curSerial)
				r.In, r.Group = curIn, curGroup
				r.Block, r.Part = curBlock, curPart
				if led != nil {
					r.Dimmer = led.Channel
				}
				switch {
				case tag == "airlink_dimming":
					lastLevel = r.ID
					if led != nil {
						led.Level = r.ID
					}
				case tag == "light_indication" && lastLevel != 0:
					p.Indications[lastLevel] = r.ID
				case tag == "resource_flag" && inLED:
					ledSync = r.Init == 1
				}
				p.Resources = append(p.Resources, r)
				f.setRes, f.prevRes = true, curRes
				curRes = r.ID
			case curBlock != 0 && (tag == Inputs || tag == Outputs || tag == Settings || tag == Internal):
				f.setPart, curPart = true, tag
			case tag == "scene_link":
				sceneOf[parseHexID(attr(t, "id"))] = curRes
			case tag == "scenes":
				sceneTarget = parseHexID(attr(t, "scene_resource"))
			case tag == "scene_relay" || tag == "scene_dimmer":
				sv := SceneValue{ID: parseHexID(attr(t, "id")), Target: sceneTarget, link: parseHexID(attr(t, "link"))}
				sv.Ramp, _ = strconv.Atoi(attr(t, "ramptime_ms"))
				sv.Delay, _ = strconv.Atoi(attr(t, "delay_ms"))
				if n, err := strconv.Atoi(attr(t, "dimming_value")); err == nil {
					sv.Value = int64(n)
				} else if strings.EqualFold(attr(t, "relay_value"), "on") {
					sv.Value = 1
				}
				p.Scenes = append(p.Scenes, sv)
			case led != nil && strings.HasPrefix(tag, "dimmer_setting_"):
				led.setting(strings.TrimPrefix(tag, "dimmer_setting_"), attr(t, "value"))
			case tag == "link_to_resource" || tag == "link_from_resource":
				p.Links = append(p.Links, Link{
					Kind: tag, ID: parseHexID(attr(t, "id")),
					Target: parseHexID(attr(t, "link")), Owner: curRes,
				})
			}
			stack = append(stack, f)

		case xml.EndElement:
			if len(stack) == 0 {
				continue
			}
			f := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if f.setRoom {
				curRoom, curGroup = f.prevRoom, f.prevGroup
			}
			if f.setProduct {
				if t.Name.Local == "product_dataline" {
					markSensor(p.Resources[f.first:])
				}
				curProduct, curIn = f.prevProduct, f.prevIn
			}
			if f.setBlock {
				curBlock = 0
			}
			if f.setPart {
				curPart = ""
			}
			if f.setRes {
				curRes = f.prevRes
			}
			if f.setSerial {
				curSerial = f.prevSerial
			}
			if f.setLED {
				if led.Channel != 0 {
					p.LEDDimmers = append(p.LEDDimmers, *led)
				}
				led = nil
			}
		}
	}
	for i := range p.Scenes {
		p.Scenes[i].Scene = sceneOf[p.Scenes[i].link]
	}
	return p, nil
}

func (d *LEDDimmer) setting(name, value string) {
	n, _ := strconv.Atoi(value)
	switch name {
	case "minimum_value":
		d.Min = n
	case "maximum_value":
		d.Max = n
	case "fade_rate_up":
		d.FadeUp = n
	case "fade_rate_down":
		d.FadeDown = n
	case "dimming_rate":
		d.Rate = n
	case "load_mode":
		d.LoadMode = strings.ToLower(value)
	}
}

// charsetReader lets the decoder read the project's ISO-8859-1 (latin1) bytes:
// every byte 0x00-0xFF maps to the Unicode code point of the same value.
func charsetReader(charset string, input io.Reader) (io.Reader, error) {
	switch strings.ToLower(charset) {
	case "iso-8859-1", "latin1", "iso8859-1", "windows-1252", "":
		return &latin1Reader{r: input}, nil
	case "utf-8", "utf8", "us-ascii", "ascii":
		return input, nil
	default:
		// Best-effort: treat unknown as latin1 rather than failing.
		return &latin1Reader{r: input}, nil
	}
}

type latin1Reader struct {
	r   io.Reader
	buf [1]byte
	// pending holds the 2nd UTF-8 byte when a latin1 byte >=0x80 expands.
	pending int
	pend    byte
}

func (l *latin1Reader) Read(p []byte) (int, error) {
	n := 0
	for n < len(p) {
		if l.pending > 0 {
			p[n] = l.pend
			l.pending = 0
			n++
			continue
		}
		_, err := l.r.Read(l.buf[:])
		if err != nil {
			if n > 0 {
				return n, nil
			}
			return 0, err
		}
		b := l.buf[0]
		if b < 0x80 {
			p[n] = b
			n++
			continue
		}
		// latin1 0x80-0xFF -> 2-byte UTF-8 (U+0080..U+00FF).
		p[n] = 0xC0 | (b >> 6)
		n++
		l.pend = 0x80 | (b & 0x3F)
		l.pending = 1
	}
	return n, nil
}
