package spi

import (
	"bytes"
	"log"
	"time"

	"ihc-fw/internal/driver"
)

// Wired sensors for temperature, humidity and light. The board talks to them once it
// knows on which inputs they are, and answers with what they measured last.
// Transcribed from the decompiled UpdateDatalineSensor.

// sensorGap is the time between two reads, each of another sensor.
const sensorGap = time.Second

// sensorWarmUp is how long a sensor may answer only zeros because the board has not
// heard from it yet: measured 4.5 s until it calls a missing one silent. After that
// zeros are a measurement.
const sensorWarmUp = 30 * time.Second

type sensors struct {
	list []driver.Sensor
	told bool      // the board knows the inputs
	warm time.Time // zeros count from here on
	next int
	due  time.Time
	last map[driver.Point]driver.InputEvent
	bad  map[int]bool // no usable answer about this input, reported
}

// SetSensors sets the sensors to read. Call it before Run.
func (a *Adapter) SetSensors(list []driver.Sensor) {
	a.sens = sensors{list: list, last: map[driver.Point]driver.InputEvent{}, bad: map[int]bool{}}
}

// readSensor reads the next sensor when it is time. It returns false when the
// adapter was closed.
func (a *Adapter) readSensor(now time.Time) bool {
	s := &a.sens
	if len(s.list) == 0 || now.Before(s.due) {
		return true
	}
	s.due = now.Add(sensorGap)
	if !s.told {
		var points [16]byte
		for _, x := range s.list {
			SetBit(&points, x.Num, true)
		}
		if err := a.dev.SetSensors(points); err != nil {
			return true
		}
		s.told, s.warm = true, now.Add(sensorWarmUp)
		log.Printf("wired I/O: %d sensors", len(s.list))
	}
	x := s.list[s.next]
	s.next = (s.next + 1) % len(s.list)
	data, err := a.dev.ReadSensor(x.Num)
	if err != nil {
		if !s.bad[x.Num] {
			s.bad[x.Num] = true
			log.Printf("wired I/O: sensor on input %d: %v", x.Num, err)
		}
		return true
	}
	delete(s.bad, x.Num)
	if now.Before(s.warm) && bytes.Count(data, []byte{0}) == len(data) {
		return true
	}
	for _, ev := range decodeSensor(x, data) {
		if was, ok := s.last[ev.Point]; ok && was == ev {
			continue
		}
		s.last[ev.Point] = ev
		if !a.send(ev) {
			return false
		}
	}
	return true
}

// decodeSensor reads the 2 or 5 bytes of a sensor: up to three numbers of 12 bits
// (a sign and tenths) and, at the end, two flags for faults.
func decodeSensor(s driver.Sensor, d []byte) []driver.InputEvent {
	point := func(m driver.Measure) driver.Point {
		return driver.Point{Bus: driver.Wired, Num: s.Num, Measure: m}
	}
	flags := d[len(d)-1]
	silent, broken := flags&4 != 0, flags&8 != 0
	fault := silent || broken && (s.Humidity || s.Light || s.Floor)
	evs := []driver.InputEvent{{Point: point(driver.SensorFault), On: fault}}
	if silent { // the numbers mean nothing
		return evs
	}
	add := func(m driver.Measure, v int) { evs = append(evs, driver.InputEvent{Point: point(m), Level: v}) }
	add(driver.Temperature, hundredths(int(d[0])<<4|int(d[1])>>4))
	if len(d) < 5 {
		return evs
	}
	second, third := int(d[1])&0xF<<8|int(d[2]), int(d[3])<<4|int(d[4])>>4
	switch {
	case s.Humidity:
		add(driver.Humidity, hundredths(second))
		add(driver.DewPoint, hundredths(third))
	case s.Light: // 17 bits
		add(driver.Illuminance, second<<5|third&0x1F)
	default:
		add(driver.SetTemperature, hundredths(second))
		if !broken {
			add(driver.FloorTemperature, hundredths(third))
		}
	}
	return evs
}

// hundredths converts a number of 12 bits: the sign and tenths.
func hundredths(v int) int {
	if v&0x800 != 0 {
		return -(v & 0x7FF) * 10
	}
	return v * 10
}
