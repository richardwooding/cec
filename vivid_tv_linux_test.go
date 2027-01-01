//go:build linux

package cec

// Test helpers for the integration tests against the kernel's vivid driver
// (see vivid_linux_test.go): a TV emulator that drives the vivid HDMI
// input's CEC adapter with raw ioctls, and a V4L2 control helper that
// plugs and unplugs vivid's HDMI cable.

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Values from include/uapi/linux/cec.h not needed by the library itself.
const (
	cecLogAddrTypeTV = 0
	cecPrimDevtypeTV = 0
	cecAllDevtypeTV  = 0x80
	cecTxStatusOK    = 1 << 0

	cecLogAddrTypeAudioSystem = 4
	cecPrimDevtypeAudioSystem = 5
	cecAllDevtypeAudioSystem  = 0x08
)

// tvEmu is a CEC TV on the other end of the bus. Its file descriptor is
// blocking: CEC_TRANSMIT waits for the bus result, CEC_RECEIVE honours
// cec_msg.timeout, and CEC_ADAP_S_LOG_ADDRS waits until the address is
// claimed.
type tvEmu struct {
	t  *testing.T
	fd int
}

// openTV opens path, becomes initiator and follower, and claims logical
// address 0 as a TV. It is closed when the test ends.
func openTV(t *testing.T, path string) *tvEmu {
	t.Helper()
	return openTVWith(t, path, false, cecVendorIDNone)
}

// openTVVendor is openTV, but the TV claims its address with the given
// vendor ID: the kernel broadcasts it with <Device Vendor ID> and answers
// <Give Device Vendor ID> with it. When the test ends the TV claims its
// address again with no vendor ID, so later tests find a plain TV.
func openTVVendor(t *testing.T, path string, vendorID uint32) *tvEmu {
	t.Helper()
	return openTVWith(t, path, false, vendorID)
}

// openTVWithAudioSystem is openTV, but the adapter also claims logical
// address 5 as an audio system (a TV with a soundbar, on one adapter).
func openTVWithAudioSystem(t *testing.T, path string) *tvEmu {
	t.Helper()
	return openTVWith(t, path, true, cecVendorIDNone)
}

func openTVWith(t *testing.T, path string, audioSystem bool, vendorID uint32) *tvEmu {
	t.Helper()
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatalf("open TV adapter: %v", err)
	}
	tv := &tvEmu{t: t, fd: fd}
	t.Cleanup(func() { _ = unix.Close(fd) })

	mode := uint32(cecModeInitiator | cecModeFollower)
	if err := ioctl(uintptr(fd), cecSMode, unsafe.Pointer(&mode)); err != nil {
		t.Fatalf("TV: set mode: %v", err)
	}
	// A blocking CEC_ADAP_S_LOG_ADDRS waits for a physical address, which
	// would hang the test if path is not a working HDMI input.
	var phys uint16
	if err := ioctl(uintptr(fd), cecAdapGPhysAddr, unsafe.Pointer(&phys)); err != nil {
		t.Fatalf("TV: get phys addr: %v", err)
	}
	if PhysAddr(phys) != 0 {
		t.Fatalf("TV: %s has physical address %v, want 0.0.0.0 (a vivid HDMI input)", path, PhysAddr(phys))
	}
	tv.claim(audioSystem, vendorID)
	if vendorID != cecVendorIDNone {
		// Cleanups run last-in first-out: this runs before the close.
		t.Cleanup(func() { tv.claim(audioSystem, cecVendorIDNone) })
	}
	return tv
}

// claim clears the TV adapter's addresses and claims them afresh.
func (tv *tvEmu) claim(audioSystem bool, vendorID uint32) {
	t := tv.t
	t.Helper()
	fd := tv.fd
	// The adapter keeps its addresses between runs: start from scratch.
	var clear cecLogAddrs
	if err := ioctl(uintptr(fd), cecAdapSLogAddrs, unsafe.Pointer(&clear)); err != nil {
		t.Fatalf("TV: clear log addrs: %v", err)
	}
	la := cecLogAddrs{
		CECVersion:  cecVersion14,
		NumLogAddrs: 1,
		VendorID:    vendorID,
	}
	for i := range la.LogAddr {
		la.LogAddr[i] = cecLogAddrInvalid
	}
	copy(la.OSDName[:], "Vivid TV")
	la.PrimaryDeviceType[0] = cecPrimDevtypeTV
	la.LogAddrType[0] = cecLogAddrTypeTV
	la.AllDeviceTypes[0] = cecAllDevtypeTV
	if audioSystem {
		la.NumLogAddrs = 2
		la.PrimaryDeviceType[1] = cecPrimDevtypeAudioSystem
		la.LogAddrType[1] = cecLogAddrTypeAudioSystem
		la.AllDeviceTypes[1] = cecAllDevtypeAudioSystem
	}
	if err := ioctl(uintptr(fd), cecAdapSLogAddrs, unsafe.Pointer(&la)); err != nil {
		t.Fatalf("TV: set log addrs: %v", err)
	}
	if la.LogAddr[0] != byte(AddrTV) {
		t.Fatalf("TV: claimed logical address %d, want 0", la.LogAddr[0])
	}
	if audioSystem && la.LogAddr[1] != byte(AddrAudioSystem) {
		t.Fatalf("TV: claimed audio system logical address %d, want 5", la.LogAddr[1])
	}
}

