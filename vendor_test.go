package cec

import (
	"errors"
	"slices"
	"testing"
)

// vendorTransport is a fakeTransport with SetVendorID.
type vendorTransport struct {
	fakeTransport
	setCalls []uint32
	err      error
}

func (v *vendorTransport) SetVendorID(id uint32) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.setCalls = append(v.setCalls, id)
	return v.err
}

func (v *vendorTransport) calls() []uint32 {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.setCalls)
}

// vendorFrame is the TV's <Device Vendor ID> broadcast for v.
func vendorFrame(t *testing.T, v uint32) Msg {
	return frame(t, 0x0f, OpDeviceVendorID, byte(v>>16), byte(v>>8), byte(v))
}

// newVendorDevice is a connected Device whose TV has reported vendor v
// (none if v is 0), with the connect traffic and events drained.
func newVendorDevice(t *testing.T, v uint32, opts Options) (*Device, *fakeTransport, chan Event) {
	t.Helper()
	d, ft, ev := newTestDevice(t, opts)
	if v != 0 {
		d.Handle(vendorFrame(t, v))
	}
	ft.take()
	drain(ev)
	return d, ft, ev
}

func sameMsgs(a, b []Msg) bool {
	return slices.EqualFunc(a, b, func(x, y Msg) bool {
		return x.Initiator == y.Initiator && x.Destination == y.Destination &&
			x.HasOpcode == y.HasOpcode && x.Opcode == y.Opcode && slices.Equal(x.Operands, y.Operands)
	})
}

func checkSent(t *testing.T, got []Msg, want ...Msg) {
	t.Helper()
	if !sameMsgs(got, want) {
		t.Fatalf("sent %v, want %v", got, want)
	}
}

func TestVendorQueryOnConnect(t *testing.T) {
	ft := &fakeTransport{state: State{Phys: InvalidPhysAddr, Logical: AddrUnregistered}}
	d := NewDevice(ft, Options{}, make(chan Event, 8), nil)
	d.onState(ft.state)
	d.onState(State{Phys: 0x1000, Logical: AddrPlayback1})
	checkSent(t, ft.take(),
		New(AddrPlayback1, AddrAudioSystem, OpGiveSystemAudioModeStatus),
		New(AddrPlayback1, AddrTV, OpGiveDeviceVendorID))
}

func TestTVVendorID(t *testing.T) {
	d, ft, _ := newTestDevice(t, Options{})
	if _, ok := d.TVVendorID(); ok {
		t.Fatal("vendor known before the TV reported it")
	}
	// From another device: not the TV's.
	d.Handle(frame(t, 0x5f, OpDeviceVendorID, 0x00, 0xe0, 0x91))
	if _, ok := d.TVVendorID(); ok {
		t.Fatal("vendor taken from logical address 5")
	}
	// Too short.
	d.Handle(frame(t, 0x0f, OpDeviceVendorID, 0x00, 0xe0))
	if _, ok := d.TVVendorID(); ok {
		t.Fatal("vendor taken from a short message")
	}
	d.Handle(frame(t, 0x04, OpDeviceVendorID, 0x00, 0xe0, 0x91)) // the reply to our query
	if v, ok := d.TVVendorID(); !ok || v != VendorLG {
		t.Fatalf("TVVendorID() = %#x, %v, want LG", v, ok)
	}
	if s := ft.take(); len(s) != 2 { // only the connect queries
		t.Fatalf("sent %v", s)
	}
	// Forgotten on disconnect.
	d.onState(State{Phys: InvalidPhysAddr, Logical: AddrUnregistered})
	if _, ok := d.TVVendorID(); ok {
		t.Fatal("vendor still known after disconnect")
	}
}

