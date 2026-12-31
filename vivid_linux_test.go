//go:build linux

package cec

// Integration tests against the Linux kernel's vivid driver, which emulates
// an HDMI input (the TV) wired to an HDMI output (us), each with a CEC
// adapter on a shared virtual bus. They run only when the device nodes are
// named in the environment (see README.md, "Testing against vivid"):
//
//	CEC_TEST_TV        TV-side CEC node (vivid HDMI input), e.g. /dev/cec0
//	CEC_TEST_PLAYBACK  playback-side CEC node (vivid HDMI output), e.g. /dev/cec1
//	CEC_TEST_VIDEO     vivid capture node, for the hotplug test, e.g. /dev/video0
//	CEC_TEST_CONNECT   value of its "Is Connected To" control that plugs the
//	                   input into our output, e.g. 2
//
// The adapters keep their state between runs, so every test claims its
// addresses afresh and filters the bus for the frames it expects.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	vividTimeout = 10 * time.Second
	vividOSDName = "Vivid player"
	vividPhys    = PhysAddr(0x1000)
)

type vividEnv struct {
	tv, playback string
}

func requireVivid(t *testing.T) vividEnv {
	t.Helper()
	e := vividEnv{tv: os.Getenv("CEC_TEST_TV"), playback: os.Getenv("CEC_TEST_PLAYBACK")}
	if e.tv == "" || e.playback == "" {
		t.Skip("set CEC_TEST_TV and CEC_TEST_PLAYBACK to run the vivid integration tests")
	}
	return e
}

type testLogWriter struct{ t *testing.T }

func (w testLogWriter) Write(p []byte) (int, error) {
	w.t.Helper()
	w.t.Log(string(p[:len(p)-1]))
	return len(p), nil
}

func testLogger(t *testing.T) *slog.Logger {
	return slog.New(slog.NewTextHandler(testLogWriter{t}, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// logBuffer is a concurrency-safe copy of a test's log output.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type player struct {
	t      *testing.T
	ad     *Adapter
	dev    *Device
	events chan Event
}

// startPlayer opens the playback adapter as vividOSDName, runs a Device on
// it and waits until it has claimed its address. Everything is stopped
// when the test ends.
func startPlayer(t *testing.T, e vividEnv, opts Options) *player {
	t.Helper()
	return startPlayerNamed(t, e, vividOSDName, opts, testLogger(t))
}

// startPlayerNamed is startPlayer with the OSD name given to Open and the
// Device's logger.
func startPlayerNamed(t *testing.T, e vividEnv, osdName string, opts Options, log *slog.Logger) *player {
	t.Helper()
	ad, err := Open(e.playback, osdName)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	p := &player{t: t, ad: ad, events: make(chan Event, 64)}
	p.dev = NewDevice(ad, opts, p.events, log)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- p.dev.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("Run did not return after cancel")
		}
		_ = ad.Close()
	})
	p.waitEvent(EventConnected)
	return p
}

// waitEvent returns the first event of the given kind, skipping others.
func (p *player) waitEvent(kind EventKind) Event {
	p.t.Helper()
	timeout := time.After(vividTimeout)
	for {
		select {
		case ev := <-p.events:
			if ev.Kind == kind {
				return ev
			}
			p.t.Logf("skipped event %+v", ev)
		case <-timeout:
			p.t.Fatalf("no %s event within %v", kind, vividTimeout)
		}
	}
}

// pending returns the events already delivered, without waiting.
func (p *player) pending() []Event {
	var out []Event
	for {
		select {
		case ev := <-p.events:
			out = append(out, ev)
		default:
			return out
		}
	}
}

func TestVividClaim(t *testing.T) {
	e := requireVivid(t)
	openTV(t, e.tv)
	p := startPlayer(t, e, Options{})
	s := p.ad.State()
	if s.Logical != AddrPlayback1 || s.Phys != vividPhys {
		t.Fatalf("State() = logical %d phys %v, want 4 / 1.0.0.0", s.Logical, s.Phys)
	}
}

func TestVividQueries(t *testing.T) {
	e := requireVivid(t)
	tv := openTV(t, e.tv)
	startPlayer(t, e, Options{})

	tv.transmit(New(AddrTV, AddrPlayback1, OpGiveOSDName))
	tv.expect(vividTimeout, "Set OSD Name", isMsg(AddrPlayback1, AddrTV, OpSetOSDName, []byte(vividOSDName)))

	tv.transmit(New(AddrTV, AddrPlayback1, OpGiveDevicePowerStatus))
	tv.expect(vividTimeout, "Report Power Status", isMsg(AddrPlayback1, AddrTV, OpReportPowerStatus, []byte{PowerOn}))

	tv.transmit(New(AddrTV, AddrPlayback1, OpMenuRequest, 0x02)) // query
	tv.expect(vividTimeout, "Menu Status", isMsg(AddrPlayback1, AddrTV, OpMenuStatus, []byte{0x00}))
}

