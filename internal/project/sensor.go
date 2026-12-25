package project

import (
	"strings"

	"ihc-fw/internal/driver"
)

// The wired sensors that report over the I/O board, by product identifier. The
// older ones (0x2116 to 0x2118) send the temperature as the length of pulses on
// their input and are not read.
const (
	tempFloorSet  = 0x2122 // with a display: room, floor, set temperature
	tempSet       = 0x2123 // the same without a floor sensor
	tempFloor     = 0x2124 // room, floor
	tempFloorLog  = 0x2125
	tempHumid     = 0x2135 // room, humidity
	tempLight     = 0x2136 // room, light
	tempHumidLog  = 0x2138
	tempLightLog  = 0x2139
	humidityLevel = "resource_humidity_level"
	temperature   = "resource_temperature"
)

// WithHumidity reports whether a sensor product measures humidity.
func (p Product) WithHumidity() bool { return p.ID == tempHumid || p.ID == tempHumidLog }

// WithLight reports whether a sensor product measures light.
func (p Product) WithLight() bool { return p.ID == tempLight || p.ID == tempLightLog }

// Sensor reports whether the product is a wired sensor that the I/O board reads: its
// input is a data line and no contact.
func (p Product) Sensor() bool {
	switch p.ID {
	case tempFloorSet, tempSet, tempFloor, tempFloorLog:
		return true
	}
	return p.WithHumidity() || p.WithLight()
}

// markSensor finds out what the resources of a wired product measure. The project
// does not say it: their order does, the same way the stock software reads it.
func markSensor(rs []Resource) {
	if len(rs) == 0 || !rs[0].In.Sensor() {
		return
	}
	in, addr := rs[0].In, 0
	for _, r := range rs {
		if r.Kind == "dataline_input" {
			addr = r.Addr
		}
	}
	var order []driver.Measure // of the temperatures; NoMeasure = an offset
	switch {
	case in.ID == tempFloorSet:
		order = []driver.Measure{driver.Temperature, driver.FloorTemperature, driver.SetTemperature}
	case in.ID == tempSet:
		order = []driver.Measure{driver.Temperature, driver.SetTemperature}
	case in.WithHumidity():
		order = []driver.Measure{driver.Temperature, driver.DewPoint, driver.NoMeasure}
	case in.WithLight():
		order = []driver.Measure{driver.Temperature, driver.NoMeasure}
	default:
		order = []driver.Measure{driver.Temperature, driver.FloorTemperature, driver.NoMeasure, driver.NoMeasure}
	}
	var measured, offsets []int
	n, fault := 0, false
	for i := range rs {
		r := &rs[i]
		switch {
		case r.Kind == temperature && n < len(order):
			if r.Measure = order[n]; r.Measure == driver.NoMeasure {
				offsets = append(offsets, r.ID)
			} else {
				measured = append(measured, i)
			}
			n++
		case r.Kind == humidityLevel:
			r.Measure = driver.Humidity
		case r.Kind == "resource_light":
			r.Measure = driver.Illuminance
		case !fault && (r.Kind == "resource_input" || strings.HasPrefix(r.Kind, "resource_flag")):
			r.Measure, fault = driver.SensorFault, true
		}
		if r.Measure != driver.NoMeasure {
			r.Addr = addr
		}
	}
	for i, id := range offsets { // the first is for the room, the second for the floor
		if i < len(measured) {
			rs[measured[i]].Offset = id
		}
	}
}

// Sensors returns the wired sensors that the I/O board has to read.
func (p *Project) Sensors() []driver.Sensor {
	linked := map[int]bool{}
	for _, l := range p.Links {
		if l.Kind == "link_from_resource" {
			linked[l.Owner] = true
		}
	}
	var out []driver.Sensor
	at := map[int]int{}
	for _, r := range p.Resources {
		if r.Measure == driver.NoMeasure || r.Addr == 0 {
			continue
		}
		i, ok := at[r.Addr]
		if !ok {
			i = len(out)
			at[r.Addr] = i
			out = append(out, driver.Sensor{Num: r.Addr, Humidity: r.In.WithHumidity(), Light: r.In.WithLight()})
		}
		if r.Measure == driver.FloorTemperature && linked[r.ID] {
			out[i].Floor = true
		}
	}
	return out
}
