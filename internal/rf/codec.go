// This file is the pure RF Airlink protocol codec (framing + device addressing +
// event decoding). It has no OS dependencies so it builds and unit-tests on any
// platform; the UART transport that uses it lives in rf_linux.go.
package rf

const (
	STX = 0x02
	ETX = 0x03
	DLE = 0x10

	// TX opcodes (controller -> gateway).
	OpEnterConfig         = 2 // enter pairing/config mode (no payload)
	OpExitConfig          = 3 // exit pairing/config mode (no payload)
	OpAddLink             = 4 // indivAddr[7] + group[2] + sceneLinkIndex
	OpDeleteLinks         = 5 // deleteLinksAndScenes: serial[6]
	OpSetOnOff            = 8
	OpSetLightLevel       = 10
	OpGetLightLevel       = 11 // indivAddr(7); answered with RxLightLevel
	OpDimControl          = 12 // addrType + addr(8) + a dim code
	OpGetGatewaySerial    = 24
	OpResetFactory        = 28 // resetToFactoryDefault: addrType + addr[8]
	OpGetGatewaySWVersion = 32

	// RX frame types (gateway -> controller).
	RxDeviceDetected   = 2 // 24-byte payload, emitted in config mode on button press
	RxDeviceDeleted    = 3
	RxOnOffValue       = 7
	RxLightLevel       = 8
	RxPushButtonEvent  = 12
	RxGatewaySerial    = 152
	RxGatewaySWVersion = 160

	// RxAck is set in the type of the gateway's answer to a command: opcode | RxAck,
	// status (0 = done).
	RxAck = 0x80

	// Points of a dimmer channel besides its light level (driver.Point.Num).
	PointUp   = 1
	PointDown = 2

	// Dim codes, the same a wireless push button sends: a start with a stop right
	// after it is a short press (on or off), a longer one dims until the stop.
	dimDownStop = 0
	dimDown     = 1
	dimDownHold = 2
	dimUpStop   = 8
	dimUp       = 9
	dimUpHold   = 10

	// Address types for setOnOff/setLightLevel/resetToFactoryDefault.
	addrTypeDimmer     = 1 // individual dimmer (dimming resource path)
	addrTypeIndividual = 1 // individual device (reset/factory path)
	addrTypeRelay      = 3 // individual actuator P2P (relay on/off path)

	// BatteryUnknown marks an event/device whose battery state was not decoded.
	BatteryUnknown = -1

	// Push-button phase codes: the byte after the channel in a type-12
	// PUSH_BUTTON_EVENT frame, from the decompiled PollRfModule state machine.
	// A short tap is Press→NotLong; a hold is Press→NotShort→…→Release.
	PushPress    = 9  // button pressed down
	PushNotShort = 10 // held past the short-press threshold (hold / long-press begins)
	PushNotLong  = 12 // released before the long-press threshold (a short press)
	PushRelease  = 8  // button released
)

// encode builds STX · DLE-stuffed(opcode · payload) · ETX. The opcode is stuffed
// along with the payload, exactly as the stock RfDll.transmitCommand does (it
// stuffs from data[0]). This matters for opcodes that collide with the framing
// bytes — enterConfig (2 = STX) and exitConfig (3 = ETX) MUST be escaped, or the
// gateway reads the opcode as a frame boundary and ignores the command.
func encode(opcode byte, payload []byte) []byte {
	out := []byte{STX}
	stuff := func(b byte) {
		if b == STX || b == ETX || b == DLE {
			out = append(out, DLE)
		}
		out = append(out, b)
	}
	stuff(opcode)
	for _, b := range payload {
		stuff(b)
	}
	return append(out, ETX)
}

// serial6 returns the 6-byte big-endian device serial.
func serial6(serial uint64) [6]byte {
	return [6]byte{
		byte(serial >> 40), byte(serial >> 32), byte(serial >> 24),
		byte(serial >> 16), byte(serial >> 8), byte(serial),
	}
}

// relayAddr is the 8-byte address for an individual relay actuator: the serial
// shifted left 16 bits (big-endian serial then two zero bytes), per the
// decompiled SetActuatorP2P.setRelayOnOff (serial<<16, addressType 3).
func relayAddr(serial uint64) []byte {
	s := serial6(serial)
	return []byte{s[0], s[1], s[2], s[3], s[4], s[5], 0, 0}
}

