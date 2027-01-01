// Package cec is a small HDMI-CEC playback device for Linux, written in
// pure Go (no cgo, no libcec). It talks to the kernel's CEC framework
// through /dev/cecN, so it works with any adapter that has a kernel driver:
// the Raspberry Pi's HDMI ports, many other single-board computers, and
// Pulse-Eight USB adapters (pulse8-cec).
//
// A Device claims a playback logical address and handles the messages a
// media player needs:
//
//   - remote-control keys from the TV, as press and release events;
//   - One Touch Play: wake the TV and switch it to this input;
//   - standby: put the TV to sleep, and learn when the TV goes to standby;
//   - active source: learn when the TV switches to or away from this input;
//   - the OSD name the TV shows for the device, power status and menu
//     status queries;
//   - volume: VolumeUp, VolumeDown and Mute send the volume keys to the
//     audio system if one has been seen on the bus, else to the TV (see
//     Options.VolumeTarget). This follows the CEC spec but has not been
//     tried with a real TV or soundbar.
//   - TV brands: Samsung, Toshiba, Philips, LG and Panasonic remote-key
//     and handshake quirks, following libcec (see TVVendorID and
//     Options.MatchTVVendor). Only Samsung has been tried on a real TV.
//
// It is not a full libcec replacement: there is no recording or tuner
// support, audio-system support is limited to sending volume keys (no
// System Audio Mode, volume level or ARC control), and there is no device
// discovery.
//
//	ad, err := cec.Open("/dev/cec0", "Living room")
//	if err != nil { ... }
//	defer ad.Close()
//	events := make(chan cec.Event, 32)
//	dev := cec.NewDevice(ad, cec.Options{WakeTV: true}, events, nil)
//	go dev.Run(ctx)
//	for ev := range events {
//		if ev.Kind == cec.EventKey && ev.Pressed {
//			fmt.Println("pressed", ev.Key)
//		}
//	}
//
// On other platforms Open returns ErrUnsupported; the message types and
// the Device (with your own Transport) still work, e.g. in tests.
package cec