// expectOSDName asks for the playback device's OSD name from the TV and
// checks the answer, and that no other Set OSD Name follows it.
func expectOSDName(t *testing.T, tv *tvEmu, want string) {
	t.Helper()
	tv.transmit(New(AddrTV, AddrPlayback1, OpGiveOSDName))
	tv.expect(vividTimeout, "Set OSD Name", isMsg(AddrPlayback1, AddrTV, OpSetOSDName, []byte(want)))
	// sync is answered after anything else queued for the query.
	tv.transmit(New(AddrTV, AddrPlayback1, OpGiveDevicePowerStatus))
	tv.expect(5*time.Second, "Report Power Status (sync)", func(m Msg) bool {
		if isMsg(AddrPlayback1, AddrTV, OpSetOSDName, nil)(m) {
			t.Errorf("second Set OSD Name %q", m.Operands)
		}
		return isMsg(AddrPlayback1, AddrTV, OpReportPowerStatus, nil)(m)
	})
}

// Regression test for issue #8: the name given to Open is the one the TV
// sees, and the Device takes it from the adapter.
func TestVividOSDNameFromAdapter(t *testing.T) {
	e := requireVivid(t)
	tv := openTV(t, e.tv)
	const name = "Adapter name"
	p := startPlayerNamed(t, e, name, Options{}, testLogger(t))
	if got := p.ad.OSDName(); got != name {
		t.Errorf("Adapter.OSDName() = %q, want %q", got, name)
	}
	if got := p.dev.OSDName(); got != name {
		t.Errorf("Device.OSDName() = %q, want %q", got, name)
	}
	expectOSDName(t, tv, name)
}

// Mismatched names: NewDevice warns, and the TV and the Device both use
// the adapter's.
func TestVividOSDNameMismatch(t *testing.T) {
	e := requireVivid(t)
	tv := openTV(t, e.tv)
	var logs logBuffer
	log := slog.New(slog.NewTextHandler(io.MultiWriter(&logs, testLogWriter{t}), nil))
	p := startPlayerNamed(t, e, "Adapter name", Options{OSDName: "Options name"}, log)
	if out := logs.String(); !strings.Contains(out, "level=WARN") || !strings.Contains(out, "the TV sees the adapter's") {
		t.Errorf("no mismatch warning logged; log:\n%s", out)
	}
	if got := p.dev.OSDName(); got != "Adapter name" {
		t.Errorf("Device.OSDName() = %q, want the adapter's", got)
	}
	expectOSDName(t, tv, "Adapter name")
}

// Open with no name claims the default, so the TV gets a name rather than
// a Feature Abort.
func TestVividOSDNameDefault(t *testing.T) {
	e := requireVivid(t)
	tv := openTV(t, e.tv)
	p := startPlayerNamed(t, e, "", Options{}, testLogger(t))
	if got := p.dev.OSDName(); got != "Linux" {
		t.Errorf("Device.OSDName() = %q, want Linux", got)
	}
	expectOSDName(t, tv, "Linux")
}

func TestVividKeys(t *testing.T) {
	e := requireVivid(t)
	tv := openTV(t, e.tv)
	p := startPlayer(t, e, Options{})

	for _, k := range []Key{KeyUp, KeySelect, KeyBack} {
		tv.transmit(New(AddrTV, AddrPlayback1, OpUserControlPressed, byte(k)))
		if ev := p.waitEvent(EventKey); ev.Key != k || !ev.Pressed {
			t.Fatalf("got %+v, want %v pressed", ev, k)
		}
		tv.transmit(New(AddrTV, AddrPlayback1, OpUserControlReleased))
		if ev := p.waitEvent(EventKey); ev.Key != k || ev.Pressed {
			t.Fatalf("got %+v, want %v released", ev, k)
		}
	}
}

