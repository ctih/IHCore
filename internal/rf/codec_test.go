package rf

import "testing"

func eqBytes(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

const testSerial = 0x640111223344

// TestSetOnOffFrame verifies the relay on frame, including DLE-stuffing of the
// addressType byte 0x03 (which equals ETX and must be escaped).
func TestSetOnOffFrame(t *testing.T) {
	got := setOnOffFrame(testSerial, true)
	// STX, op8, DLE 03 (stuffed type), serial[6], 00,00 pad, onoff=01, ETX
	want := []byte{0x02, 0x08, 0x10, 0x03, 0x64, 0x01, 0x11, 0x22, 0x33, 0x44, 0x00, 0x00, 0x01, 0x03}
	if !eqBytes(got, want) {
		t.Fatalf("setOnOff(on):\n got  % x\n want % x", got, want)
	}
	off := setOnOffFrame(testSerial, false)
	if off[len(off)-2] != 0x00 {
		t.Fatalf("setOnOff(off) last value byte = %#x, want 0x00", off[len(off)-2])
	}
}

// TestSetLightLevelFrame verifies the dimmer frame (addressType 1, serial+05 FF).
func TestSetLightLevelFrame(t *testing.T) {
	got := setLightLevelFrame(testSerial, 50)
	want := []byte{0x02, 0x0A, 0x01, 0x64, 0x01, 0x11, 0x22, 0x33, 0x44, 0x05, 0xFF, 0x32, 0x03}
	if !eqBytes(got, want) {
		t.Fatalf("setLightLevel(50):\n got  % x\n want % x", got, want)
	}
	// Clamp above 100.
	hi := setLightLevelFrame(testSerial, 250)
	if hi[len(hi)-2] != 100 {
		t.Fatalf("level clamp: %d, want 100", hi[len(hi)-2])
	}
}

func TestDecodeEvent(t *testing.T) {
	// type 7 ON_OFF_VALUE: serial[6], channel=2, onoff=1, signal, battery
	frame := []byte{RxOnOffValue, 0x64, 0x01, 0x11, 0x22, 0x33, 0x44, 0x02, 0x01, 0x30, 0x01}
	ev, ok := DecodeEvent(frame)
	if !ok {
		t.Fatal("decode failed")
	}
	if ev.Serial != testSerial || ev.Channel != 2 || !ev.On {
		t.Fatalf("decoded %+v (want serial %#x ch 2 on)", ev, uint64(testSerial))
	}
	if ev.Signal != 0x30 || ev.Battery != 1 {
		t.Fatalf("type7 signal/battery = %d/%d, want 48/1", ev.Signal, ev.Battery)
	}

	// low-battery report (battery state 0)
	low := []byte{RxOnOffValue, 0x64, 0x01, 0x11, 0x22, 0x33, 0x44, 0x02, 0x01, 0x22, 0x00}
	if ev, ok := DecodeEvent(low); !ok || ev.Battery != 0 {
		t.Fatalf("low-battery decode: battery=%d ok=%v (want 0)", ev.Battery, ok)
	}

	// type 8 light level carries signal/battery after targetLevel
	llb := []byte{RxLightLevel, 0x64, 0x01, 0x11, 0x22, 0x33, 0x44, 0x01, 0x4B, 0x4B, 0x2A, 0x01}
	if ev, ok := DecodeEvent(llb); !ok || ev.Signal != 0x2A || ev.Battery != 1 {
		t.Fatalf("type8 signal/battery = %d/%d, want 42/1", ev.Signal, ev.Battery)
	}

	// a short frame (no signal/battery) leaves them unknown
	short := []byte{RxOnOffValue, 0x64, 0x01, 0x11, 0x22, 0x33, 0x44, 0x02, 0x01}
	if ev, ok := DecodeEvent(short); !ok || ev.Battery != BatteryUnknown {
		t.Fatalf("short frame battery=%d ok=%v (want unknown)", ev.Battery, ok)
	}

	// type 12 push button, unknown code (0) → not down
	pb := []byte{RxPushButtonEvent, 0x64, 0x01, 0x11, 0x22, 0x33, 0x44, 0x03, 0x00, 0x30, 0x01}
	if ev, ok := DecodeEvent(pb); !ok || ev.Channel != 3 || ev.On {
		t.Fatalf("push-button decode wrong: %+v ok=%v", ev, ok)
	}
	// push-button phase codes: Press(9)/NotShort(10) = down, NotLong(12)/Release(8) = up
	phase := func(code byte) Event {
		ev, ok := DecodeEvent([]byte{RxPushButtonEvent, 0x64, 0x01, 0x11, 0x22, 0x33, 0x44, 0x01, code, 0x30, 0x01})
		if !ok {
			t.Fatalf("push decode failed for code %d", code)
		}
		return ev
	}
	if ev := phase(PushPress); !ev.On || ev.Push != PushPress {
		t.Fatalf("press should be down: %+v", ev)
	}
	if ev := phase(PushNotShort); !ev.On || ev.Push != PushNotShort {
		t.Fatalf("hold (NotShort) should be down: %+v", ev)
	}
	if ev := phase(PushNotLong); !ev.On || ev.Push != PushNotLong {
		t.Fatalf("NotLong (still-held heartbeat) should be down: %+v", ev)
	}
	if ev := phase(PushRelease); ev.On || ev.Push != PushRelease {
		t.Fatalf("release should be up: %+v", ev)
	}

	// light level
	ll := []byte{RxLightLevel, 0x64, 0x01, 0x11, 0x22, 0x33, 0x44, 0x01, 0x4B, 0x4B, 0x30, 0x01}
	if ev, ok := DecodeEvent(ll); !ok || ev.Level != 0x4B || !ev.On {
		t.Fatalf("light-level decode wrong: %+v ok=%v", ev, ok)
	}

	// unrelated / short frames rejected
	if _, ok := DecodeEvent([]byte{RxGatewaySerial, 1, 2}); ok {
		t.Fatal("short/unrelated frame should not decode")
	}
}

func TestConfigFrames(t *testing.T) {
	// opcodes 2/3 collide with STX/ETX and MUST be DLE-stuffed.
	if got, want := enterConfigFrame(), []byte{STX, DLE, OpEnterConfig, ETX}; !eqBytes(got, want) {
		t.Fatalf("enterConfig = % x, want % x", got, want)
	}
	if got, want := exitConfigFrame(), []byte{STX, DLE, OpExitConfig, ETX}; !eqBytes(got, want) {
		t.Fatalf("exitConfig = % x, want % x", got, want)
	}
	// deleteLinks: op5 + serial[6]
	if got, want := deleteLinksFrame(testSerial),
		[]byte{STX, OpDeleteLinks, 0x64, 0x01, 0x11, 0x22, 0x33, 0x44, ETX}; !eqBytes(got, want) {
		t.Fatalf("deleteLinks = % x, want % x", got, want)
	}
	// resetFactory: op28 + addrType1 + serial[6] + 00 00
	if got, want := resetFactoryFrame(testSerial),
		[]byte{STX, OpResetFactory, 0x01, 0x64, 0x01, 0x11, 0x22, 0x33, 0x44, 0x00, 0x00, ETX}; !eqBytes(got, want) {
		t.Fatalf("resetFactory = % x, want % x", got, want)
	}
}

func TestDecodeDetected(t *testing.T) {
	// type 2, 24-byte payload: serial[8] holds the serial in the HIGH 6 bytes
	// (64 01 11 22 33 44) with a 2-byte sub-address in the low bytes — the
	// serial<<16 form — so the decoded control serial is 0x640111223344.
	// appMfr=0x0102, deviceType=0x0304, version=5, misc/ltBase, ch1={1 ch,type 1},
	// then empty channel groups, signal=0x2C, battery=1.
	payload := []byte{
		0x64, 0x01, 0x11, 0x22, 0x33, 0x44, 0x00, 0x00, // serial[8] = serial<<16
		0x01, 0x02, // appMfr
		0x03, 0x04, // deviceType
		0x05,       // version
		0x00,       // misc/ltBase
		0x20, 0x01, // ch1: n=1 (0x20>>5), type=0x001
		0x00, 0x00, // ch2 empty
		0x00, 0x00, // ch3 empty
		0x00, 0x00, // ch4 empty
		0x2C, // signal
		0x01, // battery ok
	}
	frame := append([]byte{RxDeviceDetected}, payload...)
	d, ok := DecodeDetected(frame)
	if !ok {
		t.Fatal("DecodeDetected failed")
	}
	if d.Serial != testSerial {
		t.Fatalf("serial = %#x, want %#x", d.Serial, uint64(testSerial))
	}
	if d.AppMfr != 0x0102 || d.DeviceType != 0x0304 || d.Version != 5 {
		t.Fatalf("appMfr/type/version = %#x/%#x/%d", d.AppMfr, d.DeviceType, d.Version)
	}
	if len(d.Channels) != 1 || d.Channels[0].Count != 1 || d.Channels[0].Type != 1 {
		t.Fatalf("channels = %+v, want one {1,1}", d.Channels)
	}
	if d.Signal != 0x2C || d.Battery != 1 {
		t.Fatalf("signal/battery = %d/%d, want 44/1", d.Signal, d.Battery)
	}

	// wrong size / type rejected
	if _, ok := DecodeDetected(frame[:20]); ok {
		t.Fatal("short detected frame should not decode")
	}
	if _, ok := DecodeDetected(append([]byte{RxOnOffValue}, payload...)); ok {
		t.Fatal("non-detected type should not decode")
	}
}

// TestDimFrames verifies the dim command (addressType 3, serial+00 00) and the
// question for the level, which is what the real gateway was seen to answer.
func TestDimFrames(t *testing.T) {
	want := []byte{0x02, 0x0C, 0x10, 0x03, 0x64, 0x01, 0x11, 0x22, 0x33, 0x44, 0x00, 0x00, 0x09, 0x03}
	if got := dimControlFrame(testSerial, dimUp); !eqBytes(got, want) {
		t.Errorf("up:\n got  % x\n want % x", got, want)
	}
	want = []byte{0x02, 0x0B, 0x64, 0x01, 0x11, 0x22, 0x33, 0x44, 0x01, 0x03}
	if got := getLightLevelFrame(testSerial); !eqBytes(got, want) {
		t.Errorf("get level:\n got  % x\n want % x", got, want)
	}
	ev, ok := DecodeEvent([]byte{RxLightLevel, 0x64, 0x01, 0x11, 0x22, 0x33, 0x44, 1, 12, 60, 45, 1})
	if !ok || ev.Level != 12 || ev.Target != 60 || ev.Signal != 45 || ev.Battery != 1 {
		t.Errorf("%+v %v", ev, ok)
	}
}
