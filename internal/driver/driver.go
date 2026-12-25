// Package driver defines the hardware-agnostic seam between the logic engine and
// the physical I/O buses. The engine thinks in logical resources; a driver thinks
// in physical points. The runtime binding (internal/runtime) maps one to the
// other: engine output changes become driver.SetOutput/SetLevel calls, and driver
// InputEvents become engine value requests.
//
// Three buses exist: wired (the SPI dataline coprocessor — 1-based point numbers
// 1..128), Airlink (the RF gateway — a 48-bit device serial + a 1-based
// channel) and Rs485 (LED dimmers, by channel id). See memory ihc-wired-spi and
// ihc-rf-protocol.
package driver

// Bus identifies which hardware bus a point lives on.
type Bus int

const (
	Wired   Bus = iota // SPI dataline coprocessor
	Airlink            // RF gateway
	Rs485              // LED dimmers
)

// Measure is what a wired sensor measures. One sensor on one input reports several.
type Measure int

const (
	NoMeasure        Measure = iota
	Temperature              // of the room, 1/100 °C
	FloorTemperature         // 1/100 °C
	SetTemperature           // chosen on the sensor, 1/100 °C
	DewPoint                 // 1/100 °C
	Humidity                 // 1/100 %
	Illuminance              // lux
	SensorFault              // on/off: the sensor does not answer or is broken
)

// Sensor is a wired sensor that the I/O board reads.
type Sensor struct {
	Num             int // its input
	Humidity, Light bool
	Floor           bool // the project uses the floor temperature
}

// Point is a physical I/O point. For Wired, only Num is set, and Measure for a sensor. For Airlink, Serial
// and Channel are set, and Num if it is not the channel itself but one of the
// points that dim it; for Rs485, Channel (the channel id) and Num. Dimming marks an analog (light-level) point vs on/off.
type Point struct {
	Bus     Bus
	Num     int    // wired point number (1..128); Rs485: which point of the channel (0 = light level)
	Serial  uint64 // RF device serial, Bus==Airlink
	Channel int    // RF channel (1-based); Rs485: channel id 0x80..0xBF
	Output  bool   // true = actuator (engine drives it), false = sensor/button (drives engine)
	Dimming bool   // true = light-level 0..100, false = on/off
	Measure Measure
}

// Key is the comparable identity of a point, used to match an incoming input
// event back to its resource. Direction is deliberately excluded: inputs and
// outputs are tracked in separate maps.
type Key struct {
	Bus     Bus
	Num     int
	Serial  uint64
	Channel int
	Measure Measure
}

// Key returns the point's matching key.
func (p Point) Key() Key {
	return Key{Bus: p.Bus, Num: p.Num, Serial: p.Serial, Channel: p.Channel, Measure: p.Measure}
}

// Push-button phase codes carried in InputEvent.Push (0 = not a push-button
// event). Press/Hold/Repeat all mean the button is physically DOWN; only Up means
// released (per the decompiled RF state machine's inputStateChanged calls).
const (
	PushPress  = 9  // pressed down
	PushHold   = 10 // held past the short-press threshold (NotShort)
	PushRepeat = 12 // still-held heartbeat, repeats ~every 2s during a hold (NotLong)
	PushUp     = 8  // released
)

// InputEvent is a hardware input change (a button press, a sensor edge, an
// actuator state report) delivered toward the engine.
type InputEvent struct {
	Point Point
	On    bool
	// Init marks a state found at first contact, not a change: it becomes the
	// starting value and must not run programs. Point.Output may be set.
	Init bool
	// Ready marks the end of the Init events of the wired bus; Point is empty.
	Ready bool
	Level int // 0..100 for dimming points; the value of a Measure
	// Push is the wireless push-button phase (0 = not a push-button event):
	// 9=press(down), 10=hold, 12=short-release(up), 8=release(up). On already
	// reflects the physical down/up state; Push lets consumers tell the phases apart.
	Push int
	// Signal and Battery are radio-only telemetry carried by Airlink events
	// (-1 when unknown or wired). Battery: 0=low, 1=ok.
	Signal  int
	Battery int
}

// DetectedDevice is a wireless device announced during pairing, in bus-neutral
// form so consumers (the app registry, the web UI) need not import the rf package.
type DetectedDevice struct {
	Serial     uint64 // 48-bit control serial
	DeviceType int
	Version    int
	Channels   int // total channel count
	Signal     int
	Battery    int // 0=low, 1=ok
}

// OutputDriver applies engine output changes to hardware.
type OutputDriver interface {
	// SetOutput drives an on/off actuator point.
	SetOutput(p Point, on bool) error
	// SetLevel drives a dimming point to 0..100 percent.
	SetLevel(p Point, level int) error
}

// InputSource delivers hardware input events. Implementations typically run a
// read loop on a UART/SPI and send events on this channel; the runtime binding
// serializes them into the engine.
type InputSource interface {
	Inputs() <-chan InputEvent
	Close() error
}
