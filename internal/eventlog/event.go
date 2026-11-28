package eventlog

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Event is one line of a device's log: an envelope around a typed payload.
type Event struct {
	// ID is a UUIDv7, unique across every device.
	ID string `json:"id"`
	// Device is the id of the device that wrote the event.
	Device string `json:"device"`
	// Seq is monotonic per device, starting at 1 and continuing across
	// restarts and month files.
	Seq uint64 `json:"seq"`
	// At is when the event was written, in UTC, from the injected Clock.
	At time.Time `json:"at"`
	// Type names the payload, for example "scan.completed".
	Type string `json:"type"`
	// V is the payload's schema version, starting at 1.
	V int `json:"v"`
	// Data is the raw JSON payload. It is kept verbatim, so events of types
	// this app version does not know survive a read untouched.
	Data json.RawMessage `json:"data"`
}

// Draft is an event before the Writer stamps it with id, device, seq and time.
type Draft struct {
	Type string
	V    int
	Data json.RawMessage
}

// ErrInvalidDraft is returned when a Draft has no type, a version below 1, or
// a payload that is not valid JSON.
var ErrInvalidDraft = errors.New("eventlog: invalid draft")

func (d Draft) validate() error {
	switch {
	case d.Type == "" || strings.ContainsAny(d.Type, "\n\r"):
		return fmt.Errorf("%w: type %q", ErrInvalidDraft, d.Type)
	case d.V < 1:
		return fmt.Errorf("%w: version %d", ErrInvalidDraft, d.V)
	case !json.Valid(d.Data):
		return fmt.Errorf("%w: data is not valid JSON", ErrInvalidDraft)
	}
	return nil
}

// Compare orders events in the log's deterministic total order: by At, then
// Device, then Seq. It returns a negative number when a sorts before b.
//
// Clock skew trade-off: devices share no clock, so ordering by At trusts each
// device's wall clock. A device whose clock runs fast has its events sorted
// later than they really happened relative to other devices. We accept that:
// events from different devices rarely touch the same state within seconds of
// each other, and any order works as long as every device computes the same
// one. Device and Seq break ties deterministically.
//
// The Writer stamps At as a hybrid logical clock (see Writer.Append): never
// earlier than its own previous event, so within one device At order and Seq
// order agree, and never earlier than any event the Log has read, so a new
// local event sorts after everything already merged. The price is that At can
// run ahead of this machine's wall time while another device's clock is fast.
func Compare(a, b Event) int {
	if c := a.At.Compare(b.At); c != 0 {
		return c
	}
	if c := strings.Compare(a.Device, b.Device); c != 0 {
		return c
	}
	return cmp.Compare(a.Seq, b.Seq)
}

// Sort sorts events in place into the order defined by Compare.
func Sort(events []Event) {
	slices.SortStableFunc(events, Compare)
}

// ErrMalformedPayload wraps a failure to decode the payload of an event whose
// type and version are known. Projectors may treat it as "skip this event".
var ErrMalformedPayload = errors.New("eventlog: malformed payload")

// Kind binds an event type name and schema version to the Go type T of its
// payload. Declare one per event type, usually as a package variable:
//
//	var ScanCompleted = eventlog.NewKind[ScanCompletedData]("scan.completed", 1)
type Kind[T any] struct {
	typ string
	v   int
}

// NewKind declares an event kind. It panics on an empty type or a version
// below 1, since kinds are declared once at package initialization.
func NewKind[T any](typ string, v int) Kind[T] {
	if (Draft{Type: typ, V: v, Data: json.RawMessage("null")}).validate() != nil {
		panic(fmt.Sprintf("eventlog: invalid kind %q v%d", typ, v))
	}
	return Kind[T]{typ: typ, v: v}
}

// Type returns the event type name.
func (k Kind[T]) Type() string { return k.typ }

// Version returns the payload schema version this code writes.
func (k Kind[T]) Version() int { return k.v }

// Draft marshals payload into a Draft ready for Writer.Append.
func (k Kind[T]) Draft(payload T) (Draft, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return Draft{}, fmt.Errorf("marshal %s payload: %w", k.typ, err)
	}
	return Draft{Type: k.typ, V: k.v, Data: data}, nil
}

// Decode returns the payload of e when e is of this kind.
//
// ok is false, with no error, when e has another type or a newer version than
// this code knows: another device running a newer app may write those, and the
// caller must skip them rather than fail. Older versions are decoded into T as
// they are, so T must stay backward compatible (add fields, never repurpose
// them) or the kind must get a new type name. A payload that does not decode
// returns an error wrapping ErrMalformedPayload.
func (k Kind[T]) Decode(e Event) (payload T, ok bool, err error) {
	if e.Type != k.typ || e.V > k.v {
		return payload, false, nil
	}
	if err := json.Unmarshal(e.Data, &payload); err != nil {
		return payload, false, fmt.Errorf("%w: %s v%d (event %s): %w", ErrMalformedPayload, e.Type, e.V, e.ID, err)
	}
	return payload, true, nil
}
