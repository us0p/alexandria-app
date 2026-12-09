package workspace

import "testing"

func TestShopMissing(t *testing.T) {
	for _, tc := range []struct {
		name         string
		coins, price int
		held, max    int
		want         int
	}{
		{"none", 0, 300, 0, 2, 300},
		{"some", 225, 300, 1, 2, 75},
		{"exact", 300, 300, 0, 2, 0},
		{"more than enough", 500, 300, 0, 2, 0},
		{"max held and short of Coins", 10, 300, 2, 2, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := (Shop{Coins: tc.coins, Price: tc.price, Held: tc.held, Max: tc.max}).Missing(); got != tc.want {
				t.Fatalf("Missing = %d, want %d", got, tc.want)
			}
		})
	}
}