func TestToshibaVendorKeys(t *testing.T) {
	// No TV-vendor check: the message names its vendor.
	d, ft, ev := newVendorDevice(t, 0, Options{})
	d.Handle(frame(t, 0x04, OpVendorCommandWithID, 0x00, 0x00, 0x39, 0x44, 0x10))
	d.Handle(frame(t, 0x04, OpVendorCommandWithID, 0x00, 0x00, 0x39, 0x45))
	d.Handle(frame(t, 0x04, OpVendorCommandWithID, 0x00, 0x00, 0x39, 0x44, 0x11))
	d.Handle(frame(t, 0x04, OpVendorCommandWithID, 0x00, 0x00, 0x39, 0x45))
	want := []Event{
		{Kind: EventKey, Key: KeyTopMenu, Pressed: true},
		{Kind: EventKey, Key: KeyTopMenu, Pressed: false},
		{Kind: EventKey, Key: KeyDVDMenu, Pressed: true},
		{Kind: EventKey, Key: KeyDVDMenu, Pressed: false},
	}
	if got := drain(ev); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	// Other keys, wrong lengths and other vendors' IDs are ignored, and
	// vendor commands are never feature-aborted.
	for _, f := range [][]byte{
		{0x04, OpVendorCommandWithID, 0x00, 0x00, 0x39, 0x44, 0x01},
		{0x04, OpVendorCommandWithID, 0x00, 0x00, 0x39, 0x44, 0x10, 0x00},
		{0x04, OpVendorCommandWithID, 0x00, 0x00, 0x39, 0x44},
		{0x04, OpVendorCommandWithID, 0x00, 0x00, 0x39},
		{0x04, OpVendorCommandWithID, 0x00, 0x00, 0xf0, 0x44, 0x10},
		{0x04, OpVendorCommandWithID, 0x00, 0x80, 0x45, 0x44, 0x10},
	} {
		d.Handle(frame(t, f...))
	}
	if got := drain(ev); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
	if s := ft.take(); len(s) != 0 {
		t.Fatalf("sent %v", s)
	}
	if KeyTopMenu.String() != "MediaTopMenu" || KeyDVDMenu.String() != "MediaContextMenu" {
		t.Errorf("names %q %q", KeyTopMenu, KeyDVDMenu)
	}
}

func TestPhilipsRepeats(t *testing.T) {
	d, _, ev := newVendorDevice(t, VendorPhilips, Options{})
	press := func(k Key) { d.Handle(frame(t, 0x04, OpUserControlPressed, byte(k))) }
	release := func() { d.Handle(frame(t, 0x04, OpUserControlReleased)) }

	// Held navigation, digit, colour and Exit keys: a release before each repeat.
	for _, k := range []Key{KeyUp, KeyLeftDown, Key5, KeyBlue, KeyF5, KeyExit} {
		press(k)
		press(k)
		release()
		want := []Event{
			{Kind: EventKey, Key: k, Pressed: true},
			{Kind: EventKey, Key: k, Pressed: false},
			{Kind: EventKey, Key: k, Pressed: true},
			{Kind: EventKey, Key: k, Pressed: false},
		}
		if got := drain(ev); !slices.Equal(got, want) {
			t.Fatalf("%v: got %v, want %v", k, got, want)
		}
	}
	// Any other key: repeats are dropped (Info "sticks" on a Philips).
	for _, k := range []Key{KeyDisplayInfo, KeyPlay, KeyRootMenu, KeyBack} {
		press(k)
		press(k)
		press(k)
		release()
		want := []Event{
			{Kind: EventKey, Key: k, Pressed: true},
			{Kind: EventKey, Key: k, Pressed: false},
		}
		if got := drain(ev); !slices.Equal(got, want) {
			t.Fatalf("%v: got %v, want %v", k, got, want)
		}
	}
	// After a release the same key is a new press.
	press(KeyPlay)
	release()
	press(KeyPlay)
	release()
	if got := drain(ev); len(got) != 4 {
		t.Fatalf("got %v", got)
	}
}

// Other TVs keep the plain behaviour: a repeated press is another press event.
func TestRepeatsUnchangedForOtherTVs(t *testing.T) {
	for _, v := range []uint32{0, VendorSamsung, VendorLG} {
		d, _, ev := newVendorDevice(t, v, Options{})
		d.Handle(frame(t, 0x04, OpUserControlPressed, byte(KeyDisplayInfo)))
		d.Handle(frame(t, 0x04, OpUserControlPressed, byte(KeyDisplayInfo)))
		d.Handle(frame(t, 0x04, OpUserControlPressed, byte(KeyUp)))
		d.Handle(frame(t, 0x04, OpUserControlPressed, byte(KeyUp)))
		want := []Event{
			{Kind: EventKey, Key: KeyDisplayInfo, Pressed: true},
			{Kind: EventKey, Key: KeyDisplayInfo, Pressed: true},
			{Kind: EventKey, Key: KeyDisplayInfo, Pressed: false},
			{Kind: EventKey, Key: KeyUp, Pressed: true},
			{Kind: EventKey, Key: KeyUp, Pressed: true},
		}
		if got := drain(ev); !slices.Equal(got, want) {
			t.Fatalf("vendor %#x: got %v, want %v", v, got, want)
		}
	}
}