func TestVividActiveSource(t *testing.T) {
	e := requireVivid(t)
	tv := openTV(t, e.tv)
	p := startPlayer(t, e, Options{})
	us := physOperands(vividPhys)

	// The TV selects our input: we become active and announce it.
	tv.transmit(New(AddrTV, AddrBroadcast, OpSetStreamPath, us...))
	p.waitEvent(EventActiveSource)
	tv.expect(vividTimeout, "Active Source", isMsg(AddrPlayback1, AddrBroadcast, OpActiveSource, us))
	if !p.dev.Active() {
		t.Fatal("not active after Set Stream Path")
	}

	// Request Active Source: we are active, so we answer.
	tv.transmit(New(AddrTV, AddrBroadcast, OpRequestActiveSource))
	tv.expect(vividTimeout, "Active Source reply", isMsg(AddrPlayback1, AddrBroadcast, OpActiveSource, us))

	// Another device (here the TV's own tuner, 0.0.0.0) becomes active.
	tv.transmit(New(AddrTV, AddrBroadcast, OpActiveSource, 0x00, 0x00))
	p.waitEvent(EventInactiveSource)

	// Routing Change from 0.0.0.0 to us, then to another input.
	tv.transmit(New(AddrTV, AddrBroadcast, OpRoutingChange, 0x00, 0x00, us[0], us[1]))
	p.waitEvent(EventActiveSource)
	tv.transmit(New(AddrTV, AddrBroadcast, OpRoutingChange, us[0], us[1], 0x20, 0x00))
	p.waitEvent(EventInactiveSource)

	// Routing Information naming us.
	tv.transmit(New(AddrTV, AddrBroadcast, OpRoutingInformation, us...))
	p.waitEvent(EventActiveSource)
	if !p.dev.Active() {
		t.Fatal("not active after Routing Information")
	}
}

func TestVividStandbyFromTV(t *testing.T) {
	e := requireVivid(t)
	tv := openTV(t, e.tv)
	p := startPlayer(t, e, Options{})

	tv.transmit(New(AddrTV, AddrPlayback1, OpStandby))
	p.waitEvent(EventStandby)
	tv.transmit(New(AddrTV, AddrBroadcast, OpStandby))
	p.waitEvent(EventStandby)
}

func TestVividOneTouchPlay(t *testing.T) {
	e := requireVivid(t)
	tv := openTV(t, e.tv)
	p := startPlayer(t, e, Options{})

	p.dev.OneTouchPlay()
	tv.expect(vividTimeout, "Image View On", isMsg(AddrPlayback1, AddrTV, OpImageViewOn, []byte{}))
	tv.expect(vividTimeout, "Active Source", isMsg(AddrPlayback1, AddrBroadcast, OpActiveSource, physOperands(vividPhys)))
	p.waitEvent(EventActiveSource)
}

func TestVividWakeTVOnConnect(t *testing.T) {
	e := requireVivid(t)
	tv := openTV(t, e.tv)
	startPlayer(t, e, Options{WakeTV: true})

	tv.expect(vividTimeout, "Image View On", isMsg(AddrPlayback1, AddrTV, OpImageViewOn, []byte{}))
	tv.expect(vividTimeout, "Active Source", isMsg(AddrPlayback1, AddrBroadcast, OpActiveSource, physOperands(vividPhys)))
}

func TestVividStandbyTV(t *testing.T) {
	e := requireVivid(t)
	tv := openTV(t, e.tv)
	p := startPlayer(t, e, Options{})
	p.dev.OneTouchPlay()
	p.waitEvent(EventActiveSource)

	p.dev.StandbyTV()
	tv.expect(vividTimeout, "Standby", isMsg(AddrPlayback1, AddrTV, OpStandby, []byte{}))

	// Asking the TV to sleep is not the TV asking us to: no EventStandby,
	// and we are still the active source.
	tv.sync(AddrPlayback1)
	for _, ev := range p.pending() {
		if ev.Kind == EventStandby || ev.Kind == EventInactiveSource {
			t.Errorf("StandbyTV produced %s", ev.Kind)
		}
	}
	if !p.dev.Active() {
		t.Error("StandbyTV made the device inactive")
	}
}

// vividVolumeMethods are the Device's volume methods and the keys they send.
var vividVolumeMethods = []struct {
	name string
	call func(*Device)
	key  Key
}{
	{"VolumeUp", (*Device).VolumeUp, KeyVolumeUp},
	{"VolumeDown", (*Device).VolumeDown, KeyVolumeDown},
	{"Mute", (*Device).Mute, KeyMute},
}

// expectVolumeKeys calls each volume method and checks that its pressed
// and released frames arrive at to.
func expectVolumeKeys(t *testing.T, tv *tvEmu, p *player, to LogicalAddr) {
	t.Helper()
	for _, m := range vividVolumeMethods {
		m.call(p.dev)
		tv.expect(vividTimeout, m.name+" pressed", isMsg(AddrPlayback1, to, OpUserControlPressed, []byte{byte(m.key)}))
		tv.expect(vividTimeout, m.name+" released", isMsg(AddrPlayback1, to, OpUserControlReleased, []byte{}))
	}
}

// With no audio system on the bus, volume keys go to the TV.
func TestVividVolumeToTV(t *testing.T) {
	e := requireVivid(t)
	tv := openTV(t, e.tv)
	p := startPlayer(t, e, Options{})
	tv.sync(AddrPlayback1)
	if p.dev.AudioSystemPresent() {
		t.Fatal("audio system present with none on the bus")
	}
	expectVolumeKeys(t, tv, p, AddrTV)
}