// dimmerAddr is the 8-byte address for an individual dimmer: serial then {0x05,
// 0xFF}, per the decompiled SetDimmingValue.stateEnter (addressType 1).
func dimmerAddr(serial uint64) []byte {
	s := serial6(serial)
	return []byte{s[0], s[1], s[2], s[3], s[4], s[5], 0x05, 0xFF}
}

// setOnOffFrame builds the full wire frame for an individual relay on/off (TX
// opcode 8): addressType(3) · address[8] · onOff.
func setOnOffFrame(serial uint64, on bool) []byte {
	v := byte(0)
	if on {
		v = 1
	}
	payload := append([]byte{addrTypeRelay}, relayAddr(serial)...)
	payload = append(payload, v)
	return encode(OpSetOnOff, payload)
}

// setLightLevelFrame builds the full wire frame for a dimmer level 0..100 (TX
// opcode 10): addressType(1) · address[8] · level.
func setLightLevelFrame(serial uint64, level int) []byte {
	if level < 0 {
		level = 0
	}
	if level > 100 {
		level = 100
	}
	payload := append([]byte{addrTypeDimmer}, dimmerAddr(serial)...)
	payload = append(payload, byte(level))
	return encode(OpSetLightLevel, payload)
}

// dimControlFrame builds a dim command (TX opcode 12): addressType(3) · address(8)
// · dim code, as the decompiled SetDimmerP2P does for a single dimmer.
func dimControlFrame(serial uint64, code byte) []byte {
	payload := append([]byte{addrTypeRelay}, relayAddr(serial)...)
	return encode(OpDimControl, append(payload, code))
}

// getLightLevelFrame asks a dimmer for its level (TX opcode 11): serial · channel 1.
func getLightLevelFrame(serial uint64) []byte {
	s := serial6(serial)
	return encode(OpGetLightLevel, append(s[:], 1))
}

// enterConfigFrame / exitConfigFrame put the gateway in / out of pairing mode
// (TX opcodes 2 / 3, no payload). In config mode a device button-press makes the
// gateway emit a DEVICE_DETECTED (type 2) frame.
func enterConfigFrame() []byte { return encode(OpEnterConfig, nil) }
func exitConfigFrame() []byte  { return encode(OpExitConfig, nil) }

// deleteLinksFrame removes all links/scenes for a device (TX opcode 5):
// individualAddressNonSpecific = the 6-byte serial.
func deleteLinksFrame(serial uint64) []byte {
	s := serial6(serial)
	return encode(OpDeleteLinks, s[:])
}

// resetFactoryFrame factory-resets an individual device (TX opcode 28):
// addressType(1) · address[8] (serial then two zero bytes).
func resetFactoryFrame(serial uint64) []byte {
	payload := append([]byte{addrTypeIndividual}, relayAddr(serial)...)
	return encode(OpResetFactory, payload)
}

// Event is a decoded device event from the gateway (button press, actuator state
// report, dimmer level report).
type Event struct {
	Type    byte   // RxOnOffValue / RxPushButtonEvent / RxLightLevel
	Serial  uint64 // device serial (6 bytes, big-endian)
	Channel int    // 1-based channel
	On      bool   // physical state: true while a button is held down / value is on
	Level   int    // for RxLightLevel
	Target  int    // for RxLightLevel: where the dimmer is going
	Push    int    // push-button phase code (0 = not a push event): PushPress/NotShort/NotLong/Release
	Signal  int    // radio signal strength, or BatteryUnknown if not present
	Battery int    // battery state: 0=low, 1=ok, BatteryUnknown if not present
}

