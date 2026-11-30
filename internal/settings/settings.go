// Package settings holds this machine's preferences: the LLM provider and its
// key, the daily token Budget, the daily limit on new Claims and the last
// Library opened. They live in <config>/alexandria/settings.json with mode
// 0600, never inside the Library, because the Library is synced and the key
// is a secret.
package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/llm"
)

// ProviderKind names an LLM provider.
type ProviderKind string

// The supported providers.
const (
	ProviderGemini ProviderKind = "gemini"
	ProviderOpenAI ProviderKind = "openai"
)

// Valid reports whether p is a known provider.
func (p ProviderKind) Valid() bool { return p == ProviderGemini || p == ProviderOpenAI }

// Defaults.
const (
	DefaultNewClaimsPerDay = 10
	// DefaultNewLinksPerDay is the daily intake of new Link items (M8).
	DefaultNewLinksPerDay = 3
	// EnvAPIKey is the environment variable read when no key is saved.
	EnvAPIKey = "GEMINI_API_KEY" //nolint:gosec // the name of a variable, not a credential
)

// Settings are this machine's preferences.
type Settings struct {
	Provider ProviderKind `json:"provider"`
	Model    string       `json:"model,omitempty"`
	// APIKey is secret: never render it, log it or write it in the Library.
	APIKey string `json:"apiKey,omitempty"`
	// BaseURL is the OpenAI-compatible API root; unused for Gemini.
	BaseURL string `json:"baseUrl,omitempty"`
	// DailyTokenBudget caps the tokens this machine spends per day.
	DailyTokenBudget int `json:"dailyTokenBudget"`
	// NewClaimsPerDay caps how many new Claims enter the Daily Review per
	// day (used from M4). Extraction itself is not limited by it.
	NewClaimsPerDay int `json:"newClaimsPerDay"`
	// NewLinksPerDay caps how many new Link items (Questions about how two
	// Notes relate) enter the Daily Review per day: an intake of its own.
	NewLinksPerDay int `json:"newLinksPerDay,omitempty"`
	// LastLibrary is the Library folder opened last, reopened on startup.
	LastLibrary string `json:"lastLibrary,omitempty"`
	// Onboarded records that the first-run guide was finished or skipped,
	// so it is not shown again.
	Onboarded bool `json:"onboarded,omitempty"`
	// AppLanguage is this machine's App Language: the one chosen before a
	// Library is open (setup) and the one a Library without its own choice
	// falls back to. Once a Library records a choice (app.language_set in
	// its log), that one wins on every device, so this field is only the
	// default. Empty means applang.Default (pt-BR) for existing installs.
	AppLanguage applang.Language `json:"appLanguage,omitempty"`
}

// FirstRun reports whether the first-run guide should open: it was never
// finished and no Library was ever opened.
func (s Settings) FirstRun() bool { return !s.Onboarded && s.LastLibrary == "" }

// Defaults returns the settings of a fresh install.
func Defaults() Settings {
	return Settings{
		Provider:         ProviderGemini,
		Model:            llm.DefaultGeminiModel,
		DailyTokenBudget: llm.DefaultDailyBudget,
		NewClaimsPerDay:  DefaultNewClaimsPerDay,
		NewLinksPerDay:   DefaultNewLinksPerDay,
		AppLanguage:      applang.Default,
	}
}

// normalize fills what is missing or invalid with the defaults.
func (s Settings) normalize() Settings {
	d := Defaults()
	if !s.Provider.Valid() {
		s.Provider = d.Provider
	}
	if s.Model == "" && s.Provider == ProviderGemini {
		s.Model = d.Model
	}
	if s.DailyTokenBudget <= 0 {
		s.DailyTokenBudget = d.DailyTokenBudget
	}
	if s.NewClaimsPerDay <= 0 {
		s.NewClaimsPerDay = d.NewClaimsPerDay
	}
	if s.NewLinksPerDay <= 0 {
		s.NewLinksPerDay = d.NewLinksPerDay
	}
	s.AppLanguage = s.AppLanguage.OrDefault()
	s.APIKey = strings.TrimSpace(s.APIKey)
	s.BaseURL = strings.TrimSpace(s.BaseURL)
	return s
}

// Key returns the API key to use: the saved one or, for Gemini, the
// GEMINI_API_KEY environment variable. fromEnv tells which.
func (s Settings) Key(getenv func(string) string) (key string, fromEnv bool) {
	if s.APIKey != "" {
		return s.APIKey, false
	}
	if s.Provider == ProviderGemini && getenv != nil {
		if k := strings.TrimSpace(getenv(EnvAPIKey)); k != "" {
			return k, true
		}
	}
	return "", false
}

// Mask shows the last characters of a key and hides the rest.
func Mask(key string) string {
	if key == "" {
		return ""
	}
	r := []rune(key)
	if len(r) <= 8 {
		return "••••"
	}
	return "••••" + string(r[len(r)-4:])
}

// Store reads and writes settings.json under a per-machine config directory.
type Store struct {
	// ConfigDir is the base, normally os.UserConfigDir().
	ConfigDir string
	mu        sync.Mutex
}

// Path returns <ConfigDir>/alexandria/settings.json.
func (s *Store) Path() string { return filepath.Join(s.ConfigDir, "alexandria", "settings.json") }

// Load returns the saved settings, or the defaults when there are none.
func (s *Store) Load() (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

func (s *Store) load() (Settings, error) {
	data, err := os.ReadFile(filepath.Clean(s.Path()))
	if errors.Is(err, fs.ErrNotExist) {
		return Defaults(), nil
	}
	if err != nil {
		return Defaults(), fmt.Errorf("read settings: %w", err)
	}
	var st Settings
	if err := json.Unmarshal(data, &st); err != nil {
		return Defaults(), fmt.Errorf("read settings: %w", err)
	}
	return st.normalize(), nil
}

// Save writes the settings with mode 0600.
func (s *Store) Save(st Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.save(st.normalize())
}

// Update loads, changes and saves the settings in one step.
func (s *Store) Update(change func(*Settings)) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		// A damaged file is replaced rather than blocking the app.
		st = Defaults()
	}
	change(&st)
	st = st.normalize()
	return st, s.save(st)
}

func (s *Store) save(st Settings) error {
	if s.ConfigDir == "" {
		return errors.New("settings: ConfigDir is required")
	}
	data, err := json.MarshalIndent(st, "", "  ") //nolint:gosec // the key is meant to be saved here, in a 0600 file outside the Library
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.Path())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create settings directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, "settings-*.json")
	if err != nil {
		return fmt.Errorf("write settings: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write settings: %w", err)
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write settings: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write settings: %w", err)
	}
	if err := os.Rename(tmp.Name(), s.Path()); err != nil {
		return fmt.Errorf("write settings: %w", err)
	}
	return nil
}

// NewProvider builds the configured provider, without calling the network.
// It returns the provider and the model it will use.
func NewProvider(ctx context.Context, st Settings, getenv func(string) string) (llm.Provider, string, error) {
	key, _ := st.Key(getenv)
	switch st.Provider {
	case ProviderOpenAI:
		p, err := llm.NewOpenAI(llm.OpenAIConfig{BaseURL: st.BaseURL, APIKey: key, Model: st.Model})
		return p, st.Model, err
	default:
		model := st.Model
		if model == "" {
			model = llm.DefaultGeminiModel
		}
		p, err := llm.NewGemini(ctx, llm.GeminiConfig{APIKey: key, Model: model})
		return p, model, err
	}
}
