package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

// DefaultOpenAIBaseURL is OpenAI's API. A local Ollama is
// http://localhost:11434/v1.
const DefaultOpenAIBaseURL = "https://api.openai.com/v1"

// OpenAIConfig configures an OpenAI-compatible provider.
type OpenAIConfig struct {
	// BaseURL is the API root, ending in /v1. Defaults to OpenAI.
	BaseURL string
	// APIKey is sent as a bearer token; a local Ollama needs none.
	APIKey string
	Model  string
	// HTTPClient defaults to a plain http.Client.
	HTTPClient *http.Client
}

// OpenAI is the Provider for any OpenAI-compatible Chat Completions API:
// OpenAI itself, Ollama and other local servers.
type OpenAI struct {
	cfg OpenAIConfig
}

// NewOpenAI builds an OpenAI-compatible provider. It does not call the network.
func NewOpenAI(cfg OpenAIConfig) (*OpenAI, error) {
	if cfg.Model == "" {
		return nil, &Error{Kind: KindNotConfigured, Message: "falta o modelo", Code: CodeMissingModel}
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultOpenAIBaseURL
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{}
	}
	return &OpenAI{cfg: cfg}, nil
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model          string          `json:"model"`
	Messages       []chatMessage   `json:"messages"`
	Temperature    *float64        `json:"temperature,omitempty"`
	MaxTokens      int             `json:"max_tokens,omitempty"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
	// WebSearchOptions turns on the built-in search of the search models.
	WebSearchOptions *struct{} `json:"web_search_options,omitempty"`
}

type responseFormat struct {
	Type       string      `json:"type"`
	JSONSchema *jsonSchema `json:"json_schema,omitempty"`
}

type jsonSchema struct {
	Name   string         `json:"name"`
	Schema map[string]any `json:"schema"`
	Strict bool           `json:"strict"`
}

type chatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content     string `json:"content"`
			Refusal     string `json:"refusal"`
			Annotations []struct {
				Type        string `json:"type"`
				URLCitation struct {
					URL   string `json:"url"`
					Title string `json:"title"`
				} `json:"url_citation"`
			} `json:"annotations"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

type apiErrorBody struct {
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
}

// Generate implements Provider.
func (o *OpenAI) Generate(ctx context.Context, req Request) (Response, error) {
	body := chatRequest{Model: o.cfg.Model, MaxTokens: req.MaxTokens}
	if req.WebSearch && o.SupportsWebSearch() {
		// The search models reject a temperature and structured output.
		body.WebSearchOptions = &struct{}{}
		req.Schema = nil
	} else {
		body.Temperature = &req.Temperature
	}
	if req.System != "" {
		body.Messages = append(body.Messages, chatMessage{Role: "system", Content: req.System})
	}
	body.Messages = append(body.Messages, chatMessage{Role: "user", Content: req.User})
	if req.Schema != nil {
		name := req.SchemaName
		if name == "" {
			name = "response"
		}
		body.ResponseFormat = &responseFormat{Type: "json_schema", JSONSchema: &jsonSchema{Name: name, Schema: req.Schema, Strict: true}}
	}
	var out chatResponse
	if err := o.do(ctx, http.MethodPost, "/chat/completions", body, &out); err != nil {
		return Response{}, err
	}
	resp := Response{Model: out.Model, Provider: "openai", Usage: Usage{
		Input:  out.Usage.PromptTokens,
		Output: out.Usage.CompletionTokens,
		Total:  out.Usage.TotalTokens,
	}}
	if resp.Model == "" {
		resp.Model = o.cfg.Model
	}
	if len(out.Choices) == 0 {
		return resp, &Error{Kind: KindInvalidResponse, Message: "resposta sem conteúdo", Code: CodeEmptyResponse}
	}
	c := out.Choices[0]
	if c.Message.Refusal != "" {
		return resp, &Error{Kind: KindInvalidResponse, Message: "o modelo recusou: " + c.Message.Refusal, Code: CodeModelRefused, Args: []any{"reason", c.Message.Refusal}}
	}
	resp.Text = c.Message.Content
	for _, a := range c.Message.Annotations {
		if a.Type == "url_citation" {
			resp.Sources = append(resp.Sources, Source{Title: strings.TrimSpace(a.URLCitation.Title), URL: a.URLCitation.URL})
		}
	}
	resp.Sources = dedupSources(resp.Sources)
	if resp.Text == "" {
		return resp, &Error{Kind: KindInvalidResponse, Message: "resposta vazia (" + c.FinishReason + ")", Code: CodeEmptyFinish, Args: []any{"reason", c.FinishReason}}
	}
	return resp, nil
}

// SupportsWebSearch implements WebSearcher. Chat Completions has web search
// only on OpenAI's own search models (for example gpt-4o-search-preview).
// Ollama and the other OpenAI-compatible servers have none.
func (o *OpenAI) SupportsWebSearch() bool {
	return strings.Contains(strings.ToLower(o.cfg.Model), "-search-")
}

// Models implements ModelLister with GET /models.
func (o *OpenAI) Models(ctx context.Context) ([]Model, error) {
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := o.do(ctx, http.MethodGet, "/models", nil, &out); err != nil {
		return nil, err
	}
	models := make([]Model, 0, len(out.Data))
	for _, m := range out.Data {
		models = append(models, Model{ID: m.ID, Name: m.ID})
	}
	slices.SortFunc(models, func(a, b Model) int { return strings.Compare(a.ID, b.ID) })
	return models, nil
}

func (o *OpenAI) do(ctx context.Context, method, path string, in, out any) error {
	var reqBody io.Reader = http.NoBody
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return &Error{Kind: KindBadRequest, Message: err.Error()}
		}
		reqBody = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, o.cfg.BaseURL+path, reqBody)
	if err != nil {
		return &Error{Kind: KindNotConfigured, Message: "URL base inválida", Code: CodeInvalidBaseURL}
	}
	req.Header.Set("Content-Type", "application/json")
	if o.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+o.cfg.APIKey)
	}
	res, err := o.cfg.HTTPClient.Do(req)
	if err != nil {
		return classify(err)
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return classify(err)
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		var eb apiErrorBody
		msg := strings.TrimSpace(string(data))
		if json.Unmarshal(data, &eb) == nil && eb.Error.Message != "" {
			msg = eb.Error.Message
		}
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return statusError(res.StatusCode, msg)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return &Error{Kind: KindInvalidResponse, Message: fmt.Sprintf("resposta não é JSON: %v", err), Code: CodeNotJSON, Args: []any{"err", err}}
	}
	return nil
}
