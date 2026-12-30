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
//     status queries.
//
// It is not a full libcec replacement: there is no recording, tuner or
// audio-system support, and no device discovery.
//
//	ad, err := cec.Open("/dev/cec0", "Living room")
//	if err != nil { ... }
//	defer ad.Close()
//	events := make(chan cec.Event, 32)
//	dev := cec.NewDevice(ad, cec.Options{OSDName: "Living room", WakeTV: true}, events, nil)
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
