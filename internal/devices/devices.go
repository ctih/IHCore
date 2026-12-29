// Package devices tells what the outputs, inputs and sensors of a project are in a
// home: a lamp, an outlet, a door contact. The project only knows products and
// wiring, so this is worked out from the type of the product and, where the type
// says nothing, from the names people gave. Everything that shows the house to
// another system (Home Assistant today) takes it from here.
package devices

import (
	"strings"
	"unicode"

	"ihc-fw/internal/driver"
	"ihc-fw/internal/project"
)

// Type is the kind of a device.
type Type int

const (
	Light   Type = iota + 1 // on/off, or 0..100 if Dimmable
	Outlet                  // a socket
	Switch                  // any other output
	Contact                 // an input or a fault, on or off
	Sensor                  // a number
)

// Classes of a Contact and a Sensor. They are the names Home Assistant uses.
const (
	Motion      = "motion"
	Door        = "door"
	Window      = "window"
	Opening     = "opening"
	Smoke       = "smoke"
	Moisture    = "moisture"
	Problem     = "problem"
	Temperature = "temperature"
	Humidity    = "humidity"
	Illuminance = "illuminance"
)

// Fan is the class of a Switch that runs a fan.
const Fan = "fan"

// Device is what a resource is.
type Device struct {
	Type     Type
	Class    string // "" = nothing special, such as a push button
	Dimmable bool
	// Inverted: the resource is on while there is nothing to report. A magnet
	// contact is closed, and so on, as long as the door is.
	Inverted bool
}

// Controllable reports whether the device can be switched.
func (d Device) Controllable() bool { return d.Type != 0 && d.Type <= Switch }

// Usual reports whether another system gets the device unless the user decides
// otherwise: lamps, outlets and fans. A house has many more buttons and contacts.
func (d Device) Usual() bool { return d.Type == Light || d.Type == Outlet || d.Class == Fan }

// Pictures of products in IHC Visual.
const (
	iconSensor = 0x83
	iconPanel  = 0x85 // push buttons, and the lamps in them
	iconLight  = 0x86
	iconOutlet = 0x88
)

// Product types whose picture is not enough, or not certain.
const (
	outlet          = 0x2201
	lightOutlet     = 0x2202
	magnetContact   = 0x2109
	smokeDetector   = 0x210a
	waterSensor     = 0x210c
	motionSensor    = 0x210e
	motionAlarm     = 0x210f
	ventilator      = 0x220c
	radioOutlet     = 0x4201
	radioLight      = 0x4202
	radioMobile     = 0x4204 // plugs into a socket
	radioCombiLight = 0x4403 // a relay with 2 buttons
	radioCombi4     = 0x4404 // with 4
)

// Of returns what a resource is, or ok=false if it is nothing a home would know: a
// variable of a function block, the line of a sensor, an internal state.
func Of(r project.Resource) (d Device, ok bool) {
	switch {
	case r.Measure != driver.NoMeasure && r.Addr > 0:
		return measure(r.Measure)
	case r.Dimmable():
		return Device{Type: Light, Dimmable: true}, true
	case r.Switchable():
		d.Type = output(r)
		if d.Type == Switch && fan(r) {
			d.Class = Fan
		}
		return d, true
	case r.Physical() && strings.Contains(r.Kind, "input") && !r.In.Sensor():
		return input(r), true
	}
	return Device{}, false
}

// OfBlock returns what a variable of a function block is to another system: something to
// switch, or a state to look at. An input can be switched, unless something else drives it.
// ok=false if it is of no use there: a timer, a scene, a setting.
func OfBlock(r project.Resource, driven bool) (d Device, ok bool) {
	if r.Block == 0 {
		return Device{}, false
	}
	switch {
	case r.Kind == "resource_flag", r.Kind == "resource_input" && r.Part == project.Inputs:
		if !driven {
			return Device{Type: Switch}, true
		}
		return Device{Type: Contact}, true
	case r.Part != project.Outputs:
		return Device{}, false
	}
	switch r.Kind {
	case "resource_output":
		return Device{Type: Contact}, true
	case "resource_temperature":
		return Device{Type: Sensor, Class: Temperature}, true
	case "resource_humidity_level":
		return Device{Type: Sensor, Class: Humidity}, true
	case "resource_light":
		return Device{Type: Sensor, Class: Illuminance}, true
	}
	return Device{}, false
}

