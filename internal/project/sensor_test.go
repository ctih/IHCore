package project

import (
	"reflect"
	"strings"
	"testing"

	"ihc-fw/internal/driver"
)

const house = `<?xml version="1.0" encoding="ISO-8859-1"?>
<utcs_project version_major="3"><groups>
 <group id="_0x1" name="First floor">
  <group id="_0x2" name="Hall">
   <product_dataline id="_0x10" product_identifier="_0x2202" name="Lampeudtag" position="Ceiling" icon="_0x86">
    <dataline_output id="_0x11" name="Udgang" address_dataline="_0x9"/></product_dataline>
  </group>
  <product_dataline id="_0x20" product_identifier="_0x2124" name="Sensor" position="Wall" icon="_0x83">
   <resource_temperature id="_0x21" name="Room" inivalue="0"/>
   <resource_temperature id="_0x22" name="Floor" inivalue="0"><link_from_resource id="_0x23" link="_0x99"/></resource_temperature>
   <resource_temperature id="_0x24" name="Room offset" inivalue="-1.5"/>
   <resource_temperature id="_0x25" name="Floor offset" inivalue="0.25"/>
   <resource_input id="_0x26" name="Alarm" inivalue="off"/>
   <dataline_input id="_0x27" name="Line" address_dataline="_0x14"/></product_dataline>
  <product_dataline id="_0x30" product_identifier="_0x2135" name="Sensor" position="Bath" icon="_0x83">
   <dataline_input id="_0x31" name="Line" address_dataline="_0x15"/>
   <resource_humidity_level id="_0x32" name="Humidity" inivalue="45.5"/>
   <resource_temperature id="_0x33" name="Room" inivalue="0"/>
   <resource_temperature id="_0x34" name="Dew point" inivalue="0"/>
   <resource_temperature id="_0x35" name="Offset" inivalue="1"/>
   <resource_input id="_0x36" name="Alarm" inivalue="off"/></product_dataline>
  <product_dataline id="_0x40" product_identifier="_0x2136" name="Sensor" icon="_0x83">
   <dataline_input id="_0x41" name="Line" address_dataline="_0x16"/>
   <resource_light id="_0x42" name="Light" inivalue="300"/>
   <resource_temperature id="_0x43" name="Room" inivalue="0"/>
   <resource_temperature id="_0x44" name="Offset" inivalue="0"/></product_dataline>
  <functionblock id="_0x50" name="Thermostat"><settings>
   <resource_temperature id="_0x51" name="Wanted" inivalue="21.5"/></settings></functionblock>
  <product_airlink id="_0x60" product_identifier="_0x4202" name="Relay" serialnumber="_0x640100000001" icon="_0x86">
   <airlink_relay id="_0x61" name="Udgang" address_channel="_0x1"/></product_airlink>
 </group></groups></utcs_project>`

func TestRoomsProductsSensors(t *testing.T) {
	p, err := Parse(strings.NewReader(house))
	if err != nil {
		t.Fatal(err)
	}
	get := func(id int) Resource {
		r, ok := p.ByID(id)
		if !ok {
			t.Fatalf("no resource %#x", id)
		}
		return *r
	}
	if r := get(0x11); r.Room != "Hall" || r.In != (Product{0x2202, 0x86, "Lampeudtag"}) || r.Product != "Ceiling" {
		t.Errorf("lamp: %+v", r)
	}
	if r := get(0x61); r.Room != "First floor" || !r.Switchable() || r.In.ID != 0x4202 {
		t.Errorf("wireless relay: %+v", r)
	}
	if r := get(0x51); r.In != (Product{}) || r.Init != 2150 || r.Measure != 0 {
		t.Errorf("function block: %+v", r)
	}
	type m struct {
		m         driver.Measure
		addr, off int
	}
	for id, want := range map[int]m{
		0x21: {driver.Temperature, 20, 0x24}, 0x22: {driver.FloorTemperature, 20, 0x25}, 0x24: {}, 0x25: {},
		0x26: {driver.SensorFault, 20, 0}, 0x27: {0, 20, 0},
		0x32: {driver.Humidity, 21, 0}, 0x33: {driver.Temperature, 21, 0x35}, 0x34: {driver.DewPoint, 21, 0}, 0x35: {},
		0x42: {driver.Illuminance, 22, 0}, 0x43: {driver.Temperature, 22, 0x44},
	} {
		if r := get(id); (m{r.Measure, r.Addr, r.Offset}) != want {
			t.Errorf("%#x: %+v, want %+v", id, m{r.Measure, r.Addr, r.Offset}, want)
		}
	}
	if a, b, c := get(0x24).Init, get(0x32).Init, get(0x42).Init; a != -150 || b != 4550 || c != 300 {
		t.Errorf("start values %d %d %d", a, b, c)
	}
	if got, want := p.Sensors(), []driver.Sensor{{Num: 20, Floor: true}, {Num: 21, Humidity: true}, {Num: 22, Light: true}}; !reflect.DeepEqual(got, want) {
		t.Errorf("sensors %+v, want %+v", got, want)
	}
}
