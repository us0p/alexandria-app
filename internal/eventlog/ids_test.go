package eventlog

import (
	"testing"
	"time"
)

func TestNewUUIDv7(t *testing.T) {
	at := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	r := entropy(1)
	a, err := newUUIDv7(at, r)
	if err != nil {
		t.Fatal(err)
	}
	b, err := newUUIDv7(at.Add(time.Millisecond), r)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{a, b} {
		if !ValidID(id) {
			t.Errorf("%q is not a valid id", id)
		}
		if id[14] != '7' {
			t.Errorf("%q: version nibble = %c, want 7", id, id[14])
		}
		if v := id[19]; v != '8' && v != '9' && v != 'a' && v != 'b' {
			t.Errorf("%q: variant nibble = %c", id, v)
		}
	}
	if a >= b {
		t.Errorf("v7 ids do not sort by time: %q >= %q", a, b)
	}
}

func TestNewUUIDv4(t *testing.T) {
	id, err := newUUIDv4(entropy(2))
	if err != nil {
		t.Fatal(err)
	}
	if !ValidID(id) || id[14] != '4' {
		t.Errorf("%q is not a v4 id", id)
	}
}

func TestValidID(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{
		{deviceA, true},
		{"", false},
		{"00000000-0000-4000-8000-00000000000A", false},
		{"00000000-0000-4000-8000-00000000000", false},
		{"00000000_0000-4000-8000-00000000000a", false},
		{"../../../../etc/passwd-00000000000000", false},
		{"0000000g-0000-4000-8000-00000000000a", false},
	}
	for _, tt := range tests {
		if got := ValidID(tt.in); got != tt.want {
			t.Errorf("ValidID(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}