// DecodeEvent parses a received frame ([type, payload...]) into an Event. The
// layouts (payload AFTER the type byte, per RfReceiver) are:
//
//	type 7  ON_OFF_VALUE:      serial[6], channel, onOff, signal, battery
//	type 8  LIGHT_LEVEL:       serial[6], channel, level, targetLevel, signal, battery
//	type 12 PUSH_BUTTON_EVENT: serial[6], channel, event, signal, battery
func DecodeEvent(frame []byte) (Event, bool) {
	if len(frame) < 9 { // type + serial[6] + channel + at least one value
		return Event{}, false
	}
	t := frame[0]
	if t != RxOnOffValue && t != RxLightLevel && t != RxPushButtonEvent {
		return Event{}, false
	}
	s := frame[1:7]
	serial := uint64(s[0])<<40 | uint64(s[1])<<32 | uint64(s[2])<<24 |
		uint64(s[3])<<16 | uint64(s[4])<<8 | uint64(s[5])
	ev := Event{Type: t, Serial: serial, Channel: int(frame[7]),
		Signal: BatteryUnknown, Battery: BatteryUnknown}
	switch t {
	case RxOnOffValue:
		// serial[6], channel, onOff, signal, battery
		ev.On = frame[8] != 0
		if len(frame) >= 11 {
			ev.Signal, ev.Battery = int(frame[9]), int(frame[10])
		}
	case RxPushButtonEvent:
		// serial[6], channel, pushEvent, signal, battery. The pushEvent byte is a
		// phase code (not a boolean). Per the decompiled state machine, Press(9),
		// NotShort(10) and NotLong(12) all call inputStateChanged(true) — the button
		// is DOWN; NotLong repeats every ~2s as a still-held heartbeat during a long
		// hold. Only Release(8) calls inputStateChanged(false) — UP. Treating the
		// byte as a boolean read every edge as "on"; treating NotLong as a release
		// ended a hold at the first ~2s heartbeat.
		ev.Push = int(frame[8])
		ev.On = ev.Push == PushPress || ev.Push == PushNotShort || ev.Push == PushNotLong
		if len(frame) >= 11 {
			ev.Signal, ev.Battery = int(frame[9]), int(frame[10])
		}
	case RxLightLevel:
		// serial[6], channel, level, targetLevel, signal, battery
		ev.Level = int(frame[8])
		ev.Target = ev.Level
		if len(frame) >= 10 {
			ev.Target = int(frame[9])
		}
		ev.On = ev.Level > 0
		if len(frame) >= 12 {
			ev.Signal, ev.Battery = int(frame[10]), int(frame[11])
		}
	}
	return ev, true
}

// Channel describes one channel group of a detected device.
type Channel struct {
	Count int // number of channels in this group
	Type  int // channel type code
}

// DetectedDevice is a wireless device announced by the gateway in config mode
// (RX type 2). Serial is the 6-byte control serial (low 48 bits of the 8-byte
// detected serial, whose top bytes are a leading pad).
type DetectedDevice struct {
	Serial     uint64
	AppMfr     int
	DeviceType int
	Version    int
	Channels   []Channel
	Signal     int
	Battery    int // 0=low, 1=ok
}

// DecodeDetected parses a DEVICE_DETECTED frame ([type=2, 24-byte payload]) per
// the decompiled RfReceiver.deviceDetected layout. Offsets below are into the
// payload (frame[1:]).
//
// The 8-byte serial field holds the device serial in its HIGH 6 bytes with a
// 2-byte sub-address in the low bytes (the on-wire individual-address form,
// serial<<16). The control serial used by SetOnOff/SetLightLevel is therefore
// (raw >> 16) & 0xFFFFFFFFFFFF — matching EnterConfigurationState.deviceDetected
// in the decompiled stack and relayAddr()'s serial<<16.
func DecodeDetected(frame []byte) (DetectedDevice, bool) {
	if len(frame) < 25 || frame[0] != RxDeviceDetected {
		return DetectedDevice{}, false
	}
	p := frame[1:] // 24-byte payload
	var raw uint64
	for i := 0; i < 8; i++ {
		raw = raw<<8 | uint64(p[i])
	}
	d := DetectedDevice{
		Serial:     (raw >> 16) & 0xFFFFFFFFFFFF,
		AppMfr:     int(p[8])<<8 | int(p[9]),
		DeviceType: int(p[10])<<8 | int(p[11]),
		Version:    int(p[12]),
	}
	// Four channel groups at payload bytes 14/15, 16/17, 18/19, 20/21:
	// numChannels = hi>>5, typeOfChannel = (hi&0x1f)<<8 | lo.
	for _, hi := range []int{14, 16, 18, 20} {
		n := int(p[hi]) >> 5
		typ := (int(p[hi])&0x1f)<<8 | int(p[hi+1])
		if n > 0 {
			d.Channels = append(d.Channels, Channel{Count: n, Type: typ})
		}
	}
	d.Signal = int(p[22])
	d.Battery = int(p[23])
	return d, true
}
