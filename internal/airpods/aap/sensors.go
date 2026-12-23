package aap

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"time"
)

// SensorDataWX is a protobuf envelope shared by motion and optical sensors.
// The packet sequence is a varint. All offsets below are relative to the
// inner payload, not to the enclosing L2CAP frame.
const (
	motionService      = 16
	HeartRateV1        = 19
	HeartRateV2        = 20
	heartRateV2Command = 84
)

// HeartSample is a structurally validated observation. Confidence is an
// undocumented sensor byte, not a probability or a clinical accuracy score.
type HeartSample struct {
	Service    byte
	BPM        byte
	Confidence byte
	Counter    byte
	ReceivedAt time.Time
}

func heartRateFrame(service byte, enabled bool) ([]byte, error) {
	var seq uint64 = 0x236d
	var config = [5]byte{1}
	switch service {
	case HeartRateV1:
	case HeartRateV2:
		service = heartRateV2Command
	default:
		return nil, fmt.Errorf("unsupported heart-rate service %d", service)
	}
	if enabled {
		seq = 0x2363
		binary.LittleEndian.PutUint32(config[1:], 1_000_000)
	}
	request := protoVarint(1, uint64(service))
	request = append(request, protoVarint(2, 2)...)
	request = append(request, protoBytes(3, config[:])...)
	body := append(protoVarint(1, seq), protoBytes(8, request)...)
	return headFrame(body), nil
}

// fields is the small varint / length-delimited subset of SensorDataWX.
// Reject malformed or ambiguous input before interpreting any observation.
type fields struct {
	integers [3]uint64
	blobs    [8][]byte
}

func parseFields(p []byte) (fields, error) {
	var f fields
	var seen uint64
	for len(p) > 0 {
		tag, n := binary.Uvarint(p)
		field := tag >> 3
		if n <= 0 || field == 0 || field >= 64 || seen&(1<<field) != 0 {
			return f, fmt.Errorf("invalid sensor field")
		}
		seen |= 1 << field
		p = p[n:]
		value, n := binary.Uvarint(p)
		if n <= 0 {
			return f, fmt.Errorf("invalid sensor varint")
		}
		p = p[n:]
		switch tag & 7 {
		case 0:
			if field < uint64(len(f.integers)) {
				f.integers[field] = value
			}
		case 2:
			if value > uint64(len(p)) {
				return f, fmt.Errorf("truncated sensor field")
			}
			if field < uint64(len(f.blobs)) {
				f.blobs[field] = p[:value]
			}
			p = p[value:]
		default:
			return f, fmt.Errorf("unsupported sensor encoding")
		}
	}
	return f, nil
}

func parseSensor(pkt []byte) (*Event, error) {
	if len(pkt) < 12 || binary.LittleEndian.Uint32(pkt[6:]) != 0x00100000 {
		return nil, nil
	}
	if int(binary.LittleEndian.Uint16(pkt[10:])) != len(pkt)-12 {
		return nil, fmt.Errorf("invalid sensor envelope size")
	}
	outer, err := parseFields(pkt[12:])
	if err != nil {
		return nil, err
	}
	if descriptor := outer.blobs[5]; len(descriptor) > 0 {
		desc, err := parseFields(descriptor)
		if err != nil {
			return nil, err
		}
		service := desc.integers[1]
		if (service == HeartRateV1 || service == HeartRateV2) && len(desc.blobs[2]) > 0 {
			return &Event{HeartService: byte(service)}, nil
		}
		return nil, nil
	}
	if len(outer.blobs[7]) == 0 {
		return nil, nil
	}
	command, err := parseFields(outer.blobs[7])
	if err != nil {
		return nil, err
	}
	p := command.blobs[3]
	switch service := command.integers[1]; service {
	case motionService:
		// Pro 3 reports field 2 = 1 after a subscription on a fresh
		// channel. Earlier captures have 3. Neither is a service ID.
		if (outer.integers[2] != 1 && outer.integers[2] != 3) || len(p) != 58 {
			return nil, nil
		}
		s := HeadSample{Raw: clone(pkt), Sequence: outer.integers[1], yawRate: int16(binary.LittleEndian.Uint16(p[26:]))}
		if p[0] == 1 {
			s.SensorNS = binary.LittleEndian.Uint64(p[1:9])
		}
		for i := range s.Axes {
			s.Axes[i] = int16(binary.LittleEndian.Uint16(p[38+i*2:]))
		}
		return &Event{Head: &s}, nil
	case HeartRateV1, HeartRateV2:
		// Warm-up frames can have a plausible BPM with an invalid tail.
		if outer.integers[2] != 3 || len(p) != 18 || !bytes.Equal(p[15:], []byte{0x10, 0, 0}) || p[1] == 0 || p[1] == 255 {
			return nil, nil
		}
		return &Event{Heart: &HeartSample{Service: byte(service), BPM: p[1], Confidence: p[2], Counter: p[3]}}, nil
	}
	return nil, nil
}
