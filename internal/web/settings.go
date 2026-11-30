package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/settings"
)

// SettingsBackend stores this machine's settings and reaches the LLM for the
// "Configurações" screen.
type SettingsBackend interface {
	Load() (settings.Settings, error)
	Save(st settings.Settings) error
	// Getenv reads the environment, for the GEMINI_API_KEY fallback.
	Getenv(key string) string
	// Provider builds the provider st describes, without the Budget, for
	// "Testar conexão" and the model list.
	Provider(ctx context.Context, st settings.Settings) (llm.Provider, error)
	// SpentToday returns the tokens this machine spent today.
	SpentToday() (int, error)
}

// settingsView is the "Configurações" screen. It never holds the API key,
// only its masked form.
type settingsView struct {
	Notice    *notice
	Available bool
	Provider  settings.ProviderKind
	Model     string
	// KeyMask is the masked key; KeySource says where it comes from:
	// "saved", "env" or "" (none).
	KeyMask          string
	KeySource        string
	EnvName          string
	BaseURL          string
	DefaultBaseURL   string
	DailyTokenBudget int
	NewClaimsPerDay  int
	NewLinksPerDay   int
	SpentToday       int
	// Similarity is the similarity model section.
	Similarity *modelView
	// Models is the model field already filled from the cache; nil makes the
	// page load the list after it renders.
	Models *modelsView
}

func (s *Server) settingsPage(q url.Values) appView {
	return s.settingsScreen(nil, q.Get("provider"))
}

func (s *Server) settingsScreen(n *notice, provider string) appView {
	v := settingsView{Notice: n, EnvName: settings.EnvAPIKey, DefaultBaseURL: llm.DefaultOpenAIBaseURL, Similarity: s.modelView()}
	s.mu.Lock()
	open := s.current != nil
	s.mu.Unlock()
	if s.settings == nil {
		v.Notice = errorNotice("As configurações não estão disponíveis neste modo.")
		return appView{Open: open, Screen: "settings", Settings: &v}
	}
	st, err := s.settings.Load()
	if err != nil {
		s.log.Warn("read settings", "err", err)
		if v.Notice == nil {
			v.Notice = errorNotice("Não foi possível ler as configurações salvas; mostrando os padrões.")
		}
	}
	if p := settings.ProviderKind(provider); p.Valid() && p != st.Provider {
		// Previewing another provider: its own defaults, nothing saved yet.
		st.Provider, st.Model = p, ""
		if p == settings.ProviderGemini {
			st.Model = llm.DefaultGeminiModel
		}
	}
	s.fillSettingsView(&v, st)
	if st.Provider == settings.ProviderGemini {
		if models, ok := s.modelCache().get(s.modelKey(st)); ok {
			mv := withCurrentModel(modelsView{Model: st.Model, Models: models})
			v.Models = &mv
		}
	}
	return appView{Open: open, Screen: "settings", Settings: &v}
}

func (s *Server) fillSettingsView(v *settingsView, st settings.Settings) {
	v.Available = true
	v.Provider, v.Model, v.BaseURL = st.Provider, st.Model, st.BaseURL
	v.DailyTokenBudget, v.NewClaimsPerDay = st.DailyTokenBudget, st.NewClaimsPerDay
	v.NewLinksPerDay = st.NewLinksPerDay
	key, fromEnv := st.Key(s.settings.Getenv)
	v.KeyMask = settings.Mask(key)
	switch {
	case key == "":
	case fromEnv:
		v.KeySource = "env"
	default:
		v.KeySource = "saved"
	}
	if spent, err := s.settings.SpentToday(); err == nil {
		v.SpentToday = spent
	}
}

// formSettings reads the settings form over the saved settings. A blank key
// keeps the saved one; "clearKey" removes it.
func formSettings(r *http.Request, saved settings.Settings) (settings.Settings, error) {
	if err := r.ParseForm(); err != nil {
		return saved, errors.New("formulário inválido")
	}
	st := saved
	if p := settings.ProviderKind(r.PostFormValue("provider")); p.Valid() {
		st.Provider = p
	}
	st.Model = strings.TrimSpace(r.PostFormValue("model"))
	st.BaseURL = strings.TrimSpace(r.PostFormValue("baseUrl"))
	if k := strings.TrimSpace(r.PostFormValue("apiKey")); k != "" {
		st.APIKey = k
	}
	if r.PostFormValue("clearKey") != "" {
		st.APIKey = ""
	}
	var err error
	if st.DailyTokenBudget, err = positive(r.PostFormValue("dailyTokenBudget")); err != nil {
		return st, fmt.Errorf("orçamento diário: %w", err)
	}
	if st.NewClaimsPerDay, err = positive(r.PostFormValue("newClaimsPerDay")); err != nil {
		return st, fmt.Errorf("novas Claims por dia: %w", err)
	}
	if raw := r.PostFormValue("newLinksPerDay"); raw != "" {
		if st.NewLinksPerDay, err = positive(raw); err != nil {
			return st, fmt.Errorf("novas conexões por dia: %w", err)
		}
	}
	if st.Provider == settings.ProviderOpenAI {
		if st.Model == "" {
			return st, errors.New("informe o modelo")
		}
		if st.BaseURL != "" {
			u, err := url.Parse(st.BaseURL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return st, errors.New("a URL base precisa começar com http:// ou https://")
			}
		}
	}
	return st, nil
}

