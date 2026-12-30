//go:build linux

package cec

import (
	"encoding/binary"
	"errors"
	"os"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

func TestClassifyRevents(t *testing.T) {
	tests := []struct {
		name       string
		revents    int16
		event, msg bool
		err        error
	}{
		{"none", 0, false, false, nil},
		{"in", unix.POLLIN, false, true, nil},
		{"pri", unix.POLLPRI, true, false, nil},
		{"in+pri", unix.POLLIN | unix.POLLPRI, true, true, nil},
		{"in+hup drains first", unix.POLLIN | unix.POLLHUP, false, true, nil},
		{"err", unix.POLLERR, false, false, errDevice},
		{"hup", unix.POLLHUP, false, false, errDevice},
		{"nval", unix.POLLNVAL, false, false, os.ErrClosed},
		{"nval wins", unix.POLLNVAL | unix.POLLIN, false, false, os.ErrClosed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			event, msg, err := classifyRevents(tt.revents)
			if event != tt.event || msg != tt.msg {
				t.Errorf("got event=%v msg=%v, want event=%v msg=%v", event, msg, tt.event, tt.msg)
			}
			if !errors.Is(err, tt.err) || (err == nil) != (tt.err == nil) {
				t.Errorf("got err %v, want %v", err, tt.err)
			}
		})
	}
}

func TestStateChangePhysAddr(t *testing.T) {
	// Lay the payload out the way the kernel does: two native-order u16s.
	var raw [16]uint32
	b := unsafe.Slice((*byte)(unsafe.Pointer(&raw)), 4)
	binary.NativeEndian.PutUint16(b[0:], 0x1200) // phys_addr 1.2.0.0
	binary.NativeEndian.PutUint16(b[2:], 0x0010) // log_addr_mask
	if got := stateChangePhysAddr(&raw); got != 0x1200 {
		t.Fatalf("got %#04x, want 0x1200", uint16(got))
	}
}

func TestIsTransmitResult(t *testing.T) {
	tests := []struct {
		name   string
		tx, rx uint8
		want   bool
	}{
		{"received frame", 0, 0x01, false},
		{"our transmit, acked", 0x01, 0, true},
		{"our transmit, nacked", 0x08 | 0x20, 0, true},
		{"reply to a transmit", 0x01, 0x01, false},
	}
	for _, tt := range tests {
		cm := cecMsg{TxStatus: tt.tx, RxStatus: tt.rx}
		if got := isTransmitResult(&cm); got != tt.want {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}
