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

func openAIServer(t *testing.T, key string, h http.HandlerFunc) *llm.OpenAI {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	o, err := llm.NewOpenAI(llm.OpenAIConfig{BaseURL: srv.URL + "/v1/", APIKey: key, Model: "llama3", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestOpenAIGenerateSendsJSONSchemaAndReadsUsage(t *testing.T) {
	var got map[string]any
	var path, auth string
	o := openAIServer(t, testKey, func(w http.ResponseWriter, r *http.Request) {
		path, auth = r.URL.Path, r.Header.Get("Authorization")
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &got)
		_, _ = io.WriteString(w, `{"model":"llama3:8b","choices":[{"message":{"role":"assistant","content":"{\"claims\":[]}"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":50,"completion_tokens":10,"total_tokens":60}}`)
	})

	resp, err := o.Generate(t.Context(), llm.Request{System: "sys", User: "usr", Schema: map[string]any{"type": "object"}, SchemaName: "claims", MaxTokens: 100})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if resp.Text != `{"claims":[]}` || resp.Model != "llama3:8b" || resp.Usage != (llm.Usage{Input: 50, Output: 10, Total: 60}) {
		t.Errorf("resp = %+v", resp)
	}
	if path != "/v1/chat/completions" || auth != "Bearer "+testKey {
		t.Errorf("path %q auth %q", path, auth)
	}
	msgs, _ := got["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("messages = %v", got["messages"])
	}
	rf, _ := got["response_format"].(map[string]any)
	js, _ := rf["json_schema"].(map[string]any)
	if rf["type"] != "json_schema" || js["name"] != "claims" || js["strict"] != true {
		t.Errorf("response_format = %v", rf)
	}
}

func TestOpenAIWithoutKeySendsNoAuthorization(t *testing.T) {
	var auth []string
	o := openAIServer(t, "", func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Values("Authorization")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"hi"}}]}`)
	})
	resp, err := o.Generate(t.Context(), llm.Request{User: "x"})
	if err != nil || resp.Text != "hi" || resp.Model != "llama3" {
		t.Fatalf("resp %+v err %v", resp, err)
	}
	if len(auth) != 0 {
		t.Errorf("Authorization = %v, want none", auth)
	}
}

func TestOpenAIErrorsAreClassified(t *testing.T) {
	cases := []struct {
		status int
		want   llm.Kind
	}{
		{401, llm.KindAuth}, {429, llm.KindQuota}, {500, llm.KindServer}, {400, llm.KindBadRequest},
	}
	for _, c := range cases {
		o := openAIServer(t, testKey, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(c.status)
			_, _ = io.WriteString(w, `{"error":{"message":"nope"}}`)
		})
		_, err := o.Generate(t.Context(), llm.Request{User: "x"})
		if llm.KindOf(err) != c.want || !strings.Contains(err.Error(), "nope") {
			t.Errorf("HTTP %d: %v, want %s with the provider message", c.status, err, c.want)
		}
		if strings.Contains(err.Error(), testKey) {
			t.Errorf("error leaks the key: %v", err)
		}
	}
}

func TestOpenAIBadAnswers(t *testing.T) {
	for name, body := range map[string]string{
		"no choices": `{"choices":[]}`,
		"refusal":    `{"choices":[{"message":{"refusal":"no"}}]}`,
		"empty":      `{"choices":[{"message":{"content":""},"finish_reason":"length"}]}`,
		"not json":   `<html>`,
	} {
		o := openAIServer(t, "", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) })
		if _, err := o.Generate(t.Context(), llm.Request{User: "x"}); llm.KindOf(err) != llm.KindInvalidResponse {
			t.Errorf("%s: err = %v, want invalid response", name, err)
		}
	}
}

func TestOpenAIUnreachableIsNetwork(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	o, _ := llm.NewOpenAI(llm.OpenAIConfig{BaseURL: url, Model: "m"})
	if _, err := o.Generate(t.Context(), llm.Request{}); llm.KindOf(err) != llm.KindNetwork {
		t.Errorf("err = %v, want network", err)
	}
}

func TestOpenAIModels(t *testing.T) {
	o := openAIServer(t, "", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"qwen"},{"id":"llama3"}]}`)
	})
	models, err := o.Models(t.Context())
	if err != nil || len(models) != 2 || models[0].ID != "llama3" {
		t.Errorf("models %+v err %v", models, err)
	}
}

func TestNewOpenAINeedsAModel(t *testing.T) {
	if _, err := llm.NewOpenAI(llm.OpenAIConfig{}); llm.KindOf(err) != llm.KindNotConfigured {
		t.Errorf("err = %v", err)
	}
}
