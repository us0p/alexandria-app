package settings_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/settings"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoadWithoutFileGivesDefaults(t *testing.T) {
	s := &settings.Store{ConfigDir: t.TempDir()}
	st, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if st != settings.Defaults() {
		t.Errorf("Load = %+v, want defaults", st)
	}
	if st.NewClaimsPerDay != 10 || st.NewLinksPerDay != 3 || st.DailyTokenBudget != llm.DefaultDailyBudget || st.Model != llm.DefaultGeminiModel {
		t.Errorf("defaults = %+v", st)
	}
}

func TestSaveWritesMode0600AndRoundTrips(t *testing.T) {
	dir := t.TempDir()
	s := &settings.Store{ConfigDir: dir}
	want := settings.Settings{Provider: settings.ProviderOpenAI, Model: "llama3", APIKey: " sk-secret ", BaseURL: "http://localhost:11434/v1", DailyTokenBudget: 5000, NewClaimsPerDay: 3, NewLinksPerDay: 2, AppLanguage: applang.EN}
	if err := s.Save(want); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "alexandria", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}
	got, err := (&settings.Store{ConfigDir: dir}).Load()
	if err != nil {
		t.Fatal(err)
	}
	want.APIKey = "sk-secret"
	if got != want {
		t.Errorf("Load = %+v, want %+v", got, want)
	}
}

func TestLoadRepairsInvalidValuesAndReportsDamage(t *testing.T) {
	dir := t.TempDir()
	s := &settings.Store{ConfigDir: dir}
	if err := os.MkdirAll(filepath.Dir(s.Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.Path(), []byte(`{"provider":"nope","dailyTokenBudget":-1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := s.Load()
	if err != nil || st != settings.Defaults() {
		t.Errorf("Load = %+v, %v; want defaults", st, err)
	}
	if err := os.WriteFile(s.Path(), []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(); err == nil {
		t.Error("damaged file: want an error")
	}
	st, err = s.Update(func(st *settings.Settings) { st.LastLibrary = "/notes" })
	if err != nil || st.LastLibrary != "/notes" {
		t.Errorf("Update over damaged file = %+v, %v", st, err)
	}
}

func TestUpdateKeepsOtherFields(t *testing.T) {
	s := &settings.Store{ConfigDir: t.TempDir()}
	if err := s.Save(settings.Settings{Provider: settings.ProviderGemini, APIKey: "k", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(func(st *settings.Settings) { st.LastLibrary = "/lib" }); err != nil {
		t.Fatal(err)
	}
	st, _ := s.Load()
	if st.APIKey != "k" || st.Model != "m" || st.LastLibrary != "/lib" {
		t.Errorf("after Update = %+v", st)
	}
}

func TestKeyFallsBackToEnvironmentForGeminiOnly(t *testing.T) {
	e := env(map[string]string{settings.EnvAPIKey: "from-env"})
	cases := []struct {
		st      settings.Settings
		key     string
		fromEnv bool
	}{
		{settings.Settings{Provider: settings.ProviderGemini, APIKey: "saved"}, "saved", false},
		{settings.Settings{Provider: settings.ProviderGemini}, "from-env", true},
		{settings.Settings{Provider: settings.ProviderOpenAI}, "", false},
	}
	for _, c := range cases {
		key, fromEnv := c.st.Key(e)
		if key != c.key || fromEnv != c.fromEnv {
			t.Errorf("%+v: Key = %q,%v want %q,%v", c.st, key, fromEnv, c.key, c.fromEnv)
		}
	}
}

func TestMask(t *testing.T) {
	for in, want := range map[string]string{"": "", "short": "••••", "AIzaSyABCDEF1234": "••••1234"} {
		if got := settings.Mask(in); got != want {
			t.Errorf("Mask(%q) = %q, want %q", in, got, want)
		}
		if in != "" && len(in) > 8 && strings.Contains(settings.Mask(in), in[:8]) {
			t.Errorf("Mask(%q) reveals the start of the key", in)
		}
	}
}

func TestNewProvider(t *testing.T) {
	if _, _, err := settings.NewProvider(t.Context(), settings.Settings{Provider: settings.ProviderGemini}, env(nil)); llm.KindOf(err) != llm.KindNotConfigured {
		t.Errorf("Gemini without key: %v", err)
	}
	p, model, err := settings.NewProvider(t.Context(), settings.Settings{Provider: settings.ProviderGemini}, env(map[string]string{settings.EnvAPIKey: "k"}))
	if err != nil || p == nil || model != llm.DefaultGeminiModel {
		t.Errorf("Gemini with env key: %v %q %v", p, model, err)
	}
	p, model, err = settings.NewProvider(t.Context(), settings.Settings{Provider: settings.ProviderOpenAI, Model: "llama3", BaseURL: "http://localhost:11434/v1"}, env(nil))
	if err != nil || p == nil || model != "llama3" {
		t.Errorf("OpenAI-compatible: %v %q %v", p, model, err)
	}
}

func TestFirstRun(t *testing.T) {
	tests := []struct {
		name string
		st   settings.Settings
		want bool
	}{
		{name: "fresh install", st: settings.Defaults(), want: true},
		{name: "a Library was opened before", st: settings.Settings{LastLibrary: "/notes"}, want: false},
		{name: "guide finished or skipped", st: settings.Settings{Onboarded: true}, want: false},
	}
	for _, tt := range tests {
		if got := tt.st.FirstRun(); got != tt.want {
			t.Errorf("%s: FirstRun() = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestOnboardedRoundTrips(t *testing.T) {
	s := &settings.Store{ConfigDir: t.TempDir()}
	if _, err := s.Update(func(st *settings.Settings) { st.Onboarded = true }); err != nil {
		t.Fatal(err)
	}
	st, err := s.Load()
	if err != nil || !st.Onboarded || st.FirstRun() {
		t.Errorf("Load() = %+v, %v", st, err)
	}
}
