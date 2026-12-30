package cec

import "testing"

func TestKeyString(t *testing.T) {
	for k, want := range map[Key]string{KeySelect: "Select", KeyRootMenu: "RootMenu", KeyBack: "Back", Key7: "7", Key(0xee): "Key(0xee)"} {
		if got := k.String(); got != want {
			t.Errorf("Key(0x%02x).String() = %q, want %q", byte(k), got, want)
		}
	}
}

func TestUnknownKeysStillArrive(t *testing.T) {
	d, _, ev := newTestDevice(t, Options{})
	d.Handle(frame(t, 0x04, OpUserControlPressed, 0xee))
	d.Handle(frame(t, 0x04, OpUserControlReleased))
	got := drain(ev)
	if len(got) != 3 || got[1].Key != Key(0xee) || !got[1].Pressed || got[2].Pressed {
		t.Fatalf("got %+v", got)
	}
}
