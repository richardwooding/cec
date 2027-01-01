package cec

import (
	"bytes"
	"testing"
)

// checkVolumeFrames checks that sent is exactly a pressed/released pair
// for key from us to to.
func checkVolumeFrames(t *testing.T, sent []Msg, key Key, to LogicalAddr) {
	t.Helper()
	if len(sent) != 2 {
		t.Fatalf("sent %v, want a pressed and a released frame", sent)
	}
	p, r := sent[0], sent[1]
	if p.Initiator != AddrPlayback1 || p.Destination != to || !p.HasOpcode ||
		p.Opcode != OpUserControlPressed || !bytes.Equal(p.Operands, []byte{byte(key)}) {
		t.Errorf("pressed frame %v, want 4->%X op=44 %02x", p, to, byte(key))
	}
	if r.Initiator != AddrPlayback1 || r.Destination != to || !r.HasOpcode ||
		r.Opcode != OpUserControlReleased || len(r.Operands) != 0 {
		t.Errorf("released frame %v, want 4->%X op=45", r, to)
	}
	// And the wire bytes.
	pb, _ := p.Encode()
	rb, _ := r.Encode()
	hdr := byte(AddrPlayback1)<<4 | byte(to)
	if !bytes.Equal(pb, []byte{hdr, 0x44, byte(key)}) || !bytes.Equal(rb, []byte{hdr, 0x45}) {
		t.Errorf("wire % x / % x", pb, rb)
	}
}

var volumeMethods = []struct {
	name string
	call func(*Device)
	key  Key
}{
	{"VolumeUp", (*Device).VolumeUp, KeyVolumeUp},
	{"VolumeDown", (*Device).VolumeDown, KeyVolumeDown},
	{"Mute", (*Device).Mute, KeyMute},
}

func TestVolumeKeyCodes(t *testing.T) {
	if KeyVolumeUp != 0x41 || KeyVolumeDown != 0x42 || KeyMute != 0x43 {
		t.Fatal("volume key codes changed")
	}
}

func TestVolumeAutoTargetsTVWithoutAudioSystem(t *testing.T) {
	d, ft, _ := newTestDevice(t, Options{})
	ft.take()
	if d.AudioSystemPresent() {
		t.Fatal("audio system present before any message from 5")
	}
	for _, m := range volumeMethods {
		t.Run(m.name, func(t *testing.T) {
			m.call(d)
			checkVolumeFrames(t, ft.take(), m.key, AddrTV)
		})
	}
}

func TestVolumeAutoTargetsAudioSystemAfterMessageFrom5(t *testing.T) {
	for _, tc := range []struct {
		name  string
		frame []byte
	}{
		{"System Audio Mode Status", []byte{0x54, OpSystemAudioModeStatus, 0x01}},
		{"Set System Audio Mode broadcast", []byte{0x5f, OpSetSystemAudioMode, 0x01}},
		{"Report Physical Address broadcast", []byte{0x5f, OpReportPhysicalAddr, 0x11, 0x00, 0x05}},
		{"Active Source broadcast", []byte{0x5f, OpActiveSource, 0x11, 0x00}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, ft, _ := newTestDevice(t, Options{})
			ft.take()
			d.Handle(frame(t, tc.frame...))
			if !d.AudioSystemPresent() {
				t.Fatal("audio system not marked present")
			}
			if s := ft.take(); len(s) != 0 {
				t.Fatalf("replied to %v: %v", tc.name, s)
			}
			for _, m := range volumeMethods {
				m.call(d)
				checkVolumeFrames(t, ft.take(), m.key, AddrAudioSystem)
			}
		})
	}
}

func TestMessageFromOthersDoesNotMarkAudioSystem(t *testing.T) {
	d, _, _ := newTestDevice(t, Options{})
	d.Handle(frame(t, 0x0f, OpActiveSource, 0x00, 0x00))
	d.Handle(frame(t, 0x8f, OpReportPhysicalAddr, 0x20, 0x00, 0x04))
	if d.AudioSystemPresent() {
		t.Fatal("audio system marked present by a message from another address")
	}
}