func TestLGSimpLink(t *testing.T) {
	d, ft, ev := newVendorDevice(t, VendorLG, Options{})
	us := physOperands(0x1000)

	d.Handle(frame(t, 0x04, OpVendorCommand, 0x01))
	checkSent(t, ft.take(), New(AddrPlayback1, AddrTV, OpVendorCommand, 0x02, 0x05))

	d.Handle(frame(t, 0x04, OpVendorCommand, 0x04, 0x01))
	checkSent(t, ft.take(), New(AddrPlayback1, AddrTV, OpVendorCommand, 0x05, 0x01))

	d.Handle(frame(t, 0x04, OpVendorCommand, 0x0b))
	d.Handle(frame(t, 0x04, OpVendorCommand, 0xa0))
	checkSent(t, ft.take(),
		New(AddrPlayback1, AddrTV, OpReportPowerStatus, PowerOn),
		New(AddrPlayback1, AddrTV, OpReportPowerStatus, PowerOn))

	if d.Active() {
		t.Fatal("active before power on")
	}
	d.Handle(frame(t, 0x04, OpVendorCommand, 0x03, 0x00))
	checkSent(t, ft.take(), New(AddrPlayback1, AddrBroadcast, OpActiveSource, us...))
	if !d.Active() {
		t.Fatal("not active after the TV's power on")
	}
	if got := drain(ev); !slices.Equal(got, []Event{{Kind: EventActiveSource}}) {
		t.Fatalf("events %v", got)
	}

	// Broadcast init, connect and power-status requests have no one to
	// answer for; unknown commands, wrong lengths and other initiators
	// are ignored.
	for _, f := range [][]byte{
		{0x0f, OpVendorCommand, 0x01},
		{0x0f, OpVendorCommand, 0x04, 0x01},
		{0x0f, OpVendorCommand, 0xa0},
		{0x04, OpVendorCommand, 0x01, 0x00},
		{0x04, OpVendorCommand, 0x04},
		{0x04, OpVendorCommand, 0x42},
		{0x54, OpVendorCommand, 0x01},
	} {
		d.Handle(frame(t, f...))
	}
	if s := ft.take(); len(s) != 0 {
		t.Fatalf("sent %v", s)
	}
}

func TestPanasonicCapabilities(t *testing.T) {
	caps := []byte{0x10, 0x02, 0xff, 0xff, 0x00, 0x05, 0x05, 0x45, 0x55, 0x5c, 0x58, 0x32}
	us := physOperands(0x1000)
	d, ft, _ := newVendorDevice(t, VendorPanasonic, Options{})

	d.Handle(frame(t, 0x04, OpVendorCommand, 0x10, 0x01, 0x05))
	checkSent(t, ft.take(), New(AddrPlayback1, AddrTV, OpVendorCommand, caps...))

	// Power-up broadcast: capabilities, and Active Source only while active.
	d.Handle(frame(t, 0x0f, OpVendorCommandWithID, 0x00, 0x80, 0x45, 0x20, 0x00))
	checkSent(t, ft.take(), New(AddrPlayback1, AddrTV, OpVendorCommand, caps...))

	d.OneTouchPlay()
	ft.take()
	d.Handle(frame(t, 0x0f, OpVendorCommandWithID, 0x00, 0x80, 0x45, 0x20, 0x00))
	checkSent(t, ft.take(),
		New(AddrPlayback1, AddrTV, OpVendorCommand, caps...),
		New(AddrPlayback1, AddrBroadcast, OpActiveSource, us...))
	d.Handle(frame(t, 0x04, OpVendorCommand, 0x10, 0x01, 0x03))
	checkSent(t, ft.take(),
		New(AddrPlayback1, AddrTV, OpVendorCommand, caps...),
		New(AddrPlayback1, AddrBroadcast, OpActiveSource, us...))

	for _, f := range [][]byte{
		{0x0f, OpVendorCommand, 0x10, 0x01, 0x05},                         // broadcast
		{0x04, OpVendorCommand, 0x10, 0x01},                               // short
		{0x04, OpVendorCommand, 0x10, 0x02, 0x05},                         // not a request
		{0x0f, OpVendorCommandWithID, 0x00, 0x80, 0x45, 0x20, 0x01},       // powered down
		{0x04, OpVendorCommandWithID, 0x00, 0x80, 0x45, 0x20, 0x00},       // not broadcast
		{0x5f, OpVendorCommandWithID, 0x00, 0x80, 0x45, 0x20, 0x00},       // not the TV
		{0x0f, OpVendorCommandWithID, 0x00, 0xe0, 0x91, 0x20, 0x00},       // LG's ID
		{0x54, OpVendorCommand, 0x10, 0x01, 0x05},                         // not the TV
		{0x04, OpVendorCommandWithID, 0x00, 0x80, 0x45},                   // nothing after the ID
		{0x04, OpVendorCommandWithID, 0x00, 0x80},                         // short ID
		{0x0f, OpVendorCommandWithID, 0x00, 0x80, 0x45, 0x06, 0x05},       // VL_UNKNOWN1: ignored
		{0x04, OpVendorCommand, 0x10, 0x01, 0x05, 0x00},                   // long
		{0x04, OpVendorCommand, 0x01},                                     // LG init
		{0x04, OpVendorCommand, 0x03, 0x00},                               // LG power on
		{0x04, OpVendorCommandWithID, 0x00, 0x80, 0x45, 0x44, 0x10},       // Toshiba keys, Panasonic ID
		{0x0f, OpVendorCommandWithID, 0x00, 0x80, 0x45, 0x20},             // short power change
		{0x04, OpVendorCommandWithID, 0x00, 0x80, 0x45, 0x20, 0x00, 0x00}, // directed
		{0x0f, OpVendorCommandWithID, 0x00, 0x80, 0x44, 0x20, 0x00},       // wrong ID
		{0x0f, OpVendorCommandWithID, 0x00, 0x80, 0x45, 0x21, 0x00},       // not a power change
		{0x04, OpVendorCommand, 0x11, 0x01, 0x05},                         // not a request
		{0x04, OpVendorCommandWithID},                                     // empty
		{0x0f, OpVendorCommandWithID, 0x00, 0x80, 0x45, 0x20, 0x00, 0x00}, // long power change: answered
	} {
		d.Handle(frame(t, f...))
	}
	// Only the last one (a power-up with a trailing byte) is answered.
	checkSent(t, ft.take(),
		New(AddrPlayback1, AddrTV, OpVendorCommand, caps...),
		New(AddrPlayback1, AddrBroadcast, OpActiveSource, us...))
}

