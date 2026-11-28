package web

import "testing"

func TestThemeToggle(t *testing.T) {
	tests := []struct {
		name string
		in   Theme
		want Theme
	}{
		{name: "dark becomes light", in: ThemeDark, want: ThemeLight},
		{name: "light becomes dark", in: ThemeLight, want: ThemeDark},
		{name: "unknown falls back to dark", in: Theme("sepia"), want: ThemeDark},
		{name: "empty falls back to dark", in: Theme(""), want: ThemeDark},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.in.Toggle(); got != tt.want {
				t.Errorf("Toggle(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestThemeLabelNamesTheNextTheme(t *testing.T) {
	tests := []struct {
		in   Theme
		want string
	}{
		{in: ThemeDark, want: "Tema claro"},
		{in: ThemeLight, want: "Tema escuro"},
	}
	for _, tt := range tests {
		if got := tt.in.Label(); got != tt.want {
			t.Errorf("Label(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
