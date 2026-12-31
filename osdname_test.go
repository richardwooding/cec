package cec

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

// namedTransport is a transport whose adapter answers Give OSD Name itself.
type namedTransport struct {
	fakeTransport
	name string
}

func (n *namedTransport) OSDName() string { return n.name }

func TestOSDNameResolution(t *testing.T) {
	tests := []struct {
		name      string
		transport Transport
		opt       string
		want      string
		warn      bool
	}{
		{"default", &fakeTransport{}, "", "Linux", false},
		{"option only", &fakeTransport{}, "Living room", "Living room", false},
		{"transport only", &namedTransport{name: "Kitchen"}, "", "Kitchen", false},
		{"both equal", &namedTransport{name: "Kitchen"}, "Kitchen", "Kitchen", false},
		{"equal after truncation", &namedTransport{name: "A very long device name"}, "A very long device", "A very long de", false},
		{"both differ", &namedTransport{name: "Kitchen"}, "Living room", "Kitchen", true},
		{"transport name empty", &namedTransport{}, "Living room", "Living room", false},
		{"neither", &namedTransport{}, "", "Linux", false},
		{"transport name truncated", &namedTransport{name: "Wohnzimmer Feü"}, "", "Wohnzimmer Fe", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			log := slog.New(slog.NewTextHandler(&buf, nil))
			d := NewDevice(tt.transport, Options{OSDName: tt.opt}, make(chan Event, 1), log)
			if got := d.OSDName(); got != tt.want {
				t.Errorf("OSDName() = %q, want %q", got, tt.want)
			}
			warned := strings.Contains(buf.String(), "level=WARN") && strings.Contains(buf.String(), "the TV sees the adapter's")
			if warned != tt.warn {
				t.Errorf("warning logged = %v, want %v; log: %s", warned, tt.warn, buf.String())
			}
		})
	}
}

// With a named transport the Device's own Give OSD Name reply (for
// transports that pass the query on) uses the transport's name too.
func TestOSDNameFromTransportAnswersQuery(t *testing.T) {
	nt := &namedTransport{fakeTransport: fakeTransport{state: State{Phys: 0x1000, Logical: AddrPlayback1}}, name: "Kitchen"}
	d := NewDevice(nt, Options{}, make(chan Event, 32), nil)
	d.onState(nt.state)
	nt.take() // the audio system query sent on connect
	d.Handle(frame(t, 0x04, OpGiveOSDName))
	sent := nt.take()
	if len(sent) != 1 || sent[0].Opcode != OpSetOSDName || string(sent[0].Operands) != "Kitchen" {
		t.Fatalf("sent %v, want Set OSD Name \"Kitchen\"", sent)
	}
}