// The LG and Panasonic replies need the TV to have reported that vendor.
func TestVendorRepliesOnlyForThatTV(t *testing.T) {
	lg := [][]byte{
		{0x04, OpVendorCommand, 0x01},
		{0x04, OpVendorCommand, 0x04, 0x01},
		{0x04, OpVendorCommand, 0x03, 0x00},
		{0x04, OpVendorCommand, 0x0b},
		{0x04, OpVendorCommand, 0xa0},
	}
	panasonic := [][]byte{
		{0x04, OpVendorCommand, 0x10, 0x01, 0x05},
		{0x0f, OpVendorCommandWithID, 0x00, 0x80, 0x45, 0x20, 0x00},
	}
	for _, c := range []struct {
		tv     uint32
		frames [][]byte
	}{
		{0, lg}, {VendorSamsung, lg}, {VendorPanasonic, lg}, {VendorPhilips, lg},
		{0, panasonic}, {VendorSamsung, panasonic}, {VendorLG, panasonic}, {VendorToshiba, panasonic},
	} {
		d, ft, ev := newVendorDevice(t, c.tv, Options{})
		for _, f := range c.frames {
			d.Handle(frame(t, f...))
		}
		if s := ft.take(); len(s) != 0 {
			t.Errorf("TV vendor %#x: sent %v", c.tv, s)
		}
		if got := drain(ev); len(got) != 0 {
			t.Errorf("TV vendor %#x: events %v", c.tv, got)
		}
		if d.Active() {
			t.Errorf("TV vendor %#x: became active", c.tv)
		}
	}
}

func newMatchDevice(t *testing.T, opts Options) (*Device, *vendorTransport, chan Event) {
	t.Helper()
	vt := &vendorTransport{fakeTransport: fakeTransport{state: State{Phys: 0x1000, Logical: AddrPlayback1}}}
	ev := make(chan Event, 32)
	d := NewDevice(vt, opts, ev, nil)
	d.onState(vt.state)
	vt.take()
	drain(ev)
	return d, vt, ev
}

