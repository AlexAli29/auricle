package aap

import (
	"encoding/binary"
	"testing"

	"golang.org/x/sys/unix"
)

// An unconnected socket tests the kernel ABI without touching a device.
func TestLocalSensorMTU(t *testing.T) {
	fd, err := unix.Socket(unix.AF_BLUETOOTH, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, unix.BTPROTO_L2CAP)
	if err == unix.EAFNOSUPPORT || err == unix.EPROTONOSUPPORT || err == unix.EPERM || err == unix.EACCES {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if err := requestLinkSecurity(fd); err != nil {
		t.Fatal(err)
	}
	before, err := readOptions(fd)
	if err != nil {
		t.Fatal(err)
	}
	if err := requestSensorMTU(fd); err != nil {
		t.Fatal(err)
	}
	after, err := readOptions(fd)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("local L2CAP imtu: %d -> %d", binary.NativeEndian.Uint16(before[2:]), binary.NativeEndian.Uint16(after[2:]))
	expected := max(uint16(sensorMTU), binary.NativeEndian.Uint16(before[2:]))
	binary.NativeEndian.PutUint16(before[2:], expected)
	if before != after {
		t.Fatalf("unexpected socket options %x, want %x", after, before)
	}
}
