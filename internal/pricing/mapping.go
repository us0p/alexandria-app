package pricing

import (
	"net"
	"net/url"
	"regexp"
	"strings"
)

// ModelRef is the provider setup an LLM call used, as settings store it.
type ModelRef struct {
	// Provider is "gemini" or "openai" (settings.ProviderKind).
	Provider string
	// Model is the provider's own model name.
	Model string
	// BaseURL is the OpenAI-compatible API root; empty means OpenAI itself.
	BaseURL string
}

var (
	// gemini-2.5-flash-001
	numberedVersion = regexp.MustCompile(`-\d{3}$`)
	// gpt-4o-mini-2024-07-18
	dateVersion = regexp.MustCompile(`-\d{4}-\d{2}-\d{2}$`)
)

// IsLocal reports whether baseURL points at this machine or a private
// network (Ollama, LM Studio...): such calls cost nothing and are not
// looked up.
func IsLocal(baseURL string) bool {
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		return false
	}
	if !strings.Contains(baseURL, "://") {
		baseURL = "http://" + baseURL
	}
	u, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	switch {
	case h == "":
		return false
	case h == "localhost", strings.HasSuffix(h, ".localhost"), strings.HasSuffix(h, ".local"),
		strings.HasSuffix(h, ".internal"), strings.HasSuffix(h, ".lan"):
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() {
			return true
		}
		// Carrier-grade NAT, used by Tailscale: 100.64.0.0/10.
		v4 := ip.To4()
		return v4 != nil && v4[0] == 100 && v4[1]&0xc0 == 64
	}
	// A bare host name such as "ollama" (a container on the same network).
	return !strings.Contains(h, ".")
}

// candidates lists the OpenRouter ids that may name ref's model, most
// specific first. It never invents a vendor: a model maps only when its
// provider pins the prefix. The catalog decides which candidate exists.
func candidates(ref ModelRef) []string {
	m := strings.ToLower(strings.TrimSpace(ref.Model))
	m = strings.TrimPrefix(m, "models/")
	if m == "" {
		return nil
	}
	var prefix string
	var variants []string
	switch ref.Provider {
	case "gemini":
		prefix = "google/"
		variants = []string{strings.TrimSuffix(m, "-latest"), numberedVersion.ReplaceAllString(m, "")}
	case "openai":
		host := ""
		if u, err := url.Parse(ref.BaseURL); err == nil {
			host = strings.ToLower(u.Hostname())
		}
		switch {
		case strings.Contains(m, "/"):
			// Already an OpenRouter-style id (OpenRouter as the endpoint).
			return []string{m}
		case strings.TrimSpace(ref.BaseURL) == "" || host == "api.openai.com":
			prefix = "openai/"
			variants = []string{dateVersion.ReplaceAllString(m, "")}
		default:
			// Some other hosted endpoint: its model names are its own.
			return nil
		}
	default:
		return nil
	}
	out := []string{prefix + m}
	for _, v := range variants {
		if v != m && v != "" {
			out = append(out, prefix+v)
		}
	}
	return out
}

// OpenRouterID returns the catalog id for ref among the ids that exist, or
// "" when none matches: the price is then unavailable, never guessed.
func OpenRouterID(ref ModelRef, exists func(id string) bool) string {
	for _, c := range candidates(ref) {
		if exists(c) {
			return c
		}
	}
	return ""
}
