package spi

import "testing"

func eq(a, b []byte) bool {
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

// TestVersionFrame checks the GET_IO_BOARD_SW_VERSION frame that a real board
// answers (and IOBoardTester sends): 02 34 FF 01 01 17 4E.
func TestVersionFrame(t *testing.T) {
	want := []byte{0x02, 0x34, 0xFF, 0x01, 0x01, 0x17, 0x4E}
	if got := VersionFrame(); !eq(got, want) {
		t.Fatalf("version frame:\n got  % x\n want % x", got, want)
	}
}

// TestSetOutputsFrame checks CHANGE_OUTPUTS for a picture with only point 1 on.
func TestSetOutputsFrame(t *testing.T) {
	got := SetOutputsFrame([16]byte{1})
	// 02 34 FF | len=18 cmd=03 setClear=01 bitmap(01, 00x15) | ETB 17 | cksum 63
	want := []byte{0x02, 0x34, 0xFF, 0x12, 0x03, 0x01, 0x01,
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, // 15 more bitmap bytes
		0x17, 0x63}
	if !eq(got, want) {
		t.Fatalf("change-outputs frame:\n got  % x\n want % x", got, want)
	}
}

func TestProlong(t *testing.T) {
	p := Prolong(VersionFrame())
	if len(p) != len(VersionFrame())+50 {
		t.Fatalf("prolong length = %d, want +50", len(p))
	}
}

func TestBitmapRoundTrip(t *testing.T) {
	var b [16]byte
	SetBit(&b, 5, true)
	SetBit(&b, 6, true)
	SetBit(&b, 6, false)
	SetBit(&b, 129, true)
	if !BitSet(b, 5) || BitSet(b, 6) {
		t.Fatal("SetBit/BitSet wrong")
	}
	// point 5 -> index 4 -> byte 0 bit 4 = 0x10
	if b[0] != 0x10 {
		t.Fatalf("byte0 = %#x, want 0x10", b[0])
	}
}

// gwReply builds a coprocessor reply frame: 02 43 FF len payload 17 checksum.
func gwReply(payload []byte) []byte {
	p := []byte{STX, addrGateway, 0xFF, byte(len(payload))}
	p = append(p, payload...)
	p = append(p, ETB)
	p = append(p, checksum(p))
	return p
}

func TestExtractAndParseInputReply(t *testing.T) {
	// Input status reply: ack, subtype 0, 16-byte bitmap with points 5 and 10 ON.
	var bitmap [16]byte
	bitmap[0] = 0x10 // point 5 (idx4)
	bitmap[1] = 0x02 // point 10 (idx9)
	payload := append([]byte{0x40, subInputStatus}, bitmap[:]...)

	// Embed the reply inside a larger full-duplex rx buffer (leading/trailing noise).
	rx := append([]byte{0, 0, 0}, gwReply(payload)...)
	rx = append(rx, 0, 0, 0, 0)

	data, ok := ExtractGatewayReply(rx)
	if !ok {
		t.Fatal("failed to extract gateway reply")
	}
	got, ok := StatusBitmap(data, subInputStatus)
	if !ok {
		t.Fatal("failed to parse input bitmap")
	}
	pts := BitmapPoints(got)
	if len(pts) != 2 || pts[0] != 5 || pts[1] != 10 {
		t.Fatalf("input points = %v, want [5 10]", pts)
	}
}

// TestExtractRejectsBadChecksum ensures a corrupted reply is not accepted.
func TestExtractRejectsBadChecksum(t *testing.T) {
	payload := append([]byte{0x40, subInputStatus}, make([]byte, 16)...)
	reply := gwReply(payload)
	reply[len(reply)-1] ^= 0xFF // corrupt checksum
	if _, ok := ExtractGatewayReply(reply); ok {
		t.Fatal("reply with bad checksum should be rejected")
	}
}
