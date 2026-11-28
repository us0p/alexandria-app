package progress_test

import (
	"testing"

	"github.com/us0p/alexandria-app/internal/progress"
)

func TestTopicLevelBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name           string
		claims, mature int
		want           int
	}{
		{"no Claims", 0, 0, 1},
		{"nothing Mature", 10, 0, 1},
		{"just under 20%", 50, 9, 1},
		{"exactly 20%", 50, 10, 1},
		{"just under 40%", 50, 19, 1},
		{"exactly 40%", 50, 20, 2},
		{"exactly 60%", 50, 30, 3},
		{"just under 80%", 50, 39, 3},
		{"exactly 80%", 50, 40, 4},
		{"99%", 100, 99, 4},
		{"100% with 20 Claims", 20, 20, 5},
		{"100% with 19 Claims stops at 4", 19, 19, 4},
		{"100% with 1 Claim stops at 4", 1, 1, 4},
		{"more Mature than Claims is clamped", 25, 30, 5},
	} {
		if got := progress.TopicLevel(tc.claims, tc.mature); got != tc.want {
			t.Errorf("%s: TopicLevel(%d, %d) = %d, want %d", tc.name, tc.claims, tc.mature, got, tc.want)
		}
	}
}

func TestAddingClaimsCanLowerTheTopicLevel(t *testing.T) {
	before := progress.TopicLevel(20, 20)
	after := progress.TopicLevel(25, 20) // a new Note brought 5 Claims
	if before != 5 || after != 4 {
		t.Errorf("before = %d, after = %d", before, after)
	}
}

func TestNextTopicLevelMature(t *testing.T) {
	for _, tc := range []struct {
		claims, level, want int
	}{
		{50, 1, 20}, // 40% of 50
		{50, 3, 40}, // 80% of 50
		{33, 1, 14}, // 40% of 33 = 13.2, rounded up
		{20, 4, 20}, // 100%
		{19, 4, 0},  // the top needs more Claims, not more Mature ones
		{20, 5, 0},  // already at the top
		{0, 1, 0},   // no Claims
	} {
		if got := progress.NextTopicLevelMature(tc.claims, tc.level); got != tc.want {
			t.Errorf("NextTopicLevelMature(%d, %d) = %d, want %d", tc.claims, tc.level, got, tc.want)
		}
	}
}
