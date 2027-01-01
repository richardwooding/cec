package cec

import (
	"bytes"
	"context"
	"slices"
	"sync"
	"testing"
	"unicode/utf8"
)

type fakeTransport struct {
	mu    sync.Mutex
	state State
	sent  []Msg
}

func (f *fakeTransport) Receive(ctx context.Context) (*Msg, *State, error) {
	<-ctx.Done()
	return nil, nil, ctx.Err()
}
func (f *fakeTransport) Transmit(m Msg) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, m)
	return nil
}
func (f *fakeTransport) State() State { return f.state }
func (f *fakeTransport) Close() error { return nil }

func (f *fakeTransport) take() []Msg {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.sent
	f.sent = nil
	return s
}

func newTestDevice(t *testing.T, opts Options) (*Device, *fakeTransport, chan Event) {
	t.Helper()
	ft := &fakeTransport{state: State{Phys: 0x1000, Logical: AddrPlayback1}}
	ev := make(chan Event, 32)
	d := NewDevice(ft, opts, ev, nil)
	d.onState(ft.state)
	return d, ft, ev
}

func drain(ch chan Event) []Event {
	var out []Event
	for {
		select {
		case e := <-ch:
			out = append(out, e)
		default:
			return out
		}
	}
}

// Frames as captured from a Samsung TV (initiator 0, us at 4).
func frame(t *testing.T, b ...byte) Msg {
	t.Helper()
	m, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	m := New(AddrPlayback1, AddrBroadcast, OpActiveSource, 0x10, 0x00)
	b, err := m.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if want := []byte{0x4f, 0x82, 0x10, 0x00}; !bytes.Equal(b, want) {
		t.Fatalf("encode = % x, want % x", b, want)
	}
	got, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	if got.Initiator != m.Initiator || got.Destination != m.Destination || got.Opcode != m.Opcode || !bytes.Equal(got.Operands, m.Operands) {
		t.Fatalf("round trip mismatch: %v vs %v", got, m)
	}
	if _, err := Decode(make([]byte, 17)); err == nil {
		t.Fatal("expected error for oversized frame")
	}
	if p, _ := Decode([]byte{0x04}); p.HasOpcode {
		t.Fatal("single byte frame is a poll")
	}
}

func TestPhysAddrString(t *testing.T) {
	if s := PhysAddr(0x1200).String(); s != "1.2.0.0" {
		t.Fatalf("got %s", s)
	}
}