func TestAudioSystemQueryOnConnect(t *testing.T) {
	ft := &fakeTransport{state: State{Phys: InvalidPhysAddr, Logical: AddrUnregistered}}
	d := NewDevice(ft, Options{}, make(chan Event, 8), nil)
	d.onState(ft.state)
	if s := ft.take(); len(s) != 0 {
		t.Fatalf("sent while disconnected: %v", s)
	}
	d.onState(State{Phys: 0x1000, Logical: AddrPlayback1})
	want := New(AddrPlayback1, AddrAudioSystem, OpGiveSystemAudioModeStatus)
	sent := ft.take()
	// The TV vendor query follows (see vendor_test.go).
	if len(sent) != 2 || sent[0].Initiator != want.Initiator || sent[0].Destination != want.Destination ||
		sent[0].Opcode != want.Opcode || len(sent[0].Operands) != 0 {
		t.Fatalf("sent %v, want %v", sent, want)
	}
	// Each time it becomes connected, not on every state report.
	d.onState(State{Phys: 0x1000, Logical: AddrPlayback1})
	if s := ft.take(); len(s) != 0 {
		t.Fatalf("queried again while still connected: %v", s)
	}
	d.onState(State{Phys: InvalidPhysAddr, Logical: AddrPlayback1})
	d.onState(State{Phys: 0x1000, Logical: AddrPlayback1})
	if s := ft.take(); len(s) != 2 || s[0].Opcode != OpGiveSystemAudioModeStatus {
		t.Fatalf("on reconnect sent %v", s)
	}
}

func TestDisconnectClearsAudioSystem(t *testing.T) {
	d, ft, _ := newTestDevice(t, Options{})
	d.Handle(frame(t, 0x54, OpSystemAudioModeStatus, 0x01))
	if !d.AudioSystemPresent() {
		t.Fatal("not present after reply")
	}
	d.onState(State{Phys: InvalidPhysAddr, Logical: AddrPlayback1})
	if d.AudioSystemPresent() {
		t.Fatal("still present after disconnect")
	}
	d.onState(State{Phys: 0x1000, Logical: AddrPlayback1})
	ft.take()
	d.VolumeUp()
	checkVolumeFrames(t, ft.take(), KeyVolumeUp, AddrTV)
}

func TestVolumeTargetOverrides(t *testing.T) {
	for _, tc := range []struct {
		target      VolumeTarget
		audioSystem bool
		want        LogicalAddr
	}{
		{VolumeTargetTV, false, AddrTV},
		{VolumeTargetTV, true, AddrTV},
		{VolumeTargetAudioSystem, false, AddrAudioSystem},
		{VolumeTargetAudioSystem, true, AddrAudioSystem},
	} {
		d, ft, _ := newTestDevice(t, Options{VolumeTarget: tc.target})
		if tc.audioSystem {
			d.Handle(frame(t, 0x54, OpSystemAudioModeStatus, 0x01))
		}
		ft.take()
		for _, m := range volumeMethods {
			m.call(d)
			checkVolumeFrames(t, ft.take(), m.key, tc.want)
		}
	}
}

func TestVolumeTargetString(t *testing.T) {
	for v, want := range map[VolumeTarget]string{
		VolumeTargetAuto: "auto", VolumeTargetTV: "tv", VolumeTargetAudioSystem: "audio_system", 7: "VolumeTarget(7)",
	} {
		if got := v.String(); got != want {
			t.Errorf("%d.String() = %q, want %q", int(v), got, want)
		}
	}
}

// Volume keys received from the TV are still delivered as key events.
func TestReceivedVolumeKeysStillEvents(t *testing.T) {
	d, ft, ev := newTestDevice(t, Options{})
	drain(ev)
	ft.take()
	d.Handle(frame(t, 0x04, OpUserControlPressed, byte(KeyVolumeUp)))
	d.Handle(frame(t, 0x04, OpUserControlReleased))
	got := drain(ev)
	if len(got) != 2 || got[0].Key != KeyVolumeUp || !got[0].Pressed || got[1].Pressed {
		t.Fatalf("events %v", got)
	}
	if s := ft.take(); len(s) != 0 {
		t.Fatalf("sent %v", s)
	}
}
