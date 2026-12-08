package workspace

import "testing"

func TestShopMissing(t *testing.T) {
	for _, tc := range []struct {
		name         string
		coins, price int
		want         int
	}{
		{"none", 0, 300, 300},
		{"some", 225, 300, 75},
		{"exact", 300, 300, 0},
		{"more than enough", 500, 300, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := (Shop{Coins: tc.coins, Price: tc.price}).Missing(); got != tc.want {
				t.Fatalf("Missing = %d, want %d", got, tc.want)
			}
		})
	}
}