func positive(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n <= 0 {
		return 0, errors.New("use um número inteiro maior que zero")
	}
	return n, nil
}

func (s *Server) handleSaveSettings(w http.ResponseWriter, r *http.Request) {
	if s.settings == nil {
		s.show(w, r, s.settingsScreen(nil, ""))
		return
	}
	saved, _ := s.settings.Load()
	st, err := formSettings(r, saved)
	if err != nil {
		v := s.settingsScreen(errorNotice("Não foi possível salvar: %v.", err), "")
		s.fillSettingsView(v.Settings, st)
		v.Settings.KeyMask, v.Settings.KeySource = maskOf(s, saved)
		s.show(w, r, v)
		return
	}
	if err := s.settings.Save(st); err != nil {
		s.log.Error("save settings", "err", err)
		s.show(w, r, s.settingsScreen(errorNotice("Não foi possível salvar as configurações: %v", err), ""))
		return
	}
	if ws := s.currentWorkspace(); ws != nil {
		ws.WakeExtraction()
	}
	s.show(w, r, s.settingsScreen(infoNotice("Configurações salvas."), ""))
}

func maskOf(s *Server, st settings.Settings) (mask, source string) {
	key, fromEnv := st.Key(s.settings.Getenv)
	switch {
	case key == "":
		return "", ""
	case fromEnv:
		return settings.Mask(key), "env"
	default:
		return settings.Mask(key), "saved"
	}
}

// testTimeout bounds "Testar conexão".
const testTimeout = 30 * time.Second

func (s *Server) handleTestSettings(w http.ResponseWriter, r *http.Request) {
	n := s.testConnection(r)
	s.render(w, http.StatusOK, "settingsTest", n)
}

func (s *Server) testConnection(r *http.Request) *notice {
	if s.settings == nil {
		return errorNotice("As configurações não estão disponíveis neste modo.")
	}
	saved, _ := s.settings.Load()
	st, err := formSettings(r, saved)
	if err != nil {
		return errorNotice("Confira o formulário: %v.", err)
	}
	p, err := s.settings.Provider(r.Context(), st)
	if err != nil {
		return errorNotice("%s", describeLLMError(err))
	}
	c := llm.NewClient(p, llm.Options{Timeout: testTimeout, Attempts: 1})
	resp, err := c.Generate(r.Context(), llm.Request{User: "Responda apenas com a palavra: ok", MaxTokens: 16})
	if err != nil {
		s.log.Warn("test connection", "provider", st.Provider, "kind", llm.KindOf(err))
		return errorNotice("%s", describeLLMError(err))
	}
	model := resp.Model
	if model == "" {
		model = st.Model
	}
	return infoNotice("Conexão funcionando: %s respondeu (%d tokens).", model, resp.Usage.Total)
}

// modelsView is the model field of the settings form.
type modelsView struct {
	Model   string
	Models  []llm.Model
	Problem string
}

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	v := modelsView{Model: strings.TrimSpace(r.FormValue("model"))}
	if s.settings == nil {
		v.Problem = "Lista de modelos indisponível neste modo."
		s.render(w, http.StatusOK, "modelField", v)
		return
	}
	saved, _ := s.settings.Load()
	st, err := formSettings(r, saved)
	if err != nil && st.Provider != settings.ProviderOpenAI {
		v.Problem = err.Error()
	}
	if v.Model == "" && st.Provider == settings.ProviderGemini {
		v.Model = llm.DefaultGeminiModel
	}
	if v.Problem == "" {
		v.Models, v.Problem = s.listModels(r.Context(), st)
	}
	s.render(w, http.StatusOK, "modelField", withCurrentModel(v))
}

// withCurrentModel prepends the current model, marked "(atual)", when the
// list does not offer it.
func withCurrentModel(v modelsView) modelsView {
	if len(v.Models) > 0 && v.Model != "" && !containsModel(v.Models, v.Model) {
		v.Models = append([]llm.Model{{ID: v.Model, Name: v.Model + " (atual)"}}, v.Models...)
	}
	return v
}

