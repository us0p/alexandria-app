package eventlog

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestCompare(t *testing.T) {
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		a, b Event
		want int
	}{
		{"earlier at first", Event{At: t0, Device: deviceB, Seq: 9}, Event{At: t0.Add(time.Nanosecond), Device: deviceA, Seq: 1}, -1},
		{"same at, device breaks tie", Event{At: t0, Device: deviceA, Seq: 9}, Event{At: t0, Device: deviceB, Seq: 1}, -1},
		{"same at and device, seq breaks tie", Event{At: t0, Device: deviceA, Seq: 2}, Event{At: t0, Device: deviceA, Seq: 1}, 1},
		{"equal", Event{At: t0, Device: deviceA, Seq: 1}, Event{At: t0, Device: deviceA, Seq: 1}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Compare(tt.a, tt.b); got != tt.want {
				t.Errorf("Compare = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestKindRoundTrip(t *testing.T) {
	d, err := tickKind.Draft(tick{Name: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if d.Type != "test.tick" || d.V != 1 || string(d.Data) != `{"name":"x"}` {
		t.Fatalf("draft = %+v", d)
	}
	got, ok, err := tickKind.Decode(Event{Type: d.Type, V: d.V, Data: d.Data})
	if err != nil || !ok || got.Name != "x" {
		t.Fatalf("Decode = %+v, %v, %v", got, ok, err)
	}
}

func TestKindDecodeSkips(t *testing.T) {
	tests := []struct {
		name    string
		e       Event
		wantOK  bool
		wantErr error
	}{
		{"unknown type", Event{Type: "from.the.future", V: 1, Data: json.RawMessage(`{"name":"x"}`)}, false, nil},
		{"newer version", Event{Type: "test.tick", V: 2, Data: json.RawMessage(`{"name":"x"}`)}, false, nil},
		{"malformed payload", Event{Type: "test.tick", V: 1, Data: json.RawMessage(`{"name":7}`)}, false, ErrMalformedPayload},
		{"older or equal version", Event{Type: "test.tick", V: 1, Data: json.RawMessage(`{"name":"x"}`)}, true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, ok, err := tickKind.Decode(tt.e)
			if ok != tt.wantOK || !errors.Is(err, tt.wantErr) {
				t.Errorf("Decode = %v, %v; want %v, %v", ok, err, tt.wantOK, tt.wantErr)
			}
		})
	}
}

func TestNewKindPanicsOnInvalid(t *testing.T) {
	for _, tc := range []struct {
		typ string
		v   int
	}{{"", 1}, {"x", 0}, {"a\nb", 1}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("NewKind(%q, %d) did not panic", tc.typ, tc.v)
				}
			}()
			NewKind[tick](tc.typ, tc.v)
		}()
	}
}

func TestDraftValidate(t *testing.T) {
	tests := []struct {
		name string
		d    Draft
		ok   bool
	}{
		{"valid", Draft{Type: "a", V: 1, Data: json.RawMessage(`{}`)}, true},
		{"no type", Draft{V: 1, Data: json.RawMessage(`{}`)}, false},
		{"version 0", Draft{Type: "a", Data: json.RawMessage(`{}`)}, false},
		{"nil data", Draft{Type: "a", V: 1}, false},
		{"invalid data", Draft{Type: "a", V: 1, Data: json.RawMessage(`{`)}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.d.validate()
			if (err == nil) != tt.ok {
				t.Errorf("validate = %v, want ok=%v", err, tt.ok)
			}
			if err != nil && !errors.Is(err, ErrInvalidDraft) {
				t.Errorf("error %v does not wrap ErrInvalidDraft", err)
			}
		})
	}
}
