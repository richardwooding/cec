//go:build linux

package cec

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Kernel ABI from include/uapi/linux/cec.h.

type cecMsg struct {
	TxTs          uint64
	RxTs          uint64
	Len           uint32
	Timeout       uint32
	Sequence      uint32
	Flags         uint32
	Msg           [16]byte
	Reply         uint8
	RxStatus      uint8
	TxStatus      uint8
	TxArbLostCnt  uint8
	TxNackCnt     uint8
	TxLowDriveCnt uint8
	TxErrorCnt    uint8
	_             uint8 // pad to the C struct's 8-byte alignment
}

type cecLogAddrs struct {
	LogAddr           [4]uint8
	LogAddrMask       uint16
	CECVersion        uint8
	NumLogAddrs       uint8
	VendorID          uint32
	Flags             uint32
	OSDName           [15]byte
	PrimaryDeviceType [4]uint8
	LogAddrType       [4]uint8
	AllDeviceTypes    [4]uint8
	Features          [4][12]uint8
	_                 [1]byte
}

type cecEvent struct {
	Ts    uint64
	Event uint32
	Flags uint32
	Raw   [16]uint32
}

const (
	cecModeInitiator = 0x1
	cecModeFollower  = 0x1 << 4

	cecLogAddrTypePlayback  = 3
	cecPrimDevtypePlayback  = 4
	cecAllDevtypePlayback   = 0x10
	cecVersion14            = 5
	cecVendorIDNone         = 0xffffffff
	cecLogAddrsFlAllowUnreg = 1 << 0
	cecLogAddrInvalid       = 0xff

	cecEventStateChange = 1
	cecEventLostMsgs    = 2
)

func ioc(dir, nr, size uintptr) uintptr {
	const (
		nrShift   = 0
		typeShift = 8
		sizeShift = 16
		dirShift  = 30
	)
	return dir<<dirShift | uintptr('a')<<typeShift | nr<<nrShift | size<<sizeShift
}

const (
	iocWrite = 1
	iocRead  = 2
)

var (
	cecAdapGPhysAddr = ioc(iocRead, 1, 2)
	cecAdapGLogAddrs = ioc(iocRead, 3, unsafe.Sizeof(cecLogAddrs{}))
	cecAdapSLogAddrs = ioc(iocRead|iocWrite, 4, unsafe.Sizeof(cecLogAddrs{}))
	cecTransmit      = ioc(iocRead|iocWrite, 5, unsafe.Sizeof(cecMsg{}))
	cecReceive       = ioc(iocRead|iocWrite, 6, unsafe.Sizeof(cecMsg{}))
	cecDQEvent       = ioc(iocRead|iocWrite, 7, unsafe.Sizeof(cecEvent{}))
	cecSMode         = ioc(iocWrite, 9, 4)
)

func ioctl(fd uintptr, req uintptr, arg unsafe.Pointer) error {
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, fd, req, uintptr(arg))
	if errno != 0 {
		return errno
	}
	return nil
}

// Adapter is a Linux CEC adapter configured as a playback device.
type Adapter struct {
	f        *os.File
	fd       uintptr
	osdName  string
	vendorID uint32
	mu       sync.Mutex
}

// Open opens a CEC device node (e.g. /dev/cec0) and claims a playback
// logical address with the given OSD name, the name the TV shows for this
// device: at most 14 bytes (longer names are cut on a UTF-8 character
// boundary), default "Linux". The kernel answers the TV's <Give OSD Name>
// with it, so a Device on this adapter uses it too; there is no need to
// set Options.OSDName.
func Open(path, osdName string) (*Adapter, error) {
	f, err := os.OpenFile(path, os.O_RDWR|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	a := &Adapter{f: f, fd: f.Fd()}
	mode := uint32(cecModeInitiator | cecModeFollower)
	if err := ioctl(a.fd, cecSMode, unsafe.Pointer(&mode)); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("cec: set mode: %w", err)
	}
	if err := a.claim(osdName, cecVendorIDNone); err != nil {
		_ = f.Close()
		return nil, err
	}
	return a, nil
}

