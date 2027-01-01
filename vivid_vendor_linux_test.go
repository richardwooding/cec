//go:build linux

package cec

// vivid integration tests for the TV-brand quirks (vendor.go). The TV
// emulator claims its address with a vendor ID, so the kernel on the TV's
// adapter answers the Device's <Give Device Vendor ID> with it.

import (
	"testing"
	"time"
)

const vividRestoreTimeout = 10 * time.Second

// waitTVVendor waits until the Device has learned the TV's vendor ID.
func (p *player) waitTVVendor(want uint32) {
	p.t.Helper()
	deadline := time.Now().Add(vividTimeout)
	for {
		if v, ok := p.dev.TVVendorID(); ok {
			if v != want {
				p.t.Fatalf("TVVendorID() = %#x, want %#x", v, want)
			}
			return
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("TV vendor not known within %v", vividTimeout)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The Device asks for the TV's vendor on connect; with no vendor ID the
// TV's kernel feature-aborts, and the vendor stays unknown.
func TestVividTVVendorID(t *testing.T) {
	e := requireVivid(t)
	tv := openTVVendor(t, e.tv, VendorLG)
	p := startPlayer(t, e, Options{})
	p.waitTVVendor(VendorLG)
	tv.sync(AddrPlayback1)
}

func TestVividTVVendorNone(t *testing.T) {
	e := requireVivid(t)
	tv := openTV(t, e.tv)
	p := startPlayer(t, e, Options{})
	tv.sync(AddrPlayback1)
	// The query and the TV kernel's Feature Abort are both done by the
	// time a second round trip completes.
	tv.sync(AddrPlayback1)
	if v, ok := p.dev.TVVendorID(); ok {
		t.Fatalf("TVVendorID() = %#x with a TV that has none", v)
	}
}

func TestVividToshibaKeys(t *testing.T) {
	e := requireVivid(t)
	tv := openTVVendor(t, e.tv, VendorToshiba)
	p := startPlayer(t, e, Options{})

	for _, c := range []struct {
		code byte
		key  Key
	}{{0x10, KeyTopMenu}, {0x11, KeyDVDMenu}} {
		tv.transmit(New(AddrTV, AddrPlayback1, OpVendorCommandWithID, 0x00, 0x00, 0x39, 0x44, c.code))
		if ev := p.waitEvent(EventKey); ev.Key != c.key || !ev.Pressed {
			t.Fatalf("got %+v, want %v pressed", ev, c.key)
		}
		tv.transmit(New(AddrTV, AddrPlayback1, OpVendorCommandWithID, 0x00, 0x00, 0x39, 0x45))
		if ev := p.waitEvent(EventKey); ev.Key != c.key || ev.Pressed {
			t.Fatalf("got %+v, want %v released", ev, c.key)
		}
	}
}

func TestVividLGSimpLink(t *testing.T) {
	e := requireVivid(t)
	tv := openTVVendor(t, e.tv, VendorLG)
	p := startPlayer(t, e, Options{})
	p.waitTVVendor(VendorLG)

	tv.transmit(New(AddrTV, AddrPlayback1, OpVendorCommand, 0x01))
	tv.expect(vividTimeout, "SimpLink init ack", isMsg(AddrPlayback1, AddrTV, OpVendorCommand, []byte{0x02, 0x05}))

	tv.transmit(New(AddrTV, AddrPlayback1, OpVendorCommand, 0x04, 0x01))
	tv.expect(vividTimeout, "SimpLink device mode", isMsg(AddrPlayback1, AddrTV, OpVendorCommand, []byte{0x05, 0x01}))

	tv.transmit(New(AddrTV, AddrPlayback1, OpVendorCommand, 0x03, 0x00))
	tv.expect(vividTimeout, "Active Source after power on",
		isMsg(AddrPlayback1, AddrBroadcast, OpActiveSource, physOperands(vividPhys)))
	p.waitEvent(EventActiveSource)
}

func TestVividPanasonicCapabilities(t *testing.T) {
	e := requireVivid(t)
	tv := openTVVendor(t, e.tv, VendorPanasonic)
	p := startPlayer(t, e, Options{})
	p.waitTVVendor(VendorPanasonic)

	caps := []byte{0x10, 0x02, 0xff, 0xff, 0x00, 0x05, 0x05, 0x45, 0x55, 0x5c, 0x58, 0x32}
	tv.transmit(New(AddrTV, AddrPlayback1, OpVendorCommand, 0x10, 0x01, 0x05))
	tv.expect(vividTimeout, "Panasonic capabilities", isMsg(AddrPlayback1, AddrTV, OpVendorCommand, caps))

	tv.transmit(New(AddrTV, AddrBroadcast, OpVendorCommandWithID, 0x00, 0x80, 0x45, 0x20, 0x00))
	tv.expect(vividTimeout, "Panasonic capabilities after power-up", isMsg(AddrPlayback1, AddrTV, OpVendorCommand, caps))
}

// With a TV of another brand the same vendor commands get no answer.
func TestVividVendorCommandsIgnoredForOtherTVs(t *testing.T) {
	e := requireVivid(t)
	tv := openTVVendor(t, e.tv, VendorSamsung)
	p := startPlayer(t, e, Options{})
	p.waitTVVendor(VendorSamsung)

	tv.transmit(New(AddrTV, AddrPlayback1, OpVendorCommand, 0x01))
	tv.transmit(New(AddrTV, AddrPlayback1, OpVendorCommand, 0x10, 0x01, 0x05))
	tv.transmit(New(AddrTV, AddrPlayback1, OpGiveDevicePowerStatus))
	tv.expect(vividTimeout, "Report Power Status (sync)", func(m Msg) bool {
		if isMsg(AddrPlayback1, AddrTV, OpVendorCommand, nil)(m) || isMsg(AddrPlayback1, AddrTV, OpFeatureAbort, nil)(m) {
			t.Errorf("answered a vendor command for a Samsung TV: %v", m)
		}
		return isMsg(AddrPlayback1, AddrTV, OpReportPowerStatus, nil)(m)
	})
}

// MatchTVVendor: the playback adapter re-claims its address with the TV's
// vendor ID, which the kernel then broadcasts, without the Device
// reporting a disconnect.
func TestVividMatchTVVendor(t *testing.T) {
	e := requireVivid(t)
	// Cleanups run last-in first-out: this runs after the player stops.
	t.Cleanup(func() { restorePlayback(t, e.playback) })
	tv := openTVVendor(t, e.tv, VendorLG)
	p := startPlayer(t, e, Options{MatchTVVendor: true})

	// The kernel broadcasts <Device Vendor ID> once it has claimed the
	// address again. vivid may hand out the next playback address (8)
	// on a claim made right after 4 was dropped.
	lg := []byte{0x00, 0xe0, 0x91}
	m := tv.expect(vividTimeout, "Device Vendor ID from the playback device", func(m Msg) bool {
		return m.HasOpcode && m.Initiator != AddrTV && m.Destination == AddrBroadcast &&
			m.Opcode == OpDeviceVendorID && string(m.Operands) == string(lg)
	})
	la := playbackLogAddrsNow(t, e.playback)
	if la.VendorID != VendorLG || la.NumLogAddrs != 1 || la.LogAddr[0] != byte(m.Initiator) {
		t.Fatalf("playback log addrs: vendor %#x, %d addresses, first %d; want LG at %d",
			la.VendorID, la.NumLogAddrs, la.LogAddr[0], m.Initiator)
	}

	// The Device carries on at its (possibly new) address.
	deadline := time.Now().Add(vividTimeout)
	for p.ad.State().Logical != m.Initiator {
		if time.Now().After(deadline) {
			t.Fatalf("adapter state %+v, want logical %d", p.ad.State(), m.Initiator)
		}
		time.Sleep(20 * time.Millisecond)
	}
	tv.sync(m.Initiator)
	for _, ev := range p.pending() {
		if ev.Kind == EventDisconnected || ev.Kind == EventConnected {
			t.Errorf("re-claim reported %s", ev.Kind)
		}
	}
	if v, ok := p.dev.TVVendorID(); !ok || v != VendorLG {
		t.Errorf("TVVendorID() = %#x, %v after the re-claim", v, ok)
	}
	// And the LG handshake now reaches it.
	tv.transmit(New(AddrTV, m.Initiator, OpVendorCommand, 0x01))
	tv.expect(vividTimeout, "SimpLink init ack", isMsg(m.Initiator, AddrTV, OpVendorCommand, []byte{0x02, 0x05}))
}