func measure(m driver.Measure) (Device, bool) {
	switch m {
	case driver.SensorFault:
		return Device{Type: Contact, Class: Problem}, true
	case driver.Humidity:
		return Device{Type: Sensor, Class: Humidity}, true
	case driver.Illuminance:
		return Device{Type: Sensor, Class: Illuminance}, true
	}
	return Device{Type: Sensor, Class: Temperature}, true
}

func output(r project.Resource) Type {
	switch r.In.ID {
	case outlet, radioOutlet, radioMobile:
		return Outlet
	case lightOutlet, radioLight, radioCombiLight, radioCombi4:
		return Light
	case ventilator:
		return Switch
	}
	switch r.In.Icon {
	case iconLight:
		if has(r.Name, "touch") { // the button of a wired dimmer, not its lamp
			return Switch
		}
		return Light
	case iconOutlet:
		return Outlet
	case iconPanel: // the lamp in a button or an alarm panel lights no room
		return Switch
	}
	if lamp(r.Product) || lamp(r.Name) {
		return Light
	}
	return Switch
}

// fan reports whether a switch runs a fan, by its product or, for a relay, by its name.
func fan(r project.Resource) bool {
	if r.In.ID == ventilator {
		return true
	}
	if r.In.Icon == iconPanel || r.In.Icon == iconLight {
		return false
	}
	name := r.Product + " " + r.Name
	for _, w := range words(name) {
		if w == "fan" || w == "fans" {
			return true
		}
	}
	return has(name, "ventilator", "ventilation", "emhætte", "udsugning", "blæser", "fläkt", "vifte")
}

func input(r project.Resource) Device {
	d := Device{Type: Contact}
	switch r.In.ID {
	case magnetContact:
		d.Class, d.Inverted = opening(r.Product), true
	case smokeDetector:
		d.Class = Smoke
	case waterSensor:
		d.Class = Moisture
	case motionSensor, motionAlarm:
		if !has(r.Name, "skumring", "dusk") { // some report that it is dark too
			d.Class = Motion
		}
	default:
		if r.In.Icon == iconSensor {
			d.Class = byName(r.In.Name + " " + r.Product + " " + r.Name)
		}
	}
	return d
}

func opening(name string) string {
	door, window := has(name, "dør", "door", "dörr"), has(name, "vindue", "window", "fönster", "vindu")
	switch {
	case door && !window:
		return Door
	case window && !door:
		return Window
	}
	return Opening
}

// byName is for sensors of a type we do not know. Contacts are left out: whether
// they are on when open or when closed cannot be told from the name.
func byName(name string) string {
	switch {
	case has(name, "røg", "smoke", "rök", "brand"):
		return Smoke
	case has(name, "vandsensor", "vandføler", "lækage", "leak", "läckage"):
		return Moisture
	case has(name, "pir", "bevægelse", "motion", "rörelse", "tilstedeværelse"):
		return Motion
	}
	return ""
}

// lamp reports whether a name is that of a lamp: "Udelys", "Loftlampe", "Spot".
func lamp(name string) bool {
	for _, w := range words(name) {
		if strings.HasSuffix(w, "lys") || strings.HasPrefix(w, "lyse") || strings.HasPrefix(w, "spot") ||
			strings.Contains(w, "lampe") || strings.Contains(w, "lampa") || strings.Contains(w, "belysning") ||
			strings.HasPrefix(w, "lamp") || strings.HasSuffix(w, "lamp") ||
			strings.HasSuffix(w, "ljus") || strings.HasSuffix(w, "light") || strings.HasSuffix(w, "lights") {
			return true
		}
	}
	return false
}

// has reports whether a word of the name is, starts or ends with one of these.
func has(name string, these ...string) bool {
	for _, w := range words(name) {
		for _, t := range these {
			if strings.HasPrefix(w, t) || strings.HasSuffix(w, t) {
				return true
			}
		}
	}
	return false
}

func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) })
}
