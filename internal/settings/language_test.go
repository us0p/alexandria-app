package settings_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/settings"
)

func TestAppLanguageDefaultsToPortugueseForExistingInstalls(t *testing.T) {
	tests := []struct {
		name string
		file string
		want applang.Language
	}{
		{"file from before the setting", `{"provider":"gemini"}`, applang.PTBR},
		{"English kept", `{"appLanguage":"en"}`, applang.EN},
		{"unknown value repaired", `{"appLanguage":"fr"}`, applang.PTBR},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &settings.Store{ConfigDir: t.TempDir()}
			if err := os.MkdirAll(filepath.Dir(s.Path()), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(s.Path(), []byte(tt.file), 0o600); err != nil {
				t.Fatal(err)
			}
			st, err := s.Load()
			if err != nil || st.AppLanguage != tt.want {
				t.Errorf("AppLanguage = %q, %v; want %q", st.AppLanguage, err, tt.want)
			}
		})
	}
	if settings.Defaults().AppLanguage != applang.PTBR {
		t.Error("a fresh install starts in pt-BR")
	}
}
