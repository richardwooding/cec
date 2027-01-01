# Changelog

## v0.1.6 (unreleased)

- TV brands: the `Device` asks the TV for its vendor ID on connecting,
  and `Device.TVVendorID` reports it. New constants `VendorSamsung`,
  `VendorToshiba`, `VendorPhilips`, `VendorLG` and `VendorPanasonic`.
- Toshiba: the Top Menu and DVD Menu buttons, sent as `<Vendor Command
  With ID>`, arrive as `KeyTopMenu` and `KeyDVDMenu` (new names for
  0x10 and 0x11, libcec's).
- Philips: while a key is held the TV repeats its press without a
  release. For navigation, number, colour and Exit keys a repeat is now
  a release and a new press; repeats of other keys are dropped. Only
  when the TV reports Philips.
- LG: the device answers the SimpLink handshake (init, connect, power
  status) and becomes the active source when the TV powers it on. Only
  when the TV reports LG.
- Panasonic: the device answers the TV's request, and its power-up
  broadcast, with the capabilities that enable more remote buttons. Only
  when the TV reports Panasonic.
- `Options.MatchTVVendor` (off by default) claims the TV's vendor ID for
  an LG, Panasonic, Toshiba or Philips TV, which some need before they
  start their handshakes, through the new `Adapter.SetVendorID`.
- These follow libcec's vendor handlers and are tested against vivid
  only; Samsung (v0.1.5) is the only brand tried on a real TV.
- `scripts/test-vivid.sh` takes `VOLUME_PREFIX` for its cache volumes.

## v0.1.5

- Samsung: `<Vendor Remote Button Down/Up>`, which a Samsung (Anynet+)
  sends for some buttons, Return among them, now arrive as key presses
  and releases, as libcec reads them. Tried on a Samsung 4K TV.

## v0.1.4

- `ReadPhysAddr` reads which HDMI port the adapter is on (its physical
  address) without claiming a logical address.

## v0.1.3

- Volume: `Device.VolumeUp`, `VolumeDown` and `Mute` send the volume keys
  (a `<User Control Pressed>`/`<User Control Released>` pair) to the audio
  system if one has been seen on the bus, else to the TV.
  `Options.VolumeTarget` overrides the choice (`VolumeTargetAuto`,
  `VolumeTargetTV`, `VolumeTargetAudioSystem`), and
  `Device.AudioSystemPresent` reports whether an audio system has been
  seen. Not yet tried with a real TV or soundbar.
- On connecting, the `Device` sends `<Give System Audio Mode Status>` to
  logical address 5 to find an audio system.
- `<Set System Audio Mode>` and `<System Audio Mode Status>` addressed to
  the device are now ignored instead of feature-aborted.
- New constants: `AddrAudioSystem`, `OpSetSystemAudioMode`,
  `OpGiveSystemAudioModeStatus`, `OpSystemAudioModeStatus`.

Earlier releases (v0.1.0 to v0.1.2) are listed on the
[releases page](https://github.com/richardwooding/cec/releases).