func TestKeyPressRelease(t *testing.T) {
	d, _, ev := newTestDevice(t, Options{})
	drain(ev)
	d.Handle(frame(t, 0x04, OpUserControlPressed, 0x01)) // Up
	d.Handle(frame(t, 0x04, OpUserControlReleased))
	got := drain(ev)
	want := []Event{
		{Kind: EventKey, Key: KeyUp, Pressed: true},
		{Kind: EventKey, Key: KeyUp, Pressed: false},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// A Samsung TV sends Return as <Vendor Remote Button Down> 0x91 (seen on a
// 2020s Samsung 4K set), and sometimes no Up at all.
func TestSamsungVendorRemoteButtons(t *testing.T) {
	d, _, ev := newTestDevice(t, Options{})
	drain(ev)
	d.Handle(frame(t, 0x04, OpVendorRemoteButtonDown, 0x91))
	d.Handle(frame(t, 0x04, OpVendorRemoteButtonUp))
	d.Handle(frame(t, 0x04, OpVendorRemoteButtonDown, 0x91))
	d.Handle(frame(t, 0x04, OpUserControlPressed, 0x03)) // Left, no Up before it
	got := drain(ev)
	want := []Event{
		{Kind: EventKey, Key: KeyBack, Pressed: true},
		{Kind: EventKey, Key: KeyBack, Pressed: false},
		{Kind: EventKey, Key: KeyBack, Pressed: true},
		{Kind: EventKey, Key: KeyBack, Pressed: false},
		{Kind: EventKey, Key: KeyLeft, Pressed: true},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestKeyChangeWithoutReleaseReleasesPrevious(t *testing.T) {
	d, _, ev := newTestDevice(t, Options{})
	drain(ev)
	d.Handle(frame(t, 0x04, OpUserControlPressed, 0x03)) // Left
	d.Handle(frame(t, 0x04, OpUserControlPressed, 0x00)) // Select
	got := drain(ev)
	if len(got) != 3 || got[1].Key != KeyLeft || got[1].Pressed || got[2].Key != KeySelect {
		t.Fatalf("got %v", got)
	}
}

func TestRepliesToQueries(t *testing.T) {
	d, ft, _ := newTestDevice(t, Options{OSDName: "Living room"})
	ft.take()
	d.Handle(frame(t, 0x04, OpGiveOSDName))
	d.Handle(frame(t, 0x04, OpGiveDevicePowerStatus))
	d.Handle(frame(t, 0x04, OpMenuRequest, 0x02))
	sent := ft.take()
	if len(sent) != 3 {
		t.Fatalf("sent %v", sent)
	}
	if sent[0].Opcode != OpSetOSDName || string(sent[0].Operands) != "Living room" || sent[0].Destination != AddrTV {
		t.Errorf("bad OSD reply %v", sent[0])
	}
	if sent[1].Opcode != OpReportPowerStatus || sent[1].Operands[0] != PowerOn {
		t.Errorf("bad power reply %v", sent[1])
	}
	if sent[2].Opcode != OpMenuStatus || sent[2].Operands[0] != 0x00 {
		t.Errorf("bad menu reply %v", sent[2])
	}
}

func TestSetStreamPathMakesUsActive(t *testing.T) {
	d, ft, ev := newTestDevice(t, Options{})
	drain(ev)
	ft.take()
	d.Handle(frame(t, 0x0f, OpSetStreamPath, 0x10, 0x00))
	if !d.Active() {
		t.Fatal("expected active")
	}
	sent := ft.take()
	if len(sent) != 1 || sent[0].Opcode != OpActiveSource || !sent[0].Broadcast() {
		t.Fatalf("sent %v", sent)
	}
	// Another source takes over.
	d.Handle(frame(t, 0x8f, OpActiveSource, 0x20, 0x00))
	if d.Active() {
		t.Fatal("expected inactive")
	}
	got := drain(ev)
	if len(got) != 2 || got[0].Kind != EventActiveSource || got[1].Kind != EventInactiveSource {
		t.Fatalf("events %v", got)
	}
}

func TestStandbyEvent(t *testing.T) {
	d, _, ev := newTestDevice(t, Options{})
	drain(ev)
	d.Handle(frame(t, 0x0f, OpStandby))
	if got := drain(ev); len(got) != 1 || got[0].Kind != EventStandby {
		t.Fatalf("events %v", got)
	}
}

func TestUnknownDirectedOpcodeIsAborted(t *testing.T) {
	d, ft, _ := newTestDevice(t, Options{})
	ft.take()
	d.Handle(frame(t, 0x04, 0x33)) // Clear Analogue Timer: not supported
	sent := ft.take()
	if len(sent) != 1 || sent[0].Opcode != OpFeatureAbort || sent[0].Operands[0] != 0x33 {
		t.Fatalf("sent %v", sent)
	}
	d.Handle(frame(t, 0x0f, 0x33)) // broadcast: never abort
	if s := ft.take(); len(s) != 0 {
		t.Fatalf("aborted a broadcast: %v", s)
	}
}

func TestWakeTVOnConnect(t *testing.T) {
	ft := &fakeTransport{state: State{Phys: InvalidPhysAddr, Logical: AddrUnregistered}}
	ev := make(chan Event, 8)
	d := NewDevice(ft, Options{WakeTV: true}, ev, nil)
	d.onState(ft.state)
	if s := ft.take(); len(s) != 0 {
		t.Fatalf("sent while disconnected: %v", s)
	}
	d.onState(State{Phys: 0x1000, Logical: AddrPlayback1})
	sent := ft.take()
	// One Touch Play, then the audio system and TV vendor queries.
	if len(sent) != 4 || sent[0].Opcode != OpImageViewOn || sent[1].Opcode != OpActiveSource ||
		sent[2].Opcode != OpGiveSystemAudioModeStatus || sent[3].Opcode != OpGiveDeviceVendorID {
		t.Fatalf("sent %v", sent)
	}
}

func TestTruncateOSDName(t *testing.T) {
	tests := []struct{ in, want string }{
		{"", ""},
		{"Living room", "Living room"},
		{"exactly14bytes", "exactly14bytes"},
		{"fifteen bytes!!", "fifteen bytes!"},
		// ü (2 bytes) at offsets 13-14 would be split: drop it.
		{"Wohnzimmer Feü", "Wohnzimmer Fe"},
		{"aääääääää", "aääääää"},
		// Cut falls exactly after a whole multi-byte character: keep it.
		{"Wohnzimmer Fü!", "Wohnzimmer Fü"},
		{"ääääääää", "äääääää"},
		// 4-byte emoji at offsets 12-15.
		{"Living room 🎬", "Living room "},
	}
	for _, tt := range tests {
		got := truncateOSDName(tt.in)
		if got != tt.want {
			t.Errorf("truncateOSDName(%q) = %q, want %q", tt.in, got, tt.want)
		}
		if len(got) > maxOSDName || !utf8.ValidString(got) {
			t.Errorf("truncateOSDName(%q) = %q: too long or invalid UTF-8", tt.in, got)
		}
	}
}

func TestOSDNameTruncatedOnRuneBoundary(t *testing.T) {
	d, ft, _ := newTestDevice(t, Options{OSDName: "Wohnzimmer Feü"})
	ft.take()
	d.Handle(frame(t, 0x04, OpGiveOSDName))
	sent := ft.take()
	if len(sent) != 1 || string(sent[0].Operands) != "Wohnzimmer Fe" {
		t.Fatalf("sent %+v", sent)
	}
}
