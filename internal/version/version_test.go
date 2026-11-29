package version

import "testing"

func TestString(t *testing.T) {
	tests := []struct{ version, want string }{
		{"dev", "alexandria dev"},
		{"v1.2.3", "alexandria v1.2.3"},
		{" v0.1.0-3-gabc123\n", "alexandria v0.1.0-3-gabc123"},
		{"", "alexandria dev"},
	}
	saved := Version
	t.Cleanup(func() { Version = saved })
	for _, tt := range tests {
		Version = tt.version
		if got := String(); got != tt.want {
			t.Errorf("Version %q: String() = %q, want %q", tt.version, got, tt.want)
		}
	}
}