// ReadPhysAddr reports a CEC device's physical address without opening it
// as an Adapter: nothing is claimed and nothing is sent on the bus. It is
// InvalidPhysAddr (f.f.f.f) when no TV is connected to that HDMI port, so
// on a board with several ports (a Raspberry Pi 4 has two) it tells which
// one the TV is on.
func ReadPhysAddr(path string) (PhysAddr, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return InvalidPhysAddr, err
	}
	defer func() { _ = f.Close() }()
	var phys uint16
	if err := ioctl(f.Fd(), cecAdapGPhysAddr, unsafe.Pointer(&phys)); err != nil {
		return InvalidPhysAddr, fmt.Errorf("cec: read physical address: %w", err)
	}
	return PhysAddr(phys), nil
}

func (a *Adapter) claim(osdName string, vendorID uint32) error {
	var cur cecLogAddrs
	if err := ioctl(a.fd, cecAdapGLogAddrs, unsafe.Pointer(&cur)); err != nil {
		return fmt.Errorf("cec: get log addrs: %w", err)
	}
	if cur.NumLogAddrs > 0 {
		var clear cecLogAddrs
		if err := ioctl(a.fd, cecAdapSLogAddrs, unsafe.Pointer(&clear)); err != nil {
			return fmt.Errorf("cec: clear log addrs: %w", err)
		}
	}
	if osdName = truncateOSDName(osdName); osdName == "" {
		// With no name the kernel feature-aborts <Give OSD Name>.
		osdName = defaultOSDName
	}
	la := playbackLogAddrs(osdName, vendorID)
	// Non-blocking fd: the kernel claims the address in the background and
	// reports it with a state-change event.
	if err := ioctl(a.fd, cecAdapSLogAddrs, unsafe.Pointer(&la)); err != nil {
		return fmt.Errorf("cec: set log addrs: %w", err)
	}
	a.osdName = osdName
	a.vendorID = vendorID
	return nil
}

// SetVendorID re-claims the adapter's logical address with the given
// vendor ID, which the kernel then broadcasts with <Device Vendor ID> and
// answers <Give Device Vendor ID> with. The address is dropped while the
// kernel claims it again, in the background; a state change reports the
// result. Setting the vendor ID the adapter already has does nothing. A
// Device calls this for Options.MatchTVVendor.
func (a *Adapter) SetVendorID(vendorID uint32) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if vendorID == a.vendorID {
		return nil
	}
	// The kernel refuses a new configuration with EBUSY while it is
	// still claiming the last one, e.g. just after the cable is plugged in.
	deadline := time.Now().Add(time.Second)
	for {
		err := a.claim(a.osdName, vendorID)
		if err == nil || !errors.Is(err, unix.EBUSY) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// playbackLogAddrs is the configuration claim asks the kernel for: one
// playback logical address with the given OSD name and vendor ID.
func playbackLogAddrs(osdName string, vendorID uint32) cecLogAddrs {
	la := cecLogAddrs{
		CECVersion:  cecVersion14,
		NumLogAddrs: 1,
		VendorID:    vendorID,
		Flags:       cecLogAddrsFlAllowUnreg,
	}
	for i := range la.LogAddr {
		la.LogAddr[i] = cecLogAddrInvalid
	}
	copy(la.OSDName[:maxOSDName], osdName)
	la.PrimaryDeviceType[0] = cecPrimDevtypePlayback
	la.LogAddrType[0] = cecLogAddrTypePlayback
	la.AllDeviceTypes[0] = cecAllDevtypePlayback
	return la
}

// OSDName returns the OSD name the adapter claimed, which the kernel
// answers the TV's <Give OSD Name> with.
func (a *Adapter) OSDName() string { return a.osdName }

// State reads the current physical and logical address.
func (a *Adapter) State() State {
	s := State{Phys: InvalidPhysAddr, Logical: AddrUnregistered}
	var phys uint16
	if ioctl(a.fd, cecAdapGPhysAddr, unsafe.Pointer(&phys)) == nil {
		s.Phys = PhysAddr(phys)
	}
	var la cecLogAddrs
	if ioctl(a.fd, cecAdapGLogAddrs, unsafe.Pointer(&la)) == nil && la.NumLogAddrs > 0 && la.LogAddr[0] != cecLogAddrInvalid {
		s.Logical = LogicalAddr(la.LogAddr[0])
	}
	return s
}

// Receive implements Transport.
func (a *Adapter) Receive(ctx context.Context) (*Msg, *State, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		fds := []unix.PollFd{{Fd: int32(a.fd), Events: unix.POLLIN | unix.POLLPRI}}
		n, err := unix.Poll(fds, 250)
		if err != nil {
			if errors.Is(err, unix.EINTR) {
				continue
			}
			return nil, nil, err
		}
		if n == 0 {
			continue
		}
		event, msg, err := classifyRevents(fds[0].Revents)
		if err != nil {
			return nil, nil, err
		}
		if event {
			var ev cecEvent
			err = ioctl(a.fd, cecDQEvent, unsafe.Pointer(&ev))
			if err != nil && !errors.Is(err, unix.EAGAIN) {
				return nil, nil, fmt.Errorf("cec: dqevent: %w", err)
			}
			if err == nil && ev.Event == cecEventStateChange {
				st := a.State()
				st.Phys = stateChangePhysAddr(&ev.Raw)
				return nil, &st, nil
			}
		}
		if msg {
			var cm cecMsg
			if err := ioctl(a.fd, cecReceive, unsafe.Pointer(&cm)); err != nil {
				if errors.Is(err, unix.EAGAIN) {
					continue
				}
				return nil, nil, fmt.Errorf("cec: receive: %w", err)
			}
			if isTransmitResult(&cm) || cm.Len == 0 || cm.Len > 16 {
				continue
			}
			m, err := Decode(cm.Msg[:cm.Len])
			if err != nil {
				continue
			}
			return &m, nil, nil
		}
	}
}

