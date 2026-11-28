package challenge_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/us0p/alexandria-app/internal/challenge"
)

func TestLevels(t *testing.T) {
	tests := []struct {
		level     challenge.Level
		questions int
		baseXP    int
		share     int
	}{
		{challenge.Level1, 10, 30, 100},
		{challenge.Level2, 15, 60, 85},
		{challenge.Level3, 20, 90, 70},
		{0, 0, 0, 0},
		{4, 0, 0, 0},
		{-1, 0, 0, 0},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.level), func(t *testing.T) {
			s := tt.level.Spec()
			if s.Questions != tt.questions || s.BaseXP != tt.baseXP || s.TimeSharePercent != tt.share {
				t.Errorf("Spec() = %+v", s)
			}
			if got, want := tt.level.Valid(), tt.questions > 0; got != want {
				t.Errorf("Valid() = %v, want %v", got, want)
			}
			if tt.level.Valid() && s.Level != tt.level {
				t.Errorf("Spec().Level = %d", s.Level)
			}
		})
	}
}

func TestKindSource(t *testing.T) {
	tests := []struct {
		kind  challenge.Kind
		src   challenge.Source
		valid bool
	}{
		{challenge.KindTimed, challenge.SourceClaim, true},
		{challenge.KindConnection, challenge.SourceLink, true},
		{"other", challenge.SourceClaim, false},
	}
	for _, tt := range tests {
		t.Run(string(tt.kind), func(t *testing.T) {
			if got := tt.kind.Source(); got != tt.src {
				t.Errorf("Source() = %q, want %q", got, tt.src)
			}
			if got := tt.kind.Valid(); got != tt.valid {
				t.Errorf("Valid() = %v, want %v", got, tt.valid)
			}
		})
	}
}

func TestChallengeValidate(t *testing.T) {
	tests := []struct {
		name string
		ch   challenge.Challenge
		ok   bool
	}{
		{"timed", challenge.Challenge{Kind: challenge.KindTimed, Topic: "golang", Level: 1}, true},
		{"connection", challenge.Challenge{Kind: challenge.KindConnection, Topic: "golang", Level: 3}, true},
		{"no kind", challenge.Challenge{Topic: "golang", Level: 1}, false},
		{"no topic", challenge.Challenge{Kind: challenge.KindTimed, Level: 1}, false},
		{"level 0", challenge.Challenge{Kind: challenge.KindTimed, Topic: "golang"}, false},
		{"level 4", challenge.Challenge{Kind: challenge.KindTimed, Topic: "golang", Level: 4}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.ch.Validate()
			if tt.ok && err != nil {
				t.Fatalf("Validate() = %v", err)
			}
			if !tt.ok && !errors.Is(err, challenge.ErrInvalidChallenge) {
				t.Fatalf("Validate() = %v, want ErrInvalidChallenge", err)
			}
		})
	}
}
