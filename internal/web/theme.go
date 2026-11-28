package web

// Theme is the color theme the app renders in.
type Theme string

const (
	// ThemeDark is the default theme.
	ThemeDark Theme = "dark"
	// ThemeLight is the inverse of ThemeDark.
	ThemeLight Theme = "light"
)

// Toggle returns the other theme. Any unknown value falls back to ThemeDark,
// so the result is always a theme the stylesheet defines.
func (t Theme) Toggle() Theme {
	if t == ThemeDark {
		return ThemeLight
	}
	return ThemeDark
}

// Label is the user-facing name of the theme the toggle switches to.
func (t Theme) Label() string {
	if t.Toggle() == ThemeLight {
		return "Tema claro"
	}
	return "Tema escuro"
}
