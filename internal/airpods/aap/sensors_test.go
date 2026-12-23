package aap

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"testing"
)

func sensorReport(seq, service uint64, p []byte) []byte {
	return sensorReportWithType(seq, 3, service, p)
}

func sensorReportWithType(seq, kind, service uint64, p []byte) []byte {
	cmd := append(protoVarint(1, service), protoBytes(3, p)...)
	body := append(protoVarint(1, seq), protoVarint(2, kind)...)
	return headFrame(append(body, protoBytes(7, cmd)...))
}

func TestPro3MotionResponse(t *testing.T) {
	p := make([]byte, 58)
	p[0] = 1
	binary.LittleEndian.PutUint64(p[1:], 8_123_456_789_012)
	p[26], p[27], p[38] = 0xd3, 0xff, 27
	for _, seq := range []uint64{17, 129, 16385} {
		ev, err := Parse(sensorReportWithType(seq, 1, 16, p))
		if err != nil || ev == nil || ev.Head == nil {
			t.Fatalf("missing motion for sequence %d: %+v %v", seq, ev, err)
		}
		rate, ok := ev.Head.YawRate()
		if !ok || rate != -45 || ev.Head.Sequence != seq || ev.Head.SensorNS != 8_123_456_789_012 || ev.Head.Axes[0] != 27 {
			t.Fatalf("wrong sample %+v", ev.Head)
		}
	}
	heart := make([]byte, 18)
	heart[1], heart[15] = 82, 16
	for _, pkt := range [][]byte{
		headFrame([]byte{8, 17, 16, 1, 74, 2, 8, 16}), // status on the same session
		sensorReportWithType(17, 2, 16, p),
		sensorReportWithType(17, 1, 16, p[:57]),
		sensorReportWithType(17, 1, 19, heart),
		sensorReportWithType(17, 1, 20, heart),
	} {
		if ev, _ := Parse(pkt); ev != nil && (ev.Head != nil || ev.Heart != nil) {
			t.Fatalf("accepted non-motion response %x", pkt)
		}
	}
}

func TestMotionDoesNotShiftWhenSequenceGrows(t *testing.T) {
	p := make([]byte, 58)
	p[26], p[27], p[38] = 0xd3, 0xff, 27
	for _, seq := range []uint64{0, 127, 128, 16384, 1 << 25} {
		ev, err := Parse(sensorReport(seq, 16, p))
		if err != nil || ev == nil || ev.Head == nil {
			t.Fatalf("seq=%d: %+v %v", seq, ev, err)
		}
		rate, ok := ev.Head.YawRate()
		if !ok || rate != -45 || ev.Head.Axes[0] != 27 || ev.Head.Sequence != seq {
			t.Errorf("seq=%d, %+v rate=%d", seq, ev.Head, rate)
		}
	}
	// A descriptor can be larger than an entire motion report.
	descriptor := append(protoVarint(1, 20), protoBytes(2, make([]byte, 918))...)
	ev, err := Parse(headFrame(protoBytes(5, descriptor)))
	if err != nil || ev == nil || ev.HeartService != 20 || ev.Head != nil || ev.Heart != nil {
		t.Fatalf("descriptor as data: %+v %v", ev, err)
	}
}

func TestHeartRateRequests(t *testing.T) {
	for _, tc := range []struct {
		service byte
		enabled bool
		hex     string
	}{
		{19, true, "04000400170000001000100008e346420b081310021a050140420f00"},
		{19, false, "04000400170000001000100008ed46420b081310021a050100000000"},
		{20, true, "04000400170000001000100008e346420b085410021a050140420f00"},
	} {
		got, err := heartRateFrame(tc.service, tc.enabled)
		if err != nil || hex.EncodeToString(got) != tc.hex {
			t.Fatalf("frame=%x, %v", got, err)
		}
	}
	if _, err := heartRateFrame(16, true); err == nil {
		t.Fatal("attempted motion request")
	}
}

func TestHeartRateIsStrictlyTyped(t *testing.T) {
	p := make([]byte, 18)
	p[1], p[2], p[3], p[15] = 87, 210, 122, 0x10
	for _, id := range []uint64{19, 20} {
		packet := sensorReport(1, id, p)
		ev, err := Parse(packet)
		if err != nil || ev == nil || ev.Heart == nil || ev.Heart.BPM != 87 || ev.Heart.Counter != 122 || ev.Heart.Confidence != 210 || ev.Head != nil {
			t.Fatalf("id=%d %+v %v", id, ev, err)
		}
		for i := range packet {
			if ev, _ := Parse(packet[:i]); ev != nil && ev.Heart != nil {
				t.Errorf("accepted truncated %d", i)
			}
		}
	}
	invalid := [][]byte{
		sensorReport(1, 16, p), sensorReport(1, 19, p[:17]),
		sensorReport(1, 19, append(bytes.Clone(p), 0)),
		headFrame([]byte{0x08, 0x80}), headFrame([]byte{0x4a, 2, 8, 19}),
	}
	for _, i := range []int{6, 10, 15, 19, 38, 39} {
		pkt := sensorReport(1, 19, p)
		pkt[i] ^= 0xff
		invalid = append(invalid, pkt)
	}
	for _, pkt := range invalid {
		if ev, _ := Parse(pkt); ev != nil && (ev.Heart != nil || ev.Head != nil) {
			t.Fatalf("accepted invalid %x", pkt)
		}
	}
}

func FuzzSensorEnvelope(f *testing.F) {
	f.Add([]byte{8, 1, 16, 3})
	f.Add([]byte{0x3a, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 1})
	f.Fuzz(func(t *testing.T, body []byte) {
		if len(body) > 2048 {
			return
		}
		ev, _ := Parse(headFrame(body))
		if ev != nil && ev.Heart != nil && ev.Head != nil {
			t.Error("ambiguous sensor")
		}
	})
}

func TestMotionInterval(t *testing.T) {
	for _, tc := range []struct {
		packet   []byte
		interval string
	}{
		{HeadTrackingStart(), "409c0000"},
		{HeadTrackingStop(), "00000000"},
	} {
		want := "04000400170000001000100008a102420b081010021a0501" + tc.interval
		if hex.EncodeToString(tc.packet) != want {
			t.Fatalf("unexpected motion request: %x", tc.packet)
		}
	}
}