func TestMatchTVVendor(t *testing.T) {
	d, vt, ev := newMatchDevice(t, Options{MatchTVVendor: true, WakeTV: true})
	d.Handle(vendorFrame(t, VendorLG))
	if got := vt.calls(); !slices.Equal(got, []uint32{VendorLG}) {
		t.Fatalf("SetVendorID calls %#x, want LG", got)
	}
	// The re-claim drops the address and claims it again: no disconnect,
	// no connect, no second One Touch Play, and the vendor is kept.
	d.onState(State{Phys: 0x1000, Logical: AddrUnregistered})
	d.onState(State{Phys: 0x1000, Logical: AddrPlayback1})
	if got := drain(ev); len(got) != 0 {
		t.Fatalf("events during the re-claim: %v", got)
	}
	if s := vt.take(); len(s) != 0 {
		t.Fatalf("sent during the re-claim: %v", s)
	}
	if v, ok := d.TVVendorID(); !ok || v != VendorLG {
		t.Fatalf("TVVendorID() = %#x, %v after the re-claim", v, ok)
	}
	// The kernel answers the same vendor again: no second re-claim.
	d.Handle(vendorFrame(t, VendorLG))
	if got := vt.calls(); len(got) != 1 {
		t.Fatalf("SetVendorID calls %#x", got)
	}
	// A real unplug during a later re-claim is still reported.
	d.Handle(vendorFrame(t, VendorPanasonic))
	d.onState(State{Phys: InvalidPhysAddr, Logical: AddrUnregistered})
	if got := drain(ev); !slices.Equal(got, []Event{{Kind: EventDisconnected}}) {
		t.Fatalf("events %v", got)
	}
	// After reconnecting to the LG TV again, it is claimed again.
	d.onState(State{Phys: 0x1000, Logical: AddrPlayback1})
	d.Handle(vendorFrame(t, VendorLG))
	if got := vt.calls(); !slices.Equal(got, []uint32{VendorLG, VendorPanasonic, VendorLG}) {
		t.Fatalf("SetVendorID calls %#x", got)
	}
}

func TestMatchTVVendorOnlyImitatedBrands(t *testing.T) {
	for _, v := range []uint32{VendorLG, VendorPanasonic, VendorToshiba, VendorPhilips} {
		d, vt, _ := newMatchDevice(t, Options{MatchTVVendor: true})
		d.Handle(vendorFrame(t, v))
		if got := vt.calls(); !slices.Equal(got, []uint32{v}) {
			t.Errorf("vendor %#x: SetVendorID calls %#x", v, got)
		}
	}
	for _, v := range []uint32{VendorSamsung, 0x080046 /* Sony */, 0x123456} {
		d, vt, _ := newMatchDevice(t, Options{MatchTVVendor: true})
		d.Handle(vendorFrame(t, v))
		if got := vt.calls(); len(got) != 0 {
			t.Errorf("vendor %#x: SetVendorID calls %#x", v, got)
		}
	}
}

func TestMatchTVVendorOffByDefault(t *testing.T) {
	d, vt, _ := newMatchDevice(t, Options{})
	d.Handle(vendorFrame(t, VendorLG))
	if got := vt.calls(); len(got) != 0 {
		t.Fatalf("SetVendorID calls %#x without MatchTVVendor", got)
	}
	if s := vt.take(); len(s) != 0 {
		t.Fatalf("sent %v", s)
	}
}

func TestMatchTVVendorError(t *testing.T) {
	d, vt, ev := newMatchDevice(t, Options{MatchTVVendor: true})
	vt.err = errors.New("busy")
	d.Handle(vendorFrame(t, VendorLG))
	// Not re-claiming: a lost address is a disconnect as usual.
	d.onState(State{Phys: 0x1000, Logical: AddrUnregistered})
	if got := drain(ev); !slices.Equal(got, []Event{{Kind: EventDisconnected}}) {
		t.Fatalf("events %v", got)
	}
	// And it tries again next time.
	vt.err = nil
	d.onState(State{Phys: 0x1000, Logical: AddrPlayback1})
	d.Handle(vendorFrame(t, VendorLG))
	if got := vt.calls(); len(got) != 2 {
		t.Fatalf("SetVendorID calls %#x", got)
	}
}

// A transport without SetVendorID: the option does nothing (and logs).
func TestMatchTVVendorWithoutSetter(t *testing.T) {
	d, ft, ev := newVendorDevice(t, 0, Options{MatchTVVendor: true})
	d.Handle(vendorFrame(t, VendorLG))
	d.onState(State{Phys: 0x1000, Logical: AddrUnregistered})
	if got := drain(ev); !slices.Equal(got, []Event{{Kind: EventDisconnected}}) {
		t.Fatalf("events %v", got)
	}
	if s := ft.take(); len(s) != 0 {
		t.Fatalf("sent %v", s)
	}
}

func TestVendorName(t *testing.T) {
	for v, want := range map[uint32]string{VendorLG: "LG", VendorSamsung: "Samsung", 0x080046: "0x080046"} {
		if got := vendorName(v); got != want {
			t.Errorf("vendorName(%#x) = %q, want %q", v, got, want)
		}
	}
}
