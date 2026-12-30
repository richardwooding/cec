package cec

import (
	"context"
	"log/slog"
	"sync"
	"unicode/utf8"
)

// Transport is a configured CEC adapter.
//
// A transport whose adapter answers <Give OSD Name> itself, as the kernel
// does for an Adapter, should also have an OSDName() string method that
// returns the name it answers with. NewDevice then uses that name, so it
// is given in one place (see Options.OSDName).
type Transport interface {
	// Receive blocks until a message arrives, the adapter state changes, or
	// ctx ends. Exactly one of msg or state is non-nil on success.
	Receive(ctx context.Context) (msg *Msg, state *State, err error)
	// Transmit sends a message.
	Transmit(m Msg) error
	// State returns the current addresses.
	State() State
	Close() error
}

// State is the adapter's address state.
type State struct {
	Phys    PhysAddr
	Logical LogicalAddr // AddrUnregistered while not claimed
}

// EventKind classifies Device events.
type EventKind string

const (
	EventKey            EventKind = "key"             // Key and Pressed are set
	EventActiveSource   EventKind = "active-source"   // we became the active source
	EventInactiveSource EventKind = "inactive-source" // another device became active
	EventStandby        EventKind = "standby"         // the TV (or broadcast) asked us to sleep
	EventConnected      EventKind = "connected"       // a sink with a valid physical address is present
	EventDisconnected   EventKind = "disconnected"
)

// Event is produced by a Device.
type Event struct {
	Kind EventKind
	// Key and Pressed describe a remote-control key going down (true) or
	// up (false), for EventKey. Every press is followed by a release.
	Key     Key
	Pressed bool
}

// Options configure a Device.
type Options struct {
	// OSDName is the name the TV shows for this device (at most 14
	// bytes; longer names are cut on a UTF-8 character boundary). CEC
	// expects ASCII, so other characters may not display.
	//
	// Leave it empty with an Adapter: the kernel answers the TV with the
	// name given to Open, and the Device takes that name from the
	// transport (any transport with an OSDName() string method). If both
	// are set and differ, the transport's name wins, since it is the one
	// the TV sees, and NewDevice logs a warning. With a transport that
	// has no name of its own, the Device answers <Give OSD Name> with
	// this name. Default "Linux".
	OSDName string
	// WakeTV powers the TV on and switches it to our input when a sink is
	// connected (One Touch Play).
	WakeTV bool
}

// Device runs the playback-device side of the CEC protocol.
type Device struct {
	t      Transport
	opts   Options
	events chan<- Event
	log    *slog.Logger

	mu        sync.Mutex
	state     State
	active    bool
	lastKey   Key
	keyHeld   bool
	connected bool
}

// defaultOSDName is the OSD name used when none is given.
const defaultOSDName = "Linux"

// NewDevice wraps a transport. Events are delivered on events; the channel
// should be buffered and drained promptly.
func NewDevice(t Transport, opts Options, events chan<- Event, log *slog.Logger) *Device {
	if log == nil {
		log = slog.Default()
	}
	opts.OSDName = resolveOSDName(t, opts.OSDName, log)
	return &Device{t: t, opts: opts, events: events, log: log}
}

// resolveOSDName picks the Device's OSD name: the transport's if it has
// one (that is what the TV sees), else the option, else defaultOSDName.
func resolveOSDName(t Transport, opt string, log *slog.Logger) string {
	opt = truncateOSDName(opt)
	var own string
	if n, ok := t.(interface{ OSDName() string }); ok {
		own = truncateOSDName(n.OSDName())
	}
	switch {
	case own != "" && opt != "" && own != opt:
		log.Warn("cec: Options.OSDName differs from the adapter's OSD name; the TV sees the adapter's",
			"adapter", own, "options", opt)
		return own
	case own != "":
		return own
	case opt != "":
		return opt
	default:
		return defaultOSDName
	}
}

// OSDName returns the name the TV shows for this device.
func (d *Device) OSDName() string { return d.opts.OSDName }