// modelCacheTTL is how long a fetched model list is reused.
const modelCacheTTL = 10 * time.Minute

// modelCache remembers the last successful model list per provider identity,
// so the settings page can render the list without asking the provider again.
type modelCache struct {
	mu      sync.Mutex
	now     func() time.Time
	entries map[string]modelCacheEntry
}

type modelCacheEntry struct {
	models  []llm.Model
	expires time.Time
}

func (c *modelCache) get(key string) ([]llm.Model, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || !c.now().Before(e.expires) {
		delete(c.entries, key)
		return nil, false
	}
	return append([]llm.Model(nil), e.models...), true
}

func (c *modelCache) put(key string, models []llm.Model) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]modelCacheEntry{}
	}
	c.entries[key] = modelCacheEntry{models: append([]llm.Model(nil), models...), expires: c.now().Add(modelCacheTTL)}
}

// modelCaches holds one cache per Server (the Server struct lives in
// server.go; keeping the cache here leaves it untouched).
var modelCaches sync.Map // *Server -> *modelCache

func (s *Server) modelCache() *modelCache {
	if c, ok := modelCaches.Load(s); ok {
		return c.(*modelCache)
	}
	c, _ := modelCaches.LoadOrStore(s, &modelCache{now: time.Now})
	return c.(*modelCache)
}

// modelKey identifies the model list st would fetch: provider, base URL and a
// hash of the API key actually used. The key itself is never stored.
func (s *Server) modelKey(st settings.Settings) string {
	key, _ := st.Key(s.settings.Getenv)
	sum := sha256.Sum256([]byte(key))
	return string(st.Provider) + "\x00" + st.BaseURL + "\x00" + hex.EncodeToString(sum[:])
}

func (s *Server) listModels(ctx context.Context, st settings.Settings) ([]llm.Model, string) {
	cache, key := s.modelCache(), s.modelKey(st)
	if models, ok := cache.get(key); ok {
		return models, ""
	}
	models, problem := s.fetchModels(ctx, st)
	if problem == "" && len(models) > 0 {
		cache.put(key, models)
	}
	return models, problem
}

func (s *Server) fetchModels(ctx context.Context, st settings.Settings) ([]llm.Model, string) {
	p, err := s.settings.Provider(ctx, st)
	if err != nil {
		return nil, describeLLMError(err)
	}
	lister, ok := p.(llm.ModelLister)
	if !ok {
		return nil, "Este provedor não lista modelos; digite o nome."
	}
	ctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	models, err := lister.Models(ctx)
	if err != nil {
		return nil, "Não foi possível listar os modelos: " + describeLLMError(err)
	}
	if len(models) == 0 {
		return nil, "O provedor não informou nenhum modelo; digite o nome."
	}
	return models, ""
}

func containsModel(ms []llm.Model, id string) bool {
	for _, m := range ms {
		if m.ID == id {
			return true
		}
	}
	return false
}

// describeLLMError says in Portuguese what went wrong with the LLM and what
// the user can do. It never includes the API key: provider messages do not
// carry it.
func describeLLMError(err error) string {
	var e *llm.Error
	msg := ""
	if errors.As(err, &e) && e.Message != "" {
		msg = strings.TrimRight(strings.TrimSpace(e.Message), ".")
	}
	withMsg := func(s string) string {
		if msg == "" {
			return s + "."
		}
		return s + ": " + msg + "."
	}
	switch llm.KindOf(err) {
	case llm.KindNotConfigured:
		return withMsg("Falta configurar o provedor de LLM em Configurações")
	case llm.KindAuth:
		return "A chave da API foi recusada pelo provedor. Confira a chave em Configurações."
	case llm.KindQuota:
		return "O provedor limitou as chamadas ou a cota da conta acabou (HTTP 429). A extração tenta de novo sozinha em alguns minutos."
	case llm.KindBudget:
		return withMsg("O orçamento diário de tokens deste computador acabou. A extração continua amanhã, ou aumente o orçamento em Configurações")
	case llm.KindNetwork:
		return "Não foi possível falar com o provedor. Confira a conexão com a internet ou a URL base."
	case llm.KindTimeout:
		return "O provedor demorou demais para responder."
	case llm.KindServer:
		return "O provedor falhou ao responder (erro do servidor). Tente de novo mais tarde."
	case llm.KindBadRequest:
		return withMsg("O provedor recusou o pedido. Confira o modelo")
	case llm.KindInvalidResponse:
		return withMsg("A resposta do modelo veio num formato inesperado")
	default:
		return "Erro inesperado: " + err.Error()
	}
}
