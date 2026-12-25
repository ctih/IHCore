package spi

import (
	"encoding/hex"
	"reflect"
	"testing"
	"time"

	"ihc-fw/internal/driver"
)

func TestSensorFrames(t *testing.T) {
	if got := hex.EncodeToString(ReadSensorFrame(21)); got != "0234ff020914176b" {
		t.Error(got)
	}
	var b [16]byte
	SetBit(&b, 20, true)
	if f := SetSensorsFrame(b); f[3] != 17 || f[4] != 8 || f[7] != 8 {
		t.Errorf("% x", f)
	}
	ok := []byte{0x49, 5, 6, 19, 0x0D, 0x72, 0x3A, 0x0C, 0x00}
	if d, good := SensorData(ok, 20); !good || len(d) != 5 {
		t.Errorf("% x", d)
	}
	for name, bad := range map[string][]byte{
		"another sensor": {0x49, 5, 6, 18, 1, 2, 3, 4, 5}, "cut off": {0x49, 5, 6, 19, 1, 2},
		"another answer": {0x45, 0, 6, 19, 1, 2, 3, 4, 5}, "odd length": {0x49, 5, 4, 19, 1, 2, 3}, "empty": {},
	} {
		if _, good := SensorData(bad, 20); good {
			t.Error(name)
		}
	}
	// the inputs are found behind news about sensors and faults
	p := append([]byte{0x45, 5, 3, 1, 9, 9, 6, 17}, make([]byte, 16)...)
	p = append(append(p, 0, 0x81), make([]byte, 15)...)
	if in, found := StatusBitmap(p, subInputStatus); !found || !reflect.DeepEqual(BitmapPoints(in), []int{1, 8}) {
		t.Errorf("%v %v", BitmapPoints(in), found)
	}
}

func TestDecodeSensor(t *testing.T) {
	type m = map[driver.Measure]int
	for name, c := range map[string]struct {
		s     driver.Sensor
		d     []byte
		want  m
		fault bool
	}{
		"short":          {driver.Sensor{}, []byte{0x0D, 0x70}, m{driver.Temperature: 2150}, false},
		"below zero":     {driver.Sensor{}, []byte{0x80, 0x50}, m{driver.Temperature: -50}, false},
		"with floor":     {driver.Sensor{Floor: true}, []byte{0x0D, 0x70, 0xD2, 0x10, 0x40}, m{driver.Temperature: 2150, driver.SetTemperature: 2100, driver.FloorTemperature: 2600}, false},
		"floor broken":   {driver.Sensor{Floor: true}, []byte{0x0D, 0x70, 0xD2, 0x10, 0x48}, m{driver.Temperature: 2150, driver.SetTemperature: 2100}, true},
		"floor not used": {driver.Sensor{}, []byte{0x0D, 0x70, 0xD2, 0x10, 0x48}, m{driver.Temperature: 2150, driver.SetTemperature: 2100}, false},
		"humidity":       {driver.Sensor{Humidity: true}, []byte{0x0D, 0x71, 0xC7, 0x06, 0x40}, m{driver.Temperature: 2150, driver.Humidity: 4550, driver.DewPoint: 1000}, false},
		"light":          {driver.Sensor{Light: true}, []byte{0x0D, 0x70, 0x0A, 0x01, 0x30}, m{driver.Temperature: 2150, driver.Illuminance: 339}, false},
		"silent":         {driver.Sensor{Light: true}, []byte{0xFF, 0xFF, 0xFF, 0xFF, 0xF4}, m{}, true},
	} {
		c.s.Num = 7
		got, fault := m{}, false
		for _, ev := range decodeSensor(c.s, c.d) {
			if ev.Point.Num != 7 || ev.Point.Bus != driver.Wired {
				t.Errorf("%s: %+v", name, ev)
			}
			if ev.Point.Measure == driver.SensorFault {
				fault = ev.On
			} else {
				got[ev.Point.Measure] = ev.Level
			}
		}
		if !reflect.DeepEqual(got, c.want) || fault != c.fault {
			t.Errorf("%s: %v %v, want %v %v", name, got, fault, c.want, c.fault)
		}
	}
}

func TestReadSensors(t *testing.T) {
	f := &fakeBoard{data: map[int][]byte{20: {0, 0}, 21: {0x0E, 0x70}}}
	a := newTest(f)
	a.SetSensors([]driver.Sensor{{Num: 20}, {Num: 22}, {Num: 21}})
	a.step()
	drain(a)
	if !reflect.DeepEqual(BitmapPoints(f.sensors), []int{20, 21, 22}) {
		t.Fatalf("board knows %v", BitmapPoints(f.sensors))
	}
	round := func() (evs []driver.InputEvent) {
		for range a.sens.list {
			a.sens.due = time.Time{}
			a.step()
		}
		return drain(a)
	}
	for _, ev := range round() {
		if ev.Point.Num == 20 {
			t.Errorf("nothing measured yet, but %+v", ev)
		}
	}
	a.sens.warm = time.Time{}
	if evs := round(); len(evs) != 2 || evs[1].Point.Num != 20 || evs[1].Level != 0 {
		t.Errorf("zero degrees: %+v", evs)
	}
	if evs := round(); len(evs) != 0 {
		t.Errorf("nothing new, but %+v", evs)
	}
	f.data[21] = []byte{0x0F, 0x00}
	if evs := round(); len(evs) != 1 || evs[0].Level != 2400 || evs[0].Point.Num != 21 {
		t.Errorf("%+v", evs)
	}
	if a.silent != 0 || a.lost {
		t.Error("a sensor that is not there counts against the board")
	}
	// after a reset the board has forgotten them
	f.silent = true
	for i := 0; i < silentMax; i++ {
		a.step()
	}
	f.silent, f.sensors = false, [16]byte{}
	if round(); len(BitmapPoints(f.sensors)) != 3 {
		t.Error("not told again after the reset")
	}
	// it asks one sensor a second
	a.sens.due = time.Now().Add(time.Hour)
	f.data[20] = []byte{0x01, 0x00}
	if a.step(); len(drain(a)) != 0 {
		t.Error("read too early")
	}
}
