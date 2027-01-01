package cec

import "fmt"

// Key is a remote-control button: the UI command code carried by
// <User Control Pressed> (HDMI-CEC 1.4b, table 27; CEC 2.0 adds a few).
type Key byte

// Remote-control keys.
const (
	KeySelect           Key = 0x00
	KeyUp               Key = 0x01
	KeyDown             Key = 0x02
	KeyLeft             Key = 0x03
	KeyRight            Key = 0x04
	KeyRightUp          Key = 0x05
	KeyRightDown        Key = 0x06
	KeyLeftUp           Key = 0x07
	KeyLeftDown         Key = 0x08
	KeyRootMenu         Key = 0x09
	KeySetupMenu        Key = 0x0a
	KeyContentsMenu     Key = 0x0b
	KeyFavoriteMenu     Key = 0x0c
	KeyExit             Key = 0x0d
	KeyMediaTopMenu     Key = 0x10
	KeyMediaContextMenu Key = 0x11
	KeyNumberEntryMode  Key = 0x1d
	KeyNumber11         Key = 0x1e
	KeyNumber12         Key = 0x1f
	Key0                Key = 0x20
	Key1                Key = 0x21
	Key2                Key = 0x22
	Key3                Key = 0x23
	Key4                Key = 0x24
	Key5                Key = 0x25
	Key6                Key = 0x26
	Key7                Key = 0x27
	Key8                Key = 0x28
	Key9                Key = 0x29
	KeyDot              Key = 0x2a
	KeyEnter            Key = 0x2b
	KeyClear            Key = 0x2c
	KeyNextFavorite     Key = 0x2f
	KeyChannelUp        Key = 0x30
	KeyChannelDown      Key = 0x31
	KeyPreviousChannel  Key = 0x32
	KeySoundSelect      Key = 0x33
	KeyInputSelect      Key = 0x34
	KeyDisplayInfo      Key = 0x35
	KeyHelp             Key = 0x36
	KeyPageUp           Key = 0x37
	KeyPageDown         Key = 0x38
	KeyPower            Key = 0x40
	KeyVolumeUp         Key = 0x41
	KeyVolumeDown       Key = 0x42
	KeyMute             Key = 0x43
	KeyPlay             Key = 0x44
	KeyStop             Key = 0x45
	KeyPause            Key = 0x46
	KeyRecord           Key = 0x47
	KeyRewind           Key = 0x48
	KeyFastForward      Key = 0x49
	KeyEject            Key = 0x4a
	KeyForward          Key = 0x4b // next
	KeyBackward         Key = 0x4c // previous
	KeyStopRecord       Key = 0x4d
	KeyPauseRecord      Key = 0x4e
	KeyAngle            Key = 0x50
	KeySubPicture       Key = 0x51
	KeyVideoOnDemand    Key = 0x52
	KeyEPG              Key = 0x53
	KeyTimerProgramming Key = 0x54
	KeyInitialConfig    Key = 0x55
	KeySelectBroadcast  Key = 0x56
	KeySelectSoundPres  Key = 0x57
	KeyAudioDescription Key = 0x58
	KeyInternet         Key = 0x59
	Key3DMode           Key = 0x5a
	KeyPlayFunction     Key = 0x60
	KeyPausePlay        Key = 0x61
	KeyRecordFunction   Key = 0x62
	KeyPauseRecordFunc  Key = 0x63
	KeyStopFunction     Key = 0x64
	KeyMuteFunction     Key = 0x65
	KeyRestoreVolume    Key = 0x66
	KeyTune             Key = 0x67
	KeySelectMedia      Key = 0x68
	KeySelectAVInput    Key = 0x69
	KeySelectAudioInput Key = 0x6a
	KeyPowerToggle      Key = 0x6b
	KeyPowerOff         Key = 0x6c
	KeyPowerOn          Key = 0x6d
	KeyBlue             Key = 0x71 // F1
	KeyRed              Key = 0x72 // F2
	KeyGreen            Key = 0x73 // F3
	KeyYellow           Key = 0x74 // F4
	KeyF5               Key = 0x75
	KeyData             Key = 0x76
	KeyBack             Key = 0x91 // CEC 2.0 "Return"

	// KeyTopMenu and KeyDVDMenu are libcec's names for 0x10 and 0x11. A
	// Toshiba TV sends them as vendor commands (see README.md, "TV
	// brands"); they arrive as these keys, and String names them
	// MediaTopMenu and MediaContextMenu.
	KeyTopMenu = KeyMediaTopMenu
	KeyDVDMenu = KeyMediaContextMenu
)