// isTransmitResult reports whether a message read with CEC_RECEIVE is the
// outcome of one of our own non-blocking CEC_TRANSMITs rather than a frame
// from the bus. The kernel queues those results on the same file handle,
// with the transmitted bytes, tx_status set and rx_status zero; a received
// frame (including a reply to a transmit) always has rx_status set.
func isTransmitResult(cm *cecMsg) bool {
	return cm.TxStatus != 0 && cm.RxStatus == 0
}

// stateChangePhysAddr decodes phys_addr from a CEC_EVENT_STATE_CHANGE
// payload, struct cec_event_state_change { __u16 phys_addr; __u16
// log_addr_mask; }, which the kernel writes in native byte order.
func stateChangePhysAddr(raw *[16]uint32) PhysAddr {
	b := unsafe.Slice((*byte)(unsafe.Pointer(raw)), 2)
	return PhysAddr(binary.NativeEndian.Uint16(b))
}

// errDevice reports POLLERR or POLLHUP with nothing left to read.
var errDevice = errors.New("cec: device error")

// classifyRevents decides what Receive does with one poll result: dequeue
// an event (POLLPRI), read a message (POLLIN), or fail. POLLNVAL means the
// fd was closed under us, which is reported as os.ErrClosed so callers can
// tell a deliberate Close from a device fault.
func classifyRevents(revents int16) (event, msg bool, err error) {
	if revents&unix.POLLNVAL != 0 {
		return false, false, fmt.Errorf("cec: receive: %w", os.ErrClosed)
	}
	event = revents&unix.POLLPRI != 0
	msg = revents&unix.POLLIN != 0
	if !event && !msg && revents&(unix.POLLERR|unix.POLLHUP) != 0 {
		return false, false, errDevice
	}
	return event, msg, nil
}

// Transmit implements Transport. It does not wait for the bus acknowledgment.
func (a *Adapter) Transmit(m Msg) error {
	b, err := m.Encode()
	if err != nil {
		return err
	}
	var cm cecMsg
	cm.Len = uint32(len(b))
	copy(cm.Msg[:], b)
	a.mu.Lock()
	defer a.mu.Unlock()
	return ioctl(a.fd, cecTransmit, unsafe.Pointer(&cm))
}

// Close releases the adapter.
func (a *Adapter) Close() error { return a.f.Close() }