// Run processes messages until ctx ends.
func (d *Device) Run(ctx context.Context) error {
	d.onState(d.t.State())
	for {
		msg, st, err := d.t.Receive(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		switch {
		case st != nil:
			d.onState(*st)
		case msg != nil:
			d.Handle(*msg)
		}
	}
}

func (d *Device) emit(e Event) {
	select {
	case d.events <- e:
	default:
		d.log.Warn("cec: event dropped", "kind", e.Kind)
	}
}

func (d *Device) onState(s State) {
	d.mu.Lock()
	d.state = s
	wasConnected := d.connected
	d.connected = s.Phys != InvalidPhysAddr && s.Logical != AddrUnregistered
	nowConnected := d.connected
	d.mu.Unlock()
	d.log.Info("cec: adapter state", "phys", s.Phys, "logical", s.Logical)
	switch {
	case nowConnected && !wasConnected:
		d.emit(Event{Kind: EventConnected})
		if d.opts.WakeTV {
			d.OneTouchPlay()
		}
	case !nowConnected && wasConnected:
		d.emit(Event{Kind: EventDisconnected})
	}
}

func (d *Device) send(m Msg) {
	if err := d.t.Transmit(m); err != nil {
		d.log.Debug("cec: transmit failed", "msg", m, "err", err)
	}
}

// OneTouchPlay wakes the TV and makes this device the active source (the
// TV switches to its input).
func (d *Device) OneTouchPlay() {
	d.mu.Lock()
	s := d.state
	d.active = true
	d.mu.Unlock()
	d.send(New(s.Logical, AddrTV, OpImageViewOn))
	d.send(New(s.Logical, AddrBroadcast, OpActiveSource, physOperands(s.Phys)...))
	d.emit(Event{Kind: EventActiveSource})
}

// StandbyTV asks the TV to go to standby.
func (d *Device) StandbyTV() {
	d.mu.Lock()
	s := d.state
	d.mu.Unlock()
	d.send(New(s.Logical, AddrTV, OpStandby))
}

// Handle processes one received message. Exposed for tests.
func (d *Device) Handle(m Msg) {
	if !m.HasOpcode {
		return
	}
	d.mu.Lock()
	s := d.state
	d.mu.Unlock()
	me := s.Logical

	switch m.Opcode {
	case OpUserControlPressed:
		if len(m.Operands) < 1 {
			return
		}
		a := Key(m.Operands[0])
		d.mu.Lock()
		prev, prevHeld := d.lastKey, d.keyHeld
		d.lastKey, d.keyHeld = a, true
		d.mu.Unlock()
		if prevHeld && prev != a {
			// A different key without a release in between: release the old one.
			d.emit(Event{Kind: EventKey, Key: prev, Pressed: false})
		}
		d.emit(Event{Kind: EventKey, Key: a, Pressed: true})

	case OpUserControlReleased:
		d.mu.Lock()
		a, held := d.lastKey, d.keyHeld
		d.keyHeld = false
		d.mu.Unlock()
		if held {
			d.emit(Event{Kind: EventKey, Key: a, Pressed: false})
		}

	case OpGiveOSDName:
		d.send(New(me, m.Initiator, OpSetOSDName, []byte(d.opts.OSDName)...))

	case OpGiveDevicePowerStatus:
		d.send(New(me, m.Initiator, OpReportPowerStatus, PowerOn))

	case OpMenuRequest:
		// Many TVs only forward remote keys while the menu is "activated".
		d.send(New(me, m.Initiator, OpMenuStatus, 0x00))

	case OpRequestActiveSource:
		d.mu.Lock()
		active := d.active
		d.mu.Unlock()
		if active {
			d.send(New(me, AddrBroadcast, OpActiveSource, physOperands(s.Phys)...))
		}

	case OpSetStreamPath:
		if p, ok := physFrom(m.Operands); ok && p == s.Phys {
			d.setActive(true)
			d.send(New(me, AddrBroadcast, OpActiveSource, physOperands(s.Phys)...))
		}

	case OpRoutingChange:
		if len(m.Operands) >= 4 {
			if p, ok := physFrom(m.Operands[2:]); ok {
				d.setActive(p == s.Phys)
			}
		}

	case OpRoutingInformation:
		if p, ok := physFrom(m.Operands); ok {
			d.setActive(p == s.Phys)
		}

	case OpActiveSource:
		if p, ok := physFrom(m.Operands); ok && p != s.Phys {
			d.setActive(false)
		}

	case OpStandby:
		d.setActive(false)
		d.emit(Event{Kind: EventStandby})

	case OpFeatureAbort, OpAbort, OpReportPowerStatus, OpReportPhysicalAddr,
		OpDeviceVendorID, OpCECVersion, OpSetOSDName, OpMenuStatus,
		OpInactiveSource, OpImageViewOn, OpTextViewOn, OpReportFeatures,
		OpVendorCommand, OpVendorCommandWithID, OpVendorRemoteButtonDown,
		OpVendorRemoteButtonUp, OpGivePhysicalAddr, OpGiveDeviceVendorID,
		OpGetCECVersion, OpGiveFeatures:
		// Informational, or answered by the kernel CEC core.

	default:
		if !m.Broadcast() && m.Destination == me {
			d.send(New(me, m.Initiator, OpFeatureAbort, m.Opcode, AbortUnrecognized))
		}
	}
}

func (d *Device) setActive(active bool) {
	d.mu.Lock()
	changed := d.active != active
	d.active = active
	d.mu.Unlock()
	if !changed {
		return
	}
	if active {
		d.emit(Event{Kind: EventActiveSource})
	} else {
		d.emit(Event{Kind: EventInactiveSource})
	}
}

// Active reports whether this device is the active source.
func (d *Device) Active() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.active
}

// maxOSDName is the longest OSD name CEC carries, in bytes.
const maxOSDName = 14

// truncateOSDName cuts s to at most maxOSDName bytes without splitting a
// UTF-8 character.
func truncateOSDName(s string) string {
	if len(s) <= maxOSDName {
		return s
	}
	n := maxOSDName
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
