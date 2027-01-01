# cec

[![CI](https://github.com/richardwooding/cec/actions/workflows/ci.yml/badge.svg)](https://github.com/richardwooding/cec/actions/workflows/ci.yml)
[![vivid](https://github.com/richardwooding/cec/actions/workflows/vivid.yml/badge.svg)](https://github.com/richardwooding/cec/actions/workflows/vivid.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/richardwooding/cec.svg)](https://pkg.go.dev/github.com/richardwooding/cec)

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
  `KeyRootMenu`, `KeyBack`, `KeyPlay`…). Samsung TVs send some buttons,
  Return among them, as vendor remote buttons; those arrive as keys too,
  as do a few other brands' quirks (see [TV brands](#tv-brands)).
- **One Touch Play:** wake the TV and switch it to your input, on demand or
  automatically when the TV is connected (`Options.WakeTV`).
- **Standby:** put the TV to sleep (`StandbyTV`), and get `EventStandby`
  when the TV goes to standby.
- **Active source:** `EventActiveSource` / `EventInactiveSource` when the TV
  switches to or away from your input; `Active()` reports the current state.
- **Connection:** `EventConnected` / `EventDisconnected` as the HDMI link
  comes and goes (the TV is turned off and on, the cable is replugged).
- **Volume:** `VolumeUp`, `VolumeDown` and `Mute` send the volume keys to
  the soundbar or TV (see [Volume](#volume)).
- Answers the TV's queries: OSD name (the name the TV shows for your
  device), power status and menu status, and feature-aborts the rest.

It isn't a full libcec replacement: no recording devices, tuners or bus
scanning. Audio-system support is limited to sending volume keys: no
System Audio Mode, volume levels or ARC control.

## Example

```go
ad, err := cec.Open("/dev/cec0", "Living room")
if err != nil {
	log.Fatal(err)
}
defer ad.Close()

events := make(chan cec.Event, 32)
dev := cec.NewDevice(ad, cec.Options{WakeTV: true}, events, nil)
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

The name passed to `Open` (at most 14 bytes, default `Linux`) is the name
the TV shows: the kernel answers the TV's `<Give OSD Name>` with it, and the
`Device` takes it from the adapter, so you give it once. `Options.OSDName`
is for your own `Transport`s; if you set it to something else with an
`Adapter`, the adapter's name still wins and `NewDevice` logs a warning.

### Which HDMI port?

A board can have more than one HDMI port, each with its own CEC device (a
Raspberry Pi 4 has `/dev/cec0` and `/dev/cec1`). `cec.ReadPhysAddr(path)`
reads a device's physical address without claiming anything or sending on
the bus; it is `cec.InvalidPhysAddr` when no TV is connected to that port:

```go
paths, _ := filepath.Glob("/dev/cec*")
for _, p := range paths {
	if pa, err := cec.ReadPhysAddr(p); err == nil && pa != cec.InvalidPhysAddr {
		fmt.Println("the TV is on", p, "at", pa)
	}
}
```

[`examples/remote`](examples/remote) prints the keys you press:

```sh
GOOS=linux GOARCH=arm64 go build -o remote ./examples/remote
scp remote pi.local: && ssh pi.local ./remote -wake
```

## Volume

`dev.VolumeUp()`, `dev.VolumeDown()` and `dev.Mute()` each send a
`<User Control Pressed>` with the key (Volume Up, Volume Down or Mute,
which toggles mute as a remote's button does), then
`<User Control Released>`. Where they go:

- To the audio system (logical address 5) if the `Device` knows there is
  one: it has received any message from address 5. Each time the device
  connects it asks address 5 for its `<System Audio Mode Status>`, so a
  soundbar that answers is found; a soundbar that broadcasts (for
  example when the TV turns on system audio) is noticed too. Unplugging
  forgets it. `AudioSystemPresent()` reports what the device knows.
- Otherwise to the TV (logical address 0). A TV with an ARC soundbar
  usually passes the keys on to it.

`Options.VolumeTarget` overrides this: `VolumeTargetTV` always sends to
the TV, `VolumeTargetAudioSystem` always to address 5, and
`VolumeTargetAuto` (the default) behaves as above.

This follows the CEC spec but hasn't been tried with a real TV or
soundbar yet, and they differ in what they accept: some TVs ignore volume
keys from a playback device, and some soundbars only take them from the
TV. Like the other send methods these don't wait for an acknowledgment,
so a key nobody acts on fails silently. Reports are welcome.

## TV brands

Some TVs send remote keys, or expect a handshake, in their own
vendor-specific way. The `Device` asks the TV for its vendor ID each time
it connects (`TVVendorID()` reports it, as `VendorLG`, `VendorSamsung`
and so on) and handles these, following
[libcec](https://github.com/Pulse-Eight/libcec)'s vendor handlers:

| TV | What the `Device` does | Automatic? |
| --- | --- | --- |
| Samsung (Anynet+) | Reads `<Vendor Remote Button Down/Up>` as key presses and releases: Return arrives as `KeyBack`. | Yes |
| Toshiba | Reads the Top Menu and DVD Menu buttons, which arrive as vendor commands, as `KeyTopMenu` and `KeyDVDMenu`. | Yes |
| Philips | The TV repeats a held key's press without a release, and some keys (Info) keep repeating after one press. For navigation, number, colour and Exit keys a repeat becomes a release and a new press; repeats of other keys are dropped. | Yes, when the TV reports Philips |
| LG (SimpLink) | Answers the SimpLink handshake: init, connect and power-status requests. When the TV asks to power the device on, it becomes the active source. | When the TV reports LG; the TV may only start SimpLink with `MatchTVVendor` |
| Panasonic | Answers the TV's request, and its power-up broadcast, with the capabilities that enable more buttons on its remote. | When the TV reports Panasonic; may need `MatchTVVendor` |

`Options.MatchTVVendor` (off by default) makes the device claim the TV's
vendor ID for an LG, Panasonic, Toshiba or Philips TV, as libcec does:
some of these only start their handshakes with a device of their own
brand. The adapter drops and re-claims its logical address to do so
(`Adapter.SetVendorID`), which the `Device` doesn't report as a
disconnect; vivid can hand out the next playback address (8 instead of
4) on that claim. A custom `Transport` needs a `SetVendorID(uint32)
error` method for the option to work.

Other TVs are unaffected: without the TV reporting that vendor, these
vendor commands are ignored as before.

Only Samsung has been tried with a real TV. The others follow libcec's
handlers and have been tested only against vivid, so reports are
welcome. Compared with libcec this is simpler: an LG power-on claims the
active source at once instead of after 3 s, the device always reports
its power as on (libcec sometimes says standby or "turning on" to an
LG), and libcec's timers and power-state tracking for these brands are
left out.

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

## Testing against vivid

The unit tests run anywhere. Integration tests drive real kernel CEC
adapters provided by `vivid`, the kernel's virtual video test driver: it
emulates an HDMI input (playing the TV) wired to an HDMI output (playing
your device), each with a CEC adapter on a shared virtual bus. A test-only
TV emulator claims logical address 0 on the input's adapter and exchanges
real CEC frames with a `Device` on the output's adapter: OSD name, power
and menu status queries, remote keys, active source and routing, standby,
One Touch Play, volume keys (to the TV, and to an audio system the TV's
adapter also claims), the TV-brand quirks (with the TV claiming a vendor
ID), feature aborts, unplugging and replugging the
cable, and closing the adapter while it is receiving.

They run only when the device nodes are given, and skip otherwise:

| Variable | Meaning |
| --- | --- |
| `CEC_TEST_TV` | CEC node of the vivid HDMI input, e.g. `/dev/cec0` |
| `CEC_TEST_PLAYBACK` | CEC node of the vivid HDMI output, e.g. `/dev/cec1` |
| `CEC_TEST_VIDEO` | vivid capture node, for the hotplug test, e.g. `/dev/video0` (optional) |
| `CEC_TEST_CONNECT` | value of its `hdmi_000_0_is_connected_to` control that plugs the input into the output, e.g. `2` (optional) |

On a Linux machine (vivid ships with most distribution kernels; on Ubuntu up
to 24.04 install `linux-modules-extra-$(uname -r)`, and you also need
`v4l-utils`):

```sh
eval "$(scripts/vivid-setup.sh)"   # modprobe vivid, connect, print the variables
go test -count=1 -v -run Vivid .
```

The script makes the vivid device nodes world-writable, so use a test
machine or VM. To run the tests in a container instead, for example from
macOS against a `podman machine` VM with vivid loaded, pass the same
variables to `scripts/test-vivid.sh`, which runs `go test` in a `golang`
container with the device nodes passed through:

```sh
CEC_TEST_TV=/dev/cec0 CEC_TEST_PLAYBACK=/dev/cec1 \
CEC_TEST_VIDEO=/dev/video0 CEC_TEST_CONNECT=2 scripts/test-vivid.sh
```

The adapters keep their addresses between runs and the kernel answers some
messages itself, so the tests reclaim their addresses each time and filter
the bus for the frames they expect. CI runs them on `ubuntu-latest`.

## Status

v0.x: the API may still change. Tested on a Raspberry Pi 4 (64-bit
Raspberry Pi OS) with a Skyworth TV and a Samsung 4K TV (Anynet+) and
their remotes. On a Samsung, if the remote doesn't reach the Pi, check the
TV's Universal Remote settings: a device set up there is controlled by
infrared instead of CEC. Reports from other TVs and adapters are
welcome.

Written for [tvshell](https://github.com/richardwooding/tvshell), a TV home
screen for the Raspberry Pi.

## Licence

MIT
