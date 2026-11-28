package llm_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/llm"
)

const testKey = "test-key-123"

// geminiServer is a local stand-in for the Gemini API.
func geminiServer(t *testing.T, h http.HandlerFunc) *llm.Gemini {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	g, err := llm.NewGemini(t.Context(), llm.GeminiConfig{APIKey: testKey, Model: "gemini-test", BaseURL: srv.URL + "/", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestGeminiGenerateSendsStructuredRequestAndReadsUsage(t *testing.T) {
	var body map[string]any
	var path, key, rawQuery string
	g := geminiServer(t, func(w http.ResponseWriter, r *http.Request) {
		path, key, rawQuery = r.URL.Path, r.Header.Get("x-goog-api-key"), r.URL.RawQuery
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &body)
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"{\"claims\":[]}"}]},"finishReason":"STOP"}],
			"usageMetadata":{"promptTokenCount":120,"candidatesTokenCount":30,"totalTokenCount":155},"modelVersion":"gemini-test-001"}`)
	})

	resp, err := g.Generate(t.Context(), llm.Request{
		System: "extract", User: "note text", Temperature: 0.2, MaxTokens: 512,
		Schema: map[string]any{"type": "object"},
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if resp.Text != `{"claims":[]}` || resp.Model != "gemini-test-001" {
		t.Errorf("resp = %+v", resp)
	}
	if resp.Usage != (llm.Usage{Input: 120, Output: 30, Total: 155}) {
		t.Errorf("usage = %+v", resp.Usage)
	}
	if !strings.HasSuffix(path, "/models/gemini-test:generateContent") {
		t.Errorf("path = %q", path)
	}
	if key != testKey || strings.Contains(rawQuery, testKey) {
		t.Errorf("key sent as header %q, query %q: want header only", key, rawQuery)
	}
	gen, _ := body["generationConfig"].(map[string]any)
	if gen["responseMimeType"] != "application/json" || gen["responseJsonSchema"] == nil || gen["maxOutputTokens"] != float64(512) {
		t.Errorf("generationConfig = %v", gen)
	}
	if body["systemInstruction"] == nil {
		t.Error("system prompt not sent")
	}
}

func TestGeminiErrorsAreClassified(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   llm.Kind
	}{
		{400, `{"error":{"code":400,"message":"API key not valid. Please pass a valid API key.","status":"INVALID_ARGUMENT","details":[{"reason":"API_KEY_INVALID"}]}}`, llm.KindAuth},
		{403, `{"error":{"code":403,"message":"permission denied","status":"PERMISSION_DENIED"}}`, llm.KindAuth},
		{429, `{"error":{"code":429,"message":"quota exceeded","status":"RESOURCE_EXHAUSTED"}}`, llm.KindQuota},
		{503, `{"error":{"code":503,"message":"overloaded","status":"UNAVAILABLE"}}`, llm.KindServer},
		{404, `{"error":{"code":404,"message":"model not found","status":"NOT_FOUND"}}`, llm.KindBadRequest},
	}
	for _, c := range cases {
		g := geminiServer(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(c.status)
			_, _ = io.WriteString(w, c.body)
		})
		_, err := g.Generate(t.Context(), llm.Request{User: "x"})
		if got := llm.KindOf(err); got != c.want {
			t.Errorf("HTTP %d: kind %q (%v), want %q", c.status, got, err, c.want)
		}
		if err != nil && strings.Contains(err.Error(), testKey) {
			t.Errorf("HTTP %d: error leaks the key: %v", c.status, err)
		}
	}
}

func TestGeminiEmptyAnswerIsInvalidResponse(t *testing.T) {
	g := geminiServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"candidates":[{"finishReason":"SAFETY"}],"usageMetadata":{"promptTokenCount":5,"totalTokenCount":5}}`)
	})
	resp, err := g.Generate(t.Context(), llm.Request{User: "x"})
	if llm.KindOf(err) != llm.KindInvalidResponse || !strings.Contains(err.Error(), "SAFETY") {
		t.Fatalf("err = %v, want invalid response mentioning SAFETY", err)
	}
	if resp.Usage.Total != 5 {
		t.Errorf("usage of the failed call = %+v, want it kept", resp.Usage)
	}
}

func TestGeminiModelsListsOnlyGenerateContentModels(t *testing.T) {
	g := geminiServer(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/models") {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"models":[
			{"name":"models/gemini-b","displayName":"Gemini B","supportedGenerationMethods":["generateContent","countTokens"]},
			{"name":"models/embedding-001","displayName":"Embedding","supportedGenerationMethods":["embedContent"]},
			{"name":"models/gemini-a","supportedGenerationMethods":["generateContent"]}]}`)
	})
	models, err := g.Models(t.Context())
	if err != nil {
		t.Fatalf("Models: %v", err)
	}
	want := []llm.Model{{ID: "gemini-a", Name: "gemini-a"}, {ID: "gemini-b", Name: "Gemini B"}}
	if len(models) != 2 || models[0] != want[0] || models[1] != want[1] {
		t.Errorf("models = %+v, want %+v", models, want)
	}
}

func TestNewGeminiNeedsAKey(t *testing.T) {
	if _, err := llm.NewGemini(t.Context(), llm.GeminiConfig{}); llm.KindOf(err) != llm.KindNotConfigured {
		t.Errorf("err = %v, want not configured", err)
	}
}