// The TV's adapter also claims logical address 5 as an audio system and
// answers <Give System Audio Mode Status>: volume keys then go to 5.
func TestVividVolumeToAudioSystem(t *testing.T) {
	e := requireVivid(t)
	tv := openTVWithAudioSystem(t, e.tv)
	p := startPlayer(t, e, Options{})

	tv.expect(vividTimeout, "Give System Audio Mode Status",
		isMsg(AddrPlayback1, AddrAudioSystem, OpGiveSystemAudioModeStatus, []byte{}))
	tv.transmit(New(AddrAudioSystem, AddrPlayback1, OpSystemAudioModeStatus, 0x01))
	tv.sync(AddrPlayback1)
	if !p.dev.AudioSystemPresent() {
		t.Fatal("audio system not present after its System Audio Mode Status")
	}
	expectVolumeKeys(t, tv, p, AddrAudioSystem)
}

// The override sends to the TV even with an audio system present.
func TestVividVolumeTargetTV(t *testing.T) {
	e := requireVivid(t)
	tv := openTVWithAudioSystem(t, e.tv)
	p := startPlayer(t, e, Options{VolumeTarget: VolumeTargetTV})
	tv.transmit(New(AddrAudioSystem, AddrBroadcast, OpSetSystemAudioMode, 0x01))
	tv.sync(AddrPlayback1)
	if !p.dev.AudioSystemPresent() {
		t.Fatal("audio system not present after its Set System Audio Mode")
	}
	expectVolumeKeys(t, tv, p, AddrTV)
}

func TestVividFeatureAbort(t *testing.T) {
	e := requireVivid(t)
	tv := openTV(t, e.tv)
	startPlayer(t, e, Options{})

	const opGiveDeckStatus = 0x1a // not implemented by Device
	tv.transmit(New(AddrTV, AddrPlayback1, opGiveDeckStatus, 0x01))
	tv.expect(vividTimeout, "Feature Abort", isMsg(AddrPlayback1, AddrTV, OpFeatureAbort, []byte{opGiveDeckStatus, AbortUnrecognized}))
}

func TestVividHotplug(t *testing.T) {
	e := requireVivid(t)
	video, connect := os.Getenv("CEC_TEST_VIDEO"), os.Getenv("CEC_TEST_CONNECT")
	if video == "" || connect == "" {
		t.Skip("set CEC_TEST_VIDEO and CEC_TEST_CONNECT to run the hotplug test")
	}
	on, err := strconv.ParseInt(connect, 0, 32)
	if err != nil {
		t.Fatalf("CEC_TEST_CONNECT: %v", err)
	}
	const off = 1 // vivid's "None"
	cable := openHDMICable(t, video)
	if got := cable.get(); got != int32(on) {
		t.Fatalf("cable control is %d, want %d (connected) before the test", got, on)
	}
	t.Cleanup(func() { cable.set(int32(on)) })

	tv := openTV(t, e.tv)
	p := startPlayer(t, e, Options{WakeTV: true})
	tv.expect(vividTimeout, "Image View On", isMsg(AddrPlayback1, AddrTV, OpImageViewOn, []byte{}))

	cable.set(off)
	p.waitEvent(EventDisconnected)
	if s := p.ad.State(); s.Phys != InvalidPhysAddr {
		t.Errorf("unplugged: phys %v, want f.f.f.f", s.Phys)
	}

	cable.set(int32(on))
	p.waitEvent(EventConnected)
	if s := p.ad.State(); s.Logical != AddrPlayback1 || s.Phys != vividPhys {
		t.Errorf("replugged: logical %d phys %v, want 4 / 1.0.0.0", s.Logical, s.Phys)
	}
	// WakeTV: One Touch Play again on reconnect, and the bus works.
	tv.expect(vividTimeout, "Image View On after replug", isMsg(AddrPlayback1, AddrTV, OpImageViewOn, []byte{}))
	tv.sync(AddrPlayback1)
}

// Regression test for issue #1: Close while Receive is polling must make
// Receive return os.ErrClosed instead of spinning.
func TestVividCloseUnblocksReceive(t *testing.T) {
	e := requireVivid(t)
	ad, err := Open(e.playback, vividOSDName)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	errc := make(chan error, 1)
	go func() {
		for {
			if _, _, err := ad.Receive(context.Background()); err != nil {
				errc <- err
				return
			}
		}
	}()
	time.Sleep(100 * time.Millisecond) // let Receive reach poll
	if err := ad.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case err := <-errc:
		if !errors.Is(err, os.ErrClosed) {
			t.Fatalf("Receive after Close: %v, want os.ErrClosed", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Receive did not return within 2s of Close")
	}
}