var keyNames = map[Key]string{
	KeySelect: "Select", KeyUp: "Up", KeyDown: "Down", KeyLeft: "Left", KeyRight: "Right",
	KeyRightUp: "RightUp", KeyRightDown: "RightDown", KeyLeftUp: "LeftUp", KeyLeftDown: "LeftDown",
	KeyRootMenu: "RootMenu", KeySetupMenu: "SetupMenu", KeyContentsMenu: "ContentsMenu",
	KeyFavoriteMenu: "FavoriteMenu", KeyExit: "Exit", KeyMediaTopMenu: "MediaTopMenu",
	KeyMediaContextMenu: "MediaContextMenu", KeyNumberEntryMode: "NumberEntryMode",
	KeyNumber11: "Number11", KeyNumber12: "Number12",
	Key0: "0", Key1: "1", Key2: "2", Key3: "3", Key4: "4", Key5: "5", Key6: "6", Key7: "7", Key8: "8", Key9: "9",
	KeyDot: "Dot", KeyEnter: "Enter", KeyClear: "Clear", KeyNextFavorite: "NextFavorite",
	KeyChannelUp: "ChannelUp", KeyChannelDown: "ChannelDown", KeyPreviousChannel: "PreviousChannel",
	KeySoundSelect: "SoundSelect", KeyInputSelect: "InputSelect", KeyDisplayInfo: "DisplayInfo",
	KeyHelp: "Help", KeyPageUp: "PageUp", KeyPageDown: "PageDown", KeyPower: "Power",
	KeyVolumeUp: "VolumeUp", KeyVolumeDown: "VolumeDown", KeyMute: "Mute", KeyPlay: "Play",
	KeyStop: "Stop", KeyPause: "Pause", KeyRecord: "Record", KeyRewind: "Rewind",
	KeyFastForward: "FastForward", KeyEject: "Eject", KeyForward: "Forward", KeyBackward: "Backward",
	KeyStopRecord: "StopRecord", KeyPauseRecord: "PauseRecord", KeyAngle: "Angle",
	KeySubPicture: "SubPicture", KeyVideoOnDemand: "VideoOnDemand", KeyEPG: "EPG",
	KeyTimerProgramming: "TimerProgramming", KeyInitialConfig: "InitialConfig",
	KeySelectBroadcast: "SelectBroadcastType", KeySelectSoundPres: "SelectSoundPresentation",
	KeyAudioDescription: "AudioDescription", KeyInternet: "Internet", Key3DMode: "3DMode",
	KeyPlayFunction: "PlayFunction", KeyPausePlay: "PausePlayFunction", KeyRecordFunction: "RecordFunction",
	KeyPauseRecordFunc: "PauseRecordFunction", KeyStopFunction: "StopFunction",
	KeyMuteFunction: "MuteFunction", KeyRestoreVolume: "RestoreVolumeFunction", KeyTune: "TuneFunction",
	KeySelectMedia: "SelectMediaFunction", KeySelectAVInput: "SelectAVInputFunction",
	KeySelectAudioInput: "SelectAudioInputFunction", KeyPowerToggle: "PowerToggleFunction",
	KeyPowerOff: "PowerOffFunction", KeyPowerOn: "PowerOnFunction",
	KeyBlue: "Blue", KeyRed: "Red", KeyGreen: "Green", KeyYellow: "Yellow", KeyF5: "F5",
	KeyData: "Data", KeyBack: "Back",
}

// String returns the key's name from the CEC specification, or its code.
func (k Key) String() string {
	if n, ok := keyNames[k]; ok {
		return n
	}
	return fmt.Sprintf("Key(0x%02x)", byte(k))
}
