package aap

import (
	"encoding/binary"
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

// BR/EDR uses L2CAP_OPTIONS before connect. BT_RCVMTU is LE-only. The
// ~920-byte HR descriptors do not fit the default 672-byte receive MTU.
const (
	l2capOptions = 1
	sensorMTU    = 1691
)

func readOptions(fd int) ([12]byte, error) {
	// Linux struct l2cap_options starts with native-order uint16 omtu, imtu.
	// Preserve all other fields, including mode, retransmits and padding.
	var opts [12]byte
	size := uint32(len(opts))
	_, _, errno := unix.Syscall6(unix.SYS_GETSOCKOPT, uintptr(fd), unix.SOL_L2CAP, l2capOptions, uintptr(unsafe.Pointer(&opts[0])), uintptr(unsafe.Pointer(&size)), 0)
	if errno != 0 {
		return opts, errno
	}
	if size != uint32(len(opts)) {
		return opts, fmt.Errorf("unexpected L2CAP options size %d", size)
	}
	return opts, nil
}

func requestSensorMTU(fd int) error {
	opts, err := readOptions(fd)
	if err != nil {
		return err
	}
	if binary.NativeEndian.Uint16(opts[2:]) >= sensorMTU {
		return nil
	}
	binary.NativeEndian.PutUint16(opts[2:], sensorMTU)
	return unix.SetsockoptString(fd, unix.SOL_L2CAP, l2capOptions, string(opts[:]))
}

// Ask for at least BT_SECURITY_MEDIUM for the paired sensor channel.
// Preserve a stricter socket policy if the local stack already has one.
func requestLinkSecurity(fd int) error {
	const btSecurity = 4
	const medium = 2
	level, err := unix.GetsockoptByte(fd, unix.SOL_BLUETOOTH, btSecurity)
	if err != nil {
		return err
	}
	if level >= medium {
		return nil
	}
	return unix.SetsockoptString(fd, unix.SOL_BLUETOOTH, btSecurity, string([]byte{medium, 0}))
}
