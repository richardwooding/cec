package cec

import "fmt"

// TV brands: the vendor-specific messages some TVs use in place of, or
// on top of, standard CEC. Everything here follows libcec's vendor
// command handlers (src/libcec/implementations/*CommandHandler.cpp in
// github.com/Pulse-Eight/libcec), trimmed to what a playback device
// needs. Only Samsung has been tried on real hardware.

// IEEE OUI vendor IDs, as carried by <Device Vendor ID> and
// <Vendor Command With ID>.
const (
	VendorSamsung   uint32 = 0x0000f0
	VendorToshiba   uint32 = 0x000039
	VendorPhilips   uint32 = 0x00903e
	VendorLG        uint32 = 0x00e091
	VendorPanasonic uint32 = 0x008045
)

// vendorSetter is the optional transport interface Options.MatchTVVendor
// uses to re-claim the logical address with another vendor ID. Adapter
// implements it.
type vendorSetter interface {
	SetVendorID(vendorID uint32) error
}

// imitatedVendor reports whether Options.MatchTVVendor claims the TV's
// vendor ID for a TV of this vendor: the brands libcec imitates (its LG,
// Panasonic, Toshiba and Philips handlers call SetVendorId on the
// primary device). libcec does not imitate Samsung, nor does this.
func imitatedVendor(v uint32) bool {
	switch v {
	case VendorLG, VendorPanasonic, VendorToshiba, VendorPhilips:
		return true
	}
	return false
}

func vendorFrom(ops []byte) (uint32, bool) {
	if len(ops) < 3 {
		return 0, false
	}
	return uint32(ops[0])<<16 | uint32(ops[1])<<8 | uint32(ops[2]), true
}

// Toshiba (RLCommandHandler.cpp): Top Menu and DVD Menu arrive as
// <Vendor Command With ID> 00 00 39, then 44 <key> for the press and 45
// for the release.
const (
	toshibaKeyPressed  = 0x44 // RL: CEC_OPCODE_USER_CONTROL_PRESSED
	toshibaKeyReleased = 0x45 // RL: CEC_OPCODE_USER_CONTROL_RELEASE
	toshibaTopMenu     = 0x10 // RL_KEY_TOP_MENU
	toshibaDVDMenu     = 0x11 // RL_KEY_DVD_MENU
)

// LG SimpLink (SLCommandHandler.cpp), carried in <Vendor Command>.
const (
	lgInit               = 0x01 // SL_COMMAND_INIT
	lgAckInit            = 0x02 // SL_COMMAND_ACK_INIT
	lgPowerOn            = 0x03 // SL_COMMAND_POWER_ON
	lgConnectRequest     = 0x04 // SL_COMMAND_CONNECT_REQUEST
	lgSetDeviceMode      = 0x05 // SL_COMMAND_SET_DEVICE_MODE
	lgRequestReconnect   = 0x0b // SL_COMMAND_REQUEST_RECONNECT
	lgRequestPowerStatus = 0xa0 // SL_COMMAND_REQUEST_POWER_STATUS
	lgTypeHDDRecorder    = 0x05 // SL_COMMAND_TYPE_HDDRECORDER, sent with the init ack
	lgDeviceTypeRecorder = 0x01 // CEC_DEVICE_TYPE_RECORDING_DEVICE, sent as the device mode
)

// Panasonic (VLCommandHandler.cpp).
const (
	panasonicPowerChange = 0x20 // VL_POWER_CHANGE
	panasonicPoweredUp   = 0x00 // VL_POWERED_UP
)

// panasonicCapabilities is the <Vendor Command> libcec sends a Panasonic
// TV in SendVendorCommandCapabilities, "vendor command voodoo that will
// enable more buttons on the remote".
var panasonicCapabilities = []byte{0x10, 0x02, 0xff, 0xff, 0x00, 0x05, 0x05, 0x45, 0x55, 0x5c, 0x58, 0x32}

// philipsRepeatable reports whether a Philips TV's repeated press of k
// (the TV repeats <User Control Pressed> with no release while a key is
// held) is a key held down, rather than a repeat to drop: the "device
// menu control" keys of CEC 1.3a table 27, as PHCommandHandler.cpp's
// HandleUserControlPressed lists them.
func philipsRepeatable(k Key) bool {
	return k <= KeyLeftDown || k == KeyExit ||
		(k >= Key0 && k <= Key9) || (k >= KeyBlue && k <= KeyF5)
}