// playbackLogAddrsNow reads the playback adapter's configuration through
// a second file handle.
func playbackLogAddrsNow(t *testing.T, path string) cecLogAddrs {
	t.Helper()
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		t.Fatalf("open playback adapter: %v", err)
	}
	defer func() { _ = unix.Close(fd) }()
	var la cecLogAddrs
	if err := ioctl(uintptr(fd), cecAdapGLogAddrs, unsafe.Pointer(&la)); err != nil {
		t.Fatalf("playback: get log addrs: %v", err)
	}
	return la
}

// restorePlayback leaves the playback adapter claimed as logical address
// 4 with no vendor ID, the configuration Open asks for. Claiming right
// after an address was dropped can find vivid still answering polls for
// it, so the claim falls back to the next playback address (4, 8, ...):
// claim again until it lands on 4. The kernel refuses with EBUSY while
// it is still claiming, e.g. right after a replug; that is retried too.
func restorePlayback(t *testing.T, path string) {
	t.Helper()
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CLOEXEC, 0) // blocking: S_LOG_ADDRS waits for the claim
	if err != nil {
		t.Errorf("open playback adapter: %v", err)
		return
	}
	defer func() { _ = unix.Close(fd) }()
	deadline := time.Now().Add(vividRestoreTimeout)
	for {
		var cur cecLogAddrs
		if err := ioctl(uintptr(fd), cecAdapGLogAddrs, unsafe.Pointer(&cur)); err != nil {
			t.Errorf("playback: get log addrs: %v", err)
			return
		}
		if cur.NumLogAddrs == 1 && cur.LogAddr[0] == byte(AddrPlayback1) && cur.VendorID == cecVendorIDNone {
			return
		}
		if time.Now().After(deadline) {
			t.Errorf("playback: could not restore logical address 4 with no vendor ID (have %d, vendor %#x)",
				cur.LogAddr[0], cur.VendorID)
			return
		}
		var clear cecLogAddrs
		la := playbackLogAddrs(vividOSDName, cecVendorIDNone)
		err := ioctl(uintptr(fd), cecAdapSLogAddrs, unsafe.Pointer(&clear))
		if err == nil {
			err = ioctl(uintptr(fd), cecAdapSLogAddrs, unsafe.Pointer(&la))
		}
		if err != nil && !errors.Is(err, unix.EBUSY) {
			t.Errorf("playback: set log addrs: %v", err)
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// transmit sends m from the TV and fails the test unless the bus
// acknowledged it.
func (tv *tvEmu) transmit(m Msg) {
	tv.t.Helper()
	b, err := m.Encode()
	if err != nil {
		tv.t.Fatal(err)
	}
	var cm cecMsg
	cm.Len = uint32(len(b))
	copy(cm.Msg[:], b)
	if err := ioctl(uintptr(tv.fd), cecTransmit, unsafe.Pointer(&cm)); err != nil {
		tv.t.Fatalf("TV: transmit %v: %v", m, err)
	}
	if cm.TxStatus&cecTxStatusOK == 0 {
		tv.t.Fatalf("TV: transmit %v: tx_status %#x (nack %d)", m, cm.TxStatus, cm.TxNackCnt)
	}
	tv.t.Logf("TV sent     %v", m)
}

var errRecvTimeout = errors.New("receive timed out")

// receive waits up to d for one message.
func (tv *tvEmu) receive(d time.Duration) (Msg, error) {
	ms := d.Milliseconds()
	if ms < 1 {
		ms = 1 // 0 would wait forever
	}
	var cm cecMsg
	cm.Timeout = uint32(ms)
	if err := ioctl(uintptr(tv.fd), cecReceive, unsafe.Pointer(&cm)); err != nil {
		if errors.Is(err, unix.ETIMEDOUT) {
			return Msg{}, errRecvTimeout
		}
		return Msg{}, err
	}
	if cm.Len == 0 || cm.Len > 16 {
		return Msg{}, fmt.Errorf("bad message length %d", cm.Len)
	}
	return Decode(cm.Msg[:cm.Len])
}

// expect returns the first message matching want within d, skipping (and
// logging) the rest: the kernel CEC core on both adapters sends traffic of
// its own, such as Report Physical Address after claiming an address.
func (tv *tvEmu) expect(d time.Duration, what string, want func(Msg) bool) Msg {
	tv.t.Helper()
	deadline := time.Now().Add(d)
	for {
		left := time.Until(deadline)
		if left <= 0 {
			tv.t.Fatalf("TV: no %s within %v", what, d)
		}
		m, err := tv.receive(left)
		if errors.Is(err, errRecvTimeout) {
			continue
		}
		if err != nil {
			tv.t.Fatalf("TV: receive: %v", err)
		}
		if want(m) {
			tv.t.Logf("TV received %v (%s)", m, what)
			return m
		}
		tv.t.Logf("TV skipped  %v", m)
	}
}

// isMsg matches a message by initiator, destination, opcode and operands
// (nil operands match anything).
func isMsg(from, to LogicalAddr, opcode byte, operands []byte) func(Msg) bool {
	return func(m Msg) bool {
		return m.HasOpcode && m.Initiator == from && m.Destination == to && m.Opcode == opcode &&
			(operands == nil || bytes.Equal(m.Operands, operands))
	}
}

// sync is a barrier: it asks the playback device for its power status and
// waits for the answer. The playback adapter's queue is FIFO, so once the
// reply arrives the Device has handled everything queued before the query.
func (tv *tvEmu) sync(to LogicalAddr) {
	tv.t.Helper()
	tv.transmit(New(AddrTV, to, OpGiveDevicePowerStatus))
	tv.expect(5*time.Second, "Report Power Status (sync)", isMsg(to, AddrTV, OpReportPowerStatus, nil))
}

// V4L2 ABI from include/uapi/linux/videodev2.h.

type v4l2Control struct {
	ID    uint32
	Value int32
}

type v4l2QueryCtrl struct {
	ID           uint32
	Type         uint32
	Name         [32]byte
	Minimum      int32
	Maximum      int32
	Step         int32
	DefaultValue int32
	Flags        uint32
	Reserved     [2]uint32
}

const v4l2CtrlFlagNextCtrl = 0x80000000

func vioc(nr, size uintptr) uintptr {
	return (iocRead|iocWrite)<<30 | size<<16 | uintptr('V')<<8 | nr
}

var (
	vidiocGCtrl     = vioc(27, unsafe.Sizeof(v4l2Control{}))   // 0xc008561b
	vidiocSCtrl     = vioc(28, unsafe.Sizeof(v4l2Control{}))   // 0xc008561c
	vidiocQueryCtrl = vioc(36, unsafe.Sizeof(v4l2QueryCtrl{})) // 0xc0445624
)

// hdmiCable controls the vivid capture node's "HDMI 000-0 Is Connected To"
// menu control, i.e. which output (if any) the HDMI input is plugged into.
type hdmiCable struct {
	t  *testing.T
	fd int
	id uint32
}

func openHDMICable(t *testing.T, path string) *hdmiCable {
	t.Helper()
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatalf("open video node: %v", err)
	}
	t.Cleanup(func() { _ = unix.Close(fd) })
	q := v4l2QueryCtrl{ID: v4l2CtrlFlagNextCtrl}
	for ioctl(uintptr(fd), vidiocQueryCtrl, unsafe.Pointer(&q)) == nil {
		name := string(bytes.TrimRight(q.Name[:], "\x00"))
		if strings.HasPrefix(name, "HDMI ") && strings.HasSuffix(name, "Is Connected To") {
			t.Logf("cable control %#x %q", q.ID, name)
			return &hdmiCable{t: t, fd: fd, id: q.ID}
		}
		q = v4l2QueryCtrl{ID: q.ID | v4l2CtrlFlagNextCtrl}
	}
	t.Fatalf("%s has no \"HDMI ... Is Connected To\" control (is it a vivid capture node?)", path)
	return nil
}

func (c *hdmiCable) get() int32 {
	c.t.Helper()
	ctrl := v4l2Control{ID: c.id}
	if err := ioctl(uintptr(c.fd), vidiocGCtrl, unsafe.Pointer(&ctrl)); err != nil {
		c.t.Fatalf("VIDIOC_G_CTRL: %v", err)
	}
	return ctrl.Value
}

func (c *hdmiCable) set(v int32) {
	c.t.Helper()
	ctrl := v4l2Control{ID: c.id, Value: v}
	if err := ioctl(uintptr(c.fd), vidiocSCtrl, unsafe.Pointer(&ctrl)); err != nil {
		c.t.Fatalf("VIDIOC_S_CTRL %d: %v", v, err)
	}
	c.t.Logf("cable control set to %d", v)
}
