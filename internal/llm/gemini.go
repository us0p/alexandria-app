package llm

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"google.golang.org/genai"
)

// DefaultGeminiModel is a fast, inexpensive Gemini model that supports
// structured output. The 2.5 generation is closed to new API keys.
const DefaultGeminiModel = "gemini-3.5-flash-lite"

// GeminiConfig configures the Gemini provider.
type GeminiConfig struct {
	APIKey string
	// Model defaults to DefaultGeminiModel.
	Model string
	// BaseURL overrides the API endpoint; tests point it at a local server.
	BaseURL string
	// HTTPClient defaults to a plain http.Client.
	HTTPClient *http.Client
}

// Gemini is the Provider for Google's Gemini API, through the official SDK.
type Gemini struct {
	client *genai.Client
	model  string
}

// NewGemini builds a Gemini provider. It does not call the network.
func NewGemini(ctx context.Context, cfg GeminiConfig) (*Gemini, error) {
	if cfg.APIKey == "" {
		return nil, &Error{Kind: KindNotConfigured, Message: "falta a chave da API do Gemini", Code: CodeMissingKey}
	}
	if cfg.Model == "" {
		cfg.Model = DefaultGeminiModel
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{}
	}
	cc := &genai.ClientConfig{
		APIKey:     cfg.APIKey,
		Backend:    genai.BackendGeminiAPI,
		HTTPClient: cfg.HTTPClient,
	}
	if cfg.BaseURL != "" {
		cc.HTTPOptions.BaseURL = cfg.BaseURL
	}
	client, err := genai.NewClient(ctx, cc)
	if err != nil {
		return nil, &Error{Kind: KindNotConfigured, Message: "não foi possível criar o cliente do Gemini", Code: CodeClientFailed, Err: err}
	}
	return &Gemini{client: client, model: strings.TrimPrefix(cfg.Model, "models/")}, nil
}

// Generate implements Provider.
func (g *Gemini) Generate(ctx context.Context, req Request) (Response, error) {
	temp := float32(req.Temperature)
	cfg := &genai.GenerateContentConfig{Temperature: &temp}
	if req.System != "" {
		cfg.SystemInstruction = genai.NewContentFromText(req.System, genai.RoleUser)
	}
	if req.MaxTokens > 0 {
		cfg.MaxOutputTokens = int32(min(req.MaxTokens, 1<<30))
	}
	if req.Schema != nil {
		cfg.ResponseMIMEType = "application/json"
		cfg.ResponseJsonSchema = req.Schema
	}
	if req.WebSearch && g.SupportsWebSearch() {
		cfg.Tools = []*genai.Tool{{GoogleSearch: &genai.GoogleSearch{}}}
	}
	resp, err := g.client.Models.GenerateContent(ctx, g.model, genai.Text(req.User), cfg)
	if err != nil {
		return Response{}, geminiError(err)
	}
	out := Response{Text: resp.Text(), Model: g.model, Provider: "gemini"}
	if resp.ModelVersion != "" {
		out.Model = resp.ModelVersion
	}
	out.Sources = geminiSources(resp)
	if u := resp.UsageMetadata; u != nil {
		out.Usage = Usage{
			Input:  int(u.PromptTokenCount),
			Output: int(u.CandidatesTokenCount),
			Total:  int(u.TotalTokenCount),
		}
	}
	if out.Text == "" {
		reason := "resposta vazia"
		if len(resp.Candidates) > 0 && resp.Candidates[0].FinishReason != "" {
			reason += " (" + string(resp.Candidates[0].FinishReason) + ")"
		}
		return out, &Error{Kind: KindInvalidResponse, Message: reason}
	}
	return out, nil
}

// SupportsWebSearch implements WebSearcher. Gemini's Google Search grounding
// is available to the Gemini models; the open Gemma models served by the same
// API have no tools.
func (g *Gemini) SupportsWebSearch() bool {
	return !strings.HasPrefix(strings.ToLower(g.model), "gemma")
}

// geminiSources reads the pages a grounded answer cites.
func geminiSources(resp *genai.GenerateContentResponse) []Source {
	var out []Source
	for _, c := range resp.Candidates {
		if c == nil || c.GroundingMetadata == nil {
			continue
		}
		for _, ch := range c.GroundingMetadata.GroundingChunks {
			if ch != nil && ch.Web != nil {
				out = append(out, Source{Title: strings.TrimSpace(ch.Web.Title), URL: ch.Web.URI})
			}
		}
	}
	return dedupSources(out)
}

// Models implements ModelLister: the models that support generateContent,
// sorted by id.
func (g *Gemini) Models(ctx context.Context) ([]Model, error) {
	var out []Model
	for m, err := range g.client.Models.All(ctx) {
		if err != nil {
			return nil, geminiError(err)
		}
		if !slices.Contains(m.SupportedActions, "generateContent") {
			continue
		}
		id := strings.TrimPrefix(m.Name, "models/")
		name := m.DisplayName
		if name == "" {
			name = id
		}
		out = append(out, Model{ID: id, Name: name})
	}
	slices.SortFunc(out, func(a, b Model) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

// geminiError classifies an SDK error. The Gemini API reports a bad key as
// 400 INVALID_ARGUMENT with reason API_KEY_INVALID.
func geminiError(err error) error {
	var api genai.APIError
	if errors.As(err, &api) {
		e := statusError(api.Code, api.Message)
		if api.Code == http.StatusBadRequest && apiKeyInvalid(api) {
			e.Kind = KindAuth
		}
		e.Err = err
		return e
	}
	return classify(err)
}

func apiKeyInvalid(api genai.APIError) bool {
	if strings.Contains(strings.ToLower(api.Message), "api key") {
		return true
	}
	for _, d := range api.Details {
		if r, _ := d["reason"].(string); r == "API_KEY_INVALID" {
			return true
		}
	}
	return false
}
