# Changelog

## v0.1.3 (unreleased)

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
