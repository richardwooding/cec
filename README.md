# cec

A small HDMI-CEC playback device for Linux, in pure Go: no cgo and no
libcec. It drives the kernel's CEC framework (`/dev/cecN`) with ioctls, so
it cross-compiles like any Go program and works with any adapter that has
a kernel driver: the Raspberry Pi's HDMI ports, other single-board
computers, and Pulse-Eight USB adapters (`pulse8-cec`).

```sh
go get github.com/richardwooding/cec
```

## What it does

A `Device` claims a playback logical address and handles what a media
player needs:

- **Remote keys:** the TV forwards its remote's buttons; you get a press and
  a release event for each, as a `cec.Key` (`KeySelect`, `KeyUp`,
  `KeyRootMenu`, `KeyBack`, `KeyPlay`…).
- **One Touch Play:** wake the TV and switch it to your input, on demand or
  automatically when the TV is connected (`Options.WakeTV`).
- **Standby:** put the TV to sleep (`StandbyTV`), and get `EventStandby`
  when the TV goes to standby.
- **Active source:** `EventActiveSource` / `EventInactiveSource` when the TV
  switches to or away from your input; `Active()` reports the current state.
- **Connection:** `EventConnected` / `EventDisconnected` as the HDMI link
  comes and goes (the TV is turned off and on, the cable is replugged).
- Answers the TV's queries: OSD name (the name the TV shows for your
  device), power status and menu status, and feature-aborts the rest.

It isn't a full libcec replacement: no recording devices, tuners, audio
systems or bus scanning.

## Example

```go
ad, err := cec.Open("/dev/cec0", "Living room")
if err != nil {
	log.Fatal(err)
}
defer ad.Close()

events := make(chan cec.Event, 32)
dev := cec.NewDevice(ad, cec.Options{OSDName: "Living room", WakeTV: true}, events, nil)
go dev.Run(ctx)

for ev := range events {
	switch ev.Kind {
	case cec.EventKey:
		if ev.Pressed {
			fmt.Println("pressed", ev.Key)
		}
	case cec.EventStandby:
		fmt.Println("the TV went to standby")
	}
}
```

[`examples/remote`](examples/remote) prints the keys you press:

```sh
GOOS=linux GOARCH=arm64 go build -o remote ./examples/remote
scp remote pi.local: && ssh pi.local ./remote -wake
```

## Requirements

- Linux with the CEC framework (`CONFIG_CEC_CORE`, present in Raspberry Pi
  OS and most distribution kernels) and a CEC device node, usually
  `/dev/cec0`. On a Raspberry Pi 4 or 5 that's the HDMI port nearest the
  power socket.
- Read/write access to the device: on Raspberry Pi OS, membership of the
  `video` group.
- Nothing else may hold the adapter in exclusive mode: stop `cec-client`,
  Kodi or other CEC software first.

On other platforms `Open` returns `ErrUnsupported`. The message types and
`Device` still build, so you can test your code with your own `Transport`.

## Status

v0.x: the API may still change. Tested on a Raspberry Pi 4 (64-bit
Raspberry Pi OS) with a Skyworth TV and its remote, and with Samsung TV
message captures in the unit tests. Reports from other TVs and adapters are
welcome.

Written for [tvshell](https://github.com/richardwooding/tvshell), a TV home
screen for the Raspberry Pi.

## Licence

MIT