// vendorCommandWithID handles <Vendor Command With ID>.
func (d *Device) vendorCommandWithID(m Msg, s State) {
	v, ok := vendorFrom(m.Operands)
	if !ok || len(m.Operands) < 4 {
		return
	}
	ops := m.Operands[3:]
	switch v {
	case VendorToshiba:
		// The message names its vendor, so this needs no TV-vendor check.
		switch {
		case ops[0] == toshibaKeyPressed && len(ops) == 2 && ops[1] == toshibaTopMenu:
			d.keyDown(KeyTopMenu)
		case ops[0] == toshibaKeyPressed && len(ops) == 2 && ops[1] == toshibaDVDMenu:
			d.keyDown(KeyDVDMenu)
		case ops[0] == toshibaKeyReleased:
			d.keyUp()
		}
	case VendorPanasonic:
		// The TV broadcasts 20 00 once it has powered up; libcec answers
		// with the capabilities and a fresh <Active Source> if it is the
		// active source, so the TV switches to it.
		if m.Initiator == AddrTV && m.Broadcast() && d.tvVendorIs(VendorPanasonic) &&
			len(ops) >= 2 && ops[0] == panasonicPowerChange && ops[1] == panasonicPoweredUp {
			d.send(New(s.Logical, AddrTV, OpVendorCommand, panasonicCapabilities...))
			d.reannounceIfActive(s)
		}
	}
}

// vendorCommand handles <Vendor Command>, which carries no vendor ID: it
// is read by the TV's vendor.
func (d *Device) vendorCommand(m Msg, s State) {
	if m.Initiator != AddrTV {
		return
	}
	ops := m.Operands
	d.mu.Lock()
	v, known := d.tvVendor, d.tvVendorKnown
	d.mu.Unlock()
	if !known || len(ops) == 0 {
		return
	}
	me := s.Logical
	direct := m.Destination == me
	switch v {
	case VendorLG:
		switch {
		case direct && len(ops) == 1 && ops[0] == lgInit:
			// The TV starts SimpLink when it powers on.
			d.send(New(me, AddrTV, OpVendorCommand, lgAckInit, lgTypeHDDRecorder))
		case direct && len(ops) == 2 && ops[0] == lgConnectRequest:
			d.send(New(me, AddrTV, OpVendorCommand, lgSetDeviceMode, lgDeviceTypeRecorder))
		case len(ops) == 2 && ops[0] == lgPowerOn:
			// The TV powers on the source it wants to show: become it.
			// libcec waits 3 s for the TV to switch inputs first; this
			// answers at once.
			d.setActive(true)
			d.send(New(me, AddrBroadcast, OpActiveSource, physOperands(s.Phys)...))
		case direct && len(ops) == 1 && (ops[0] == lgRequestReconnect || ops[0] == lgRequestPowerStatus):
			d.send(New(me, AddrTV, OpReportPowerStatus, PowerOn))
		}
	case VendorPanasonic:
		if direct && len(ops) == 3 && ops[0] == 0x10 && ops[1] == 0x01 {
			d.send(New(me, AddrTV, OpVendorCommand, panasonicCapabilities...))
			d.reannounceIfActive(s)
		}
	}
}

// reannounceIfActive broadcasts <Active Source> if this device is it.
func (d *Device) reannounceIfActive(s State) {
	d.mu.Lock()
	active := d.active
	d.mu.Unlock()
	if active {
		d.send(New(s.Logical, AddrBroadcast, OpActiveSource, physOperands(s.Phys)...))
	}
}

func (d *Device) tvVendorIs(v uint32) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.tvVendorKnown && d.tvVendor == v
}

// TVVendorID returns the TV's vendor ID (see VendorSamsung and the other
// Vendor constants) and true once the TV has reported it with <Device
// Vendor ID>. The Device asks for it each time it connects, and forgets
// it on disconnect.
func (d *Device) TVVendorID() (uint32, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.tvVendor, d.tvVendorKnown
}

// onTVVendor records the TV's vendor ID and, with Options.MatchTVVendor,
// re-claims the logical address with it.
func (d *Device) onTVVendor(v uint32) {
	d.mu.Lock()
	d.tvVendor, d.tvVendorKnown = v, true
	match := d.opts.MatchTVVendor && imitatedVendor(v) && (!d.vendorSet || d.ownVendor != v)
	d.mu.Unlock()
	d.log.Info("cec: TV vendor", "vendor", vendorName(v))
	if !match {
		return
	}
	vs, ok := d.t.(vendorSetter)
	if !ok {
		d.log.Warn("cec: MatchTVVendor is set but the transport has no SetVendorID method")
		return
	}
	// The re-claim drops the logical address and claims it again; the
	// state changes it causes are not reported as a disconnect.
	d.mu.Lock()
	d.reclaiming = true
	d.mu.Unlock()
	if err := vs.SetVendorID(v); err != nil {
		d.mu.Lock()
		d.reclaiming = false
		d.mu.Unlock()
		d.log.Warn("cec: could not claim the TV's vendor ID", "vendor", vendorName(v), "err", err)
		return
	}
	d.mu.Lock()
	d.ownVendor, d.vendorSet = v, true
	d.mu.Unlock()
	d.log.Info("cec: claimed the TV's vendor ID", "vendor", vendorName(v))
}

func vendorName(v uint32) string {
	switch v {
	case VendorSamsung:
		return "Samsung"
	case VendorToshiba:
		return "Toshiba"
	case VendorPhilips:
		return "Philips"
	case VendorLG:
		return "LG"
	case VendorPanasonic:
		return "Panasonic"
	}
	return fmt.Sprintf("0x%06x", v)
}
