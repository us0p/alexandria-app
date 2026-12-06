package llm_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/us0p/alexandria-app/internal/llm"
)

type searcher struct{ on bool }

func (s searcher) Generate(context.Context, llm.Request) (llm.Response, error) {
	return llm.Response{Text: "ok"}, nil
}
func (s searcher) SupportsWebSearch() bool { return s.on }

func TestCanSearchFollowsTheProviderThroughWrappers(t *testing.T) {
	plain := llm.ProviderFunc(func(context.Context, llm.Request) (llm.Response, error) { return llm.Response{}, nil })
	wrap := func(p llm.Provider) llm.Provider { return llm.Wrap(p, p.Generate) }
	for _, tt := range []struct {
		name string
		p    llm.Provider
		want bool
	}{
		{"plain provider", plain, false},
		{"searching provider", searcher{true}, true},
		{"provider with search off", searcher{false}, false},
		{"client over searching", llm.NewClient(searcher{true}, llm.Options{}), true},
		{"client over plain", llm.NewClient(plain, llm.Options{}), false},
		{"wrapped over searching", wrap(searcher{true}), true},
		{"wrapped twice over searching", wrap(wrap(searcher{true})), true},
		{"wrapped over plain", wrap(plain), false},
		{"nil", nil, false},
	} {
		if got := llm.CanSearch(tt.p); got != tt.want {
			t.Errorf("%s: CanSearch = %v, want %v", tt.name, got, tt.want)
		}
	}
}

const groundedReply = `{"candidates":[{"content":{"role":"model","parts":[{"text":"Resposta."}]},"finishReason":"STOP",
	"groundingMetadata":{"groundingChunks":[
		{"web":{"uri":"https://example.com/a","title":" Page A "}},
		{"web":{"uri":"https://example.com/b","title":"Page B"}},
		{"web":{"uri":"https://example.com/a","title":"Page A again"}},
		{"web":{"title":"no uri"}}]}}],
	"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":5,"totalTokenCount":15}}`

func TestGeminiSendsTheSearchToolAndReadsTheSources(t *testing.T) {
	var body map[string]any
	g := geminiServer(t, func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		body = nil
		_ = json.Unmarshal(data, &body)
		_, _ = io.WriteString(w, groundedReply)
	})
	if !llm.CanSearch(g) {
		t.Fatal("a Gemini model should support web search")
	}
	resp, err := g.Generate(t.Context(), llm.Request{User: "x", WebSearch: true})
	if err != nil {
		t.Fatal(err)
	}
	tools, _ := body["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools = %v, want the search tool", body["tools"])
	}
	if tool, _ := tools[0].(map[string]any); tool["googleSearch"] == nil {
		t.Errorf("tool = %v, want googleSearch", tools[0])
	}
	want := []llm.Source{{Title: "Page A", URL: "https://example.com/a"}, {Title: "Page B", URL: "https://example.com/b"}}
	if len(resp.Sources) != 2 || resp.Sources[0] != want[0] || resp.Sources[1] != want[1] {
		t.Errorf("sources = %+v, want %+v", resp.Sources, want)
	}

	// Without the request flag there is no tool.
	if _, err := g.Generate(t.Context(), llm.Request{User: "x"}); err != nil {
		t.Fatal(err)
	}
	if body["tools"] != nil {
		t.Errorf("tools = %v without WebSearch", body["tools"])
	}
}

func TestGeminiModelsWithoutToolsDoNotSearch(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &body)
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`)
	}))
	t.Cleanup(srv.Close)
	g, err := llm.NewGemini(t.Context(), llm.GeminiConfig{APIKey: testKey, Model: "models/gemma-3-27b-it", BaseURL: srv.URL + "/", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if llm.CanSearch(g) {
		t.Error("a Gemma model has no search tool")
	}
	if _, err := g.Generate(t.Context(), llm.Request{User: "x", WebSearch: true}); err != nil {
		t.Fatal(err)
	}
	if body["tools"] != nil {
		t.Errorf("tools = %v, want none", body["tools"])
	}
}

func openAIModelServer(t *testing.T, model string, h http.HandlerFunc) *llm.OpenAI {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	o, err := llm.NewOpenAI(llm.OpenAIConfig{BaseURL: srv.URL + "/v1", APIKey: testKey, Model: model, HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestOpenAISearchModelsSendSearchOptionsAndReadCitations(t *testing.T) {
	var body map[string]any
	o := openAIModelServer(t, "gpt-4o-search-preview", func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &body)
		_, _ = io.WriteString(w, `{"model":"gpt-4o-search-preview","choices":[{"message":{"content":"Resposta","annotations":[
			{"type":"url_citation","url_citation":{"url":"https://example.com/a","title":"A"}},
			{"type":"url_citation","url_citation":{"url":"https://example.com/a","title":"A again"}},
			{"type":"file_citation"}]},"finish_reason":"stop"}],"usage":{"total_tokens":3}}`)
	})
	if !llm.CanSearch(o) {
		t.Fatal("a search-preview model should support web search")
	}
	resp, err := o.Generate(t.Context(), llm.Request{User: "x", Temperature: 0.4, WebSearch: true, Schema: map[string]any{"type": "object"}})
	if err != nil {
		t.Fatal(err)
	}
	if body["web_search_options"] == nil || body["temperature"] != nil || body["response_format"] != nil {
		t.Errorf("body = %v: want search options, no temperature, no response_format", body)
	}
	if len(resp.Sources) != 1 || resp.Sources[0] != (llm.Source{Title: "A", URL: "https://example.com/a"}) {
		t.Errorf("sources = %+v", resp.Sources)
	}
}

func TestOpenAIOtherModelsAnswerWithoutSearch(t *testing.T) {
	var body map[string]any
	o := openAIModelServer(t, "gpt-4o-mini", func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &body)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`)
	})
	if llm.CanSearch(o) {
		t.Error("gpt-4o-mini has no search in Chat Completions")
	}
	resp, err := o.Generate(t.Context(), llm.Request{User: "x", Temperature: 0, WebSearch: true})
	if err != nil {
		t.Fatal(err)
	}
	if body["web_search_options"] != nil || body["temperature"] != float64(0) {
		t.Errorf("body = %v: want no search options and the temperature kept", body)
	}
	if len(resp.Sources) != 0 {
		t.Errorf("sources = %+v", resp.Sources)
	}
}
