// Package pricing fetches and caches the two public feeds behind AI Cost
// (ADR 0008): the OpenRouter model catalog, for USD prices per token, and the
// Banco Central PTAX, for the USD to BRL rate. Both are fetched in the
// background and cached under the user cache directory, never in the Library
// or the event log. Nothing here waits on the network at request time.
package pricing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// DefaultCatalogURL is OpenRouter's public model catalog (no API key).
const DefaultCatalogURL = "https://openrouter.ai/api/v1/models"

// maxBody caps what a feed may send us.
const maxBody = 32 << 20

// Price is a model's USD price per token. Known is false when the catalog
// lists the model without a usable price (null or "-1").
type Price struct {
	Known          bool    `json:"known"`
	InputPerToken  float64 `json:"input"`
	OutputPerToken float64 `json:"output"`
}

// parseCatalog reads the catalog JSON into prices by OpenRouter model id.
func parseCatalog(r io.Reader) (map[string]Price, error) {
	var doc struct {
		Data []struct {
			ID      string `json:"id"`
			Pricing struct {
				Prompt     json.RawMessage `json:"prompt"`
				Completion json.RawMessage `json:"completion"`
			} `json:"pricing"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(r, maxBody)).Decode(&doc); err != nil {
		return nil, fmt.Errorf("read the model catalog: %w", err)
	}
	if len(doc.Data) == 0 {
		return nil, errors.New("the model catalog is empty")
	}
	out := make(map[string]Price, len(doc.Data))
	for _, m := range doc.Data {
		if m.ID == "" {
			continue
		}
		in, ok1 := parseUSD(m.Pricing.Prompt)
		outp, ok2 := parseUSD(m.Pricing.Completion)
		if ok1 && ok2 {
			out[m.ID] = Price{Known: true, InputPerToken: in, OutputPerToken: outp}
		} else {
			out[m.ID] = Price{}
		}
	}
	return out, nil
}

// parseUSD reads a price given as a decimal string or number. Null, empty,
// malformed and negative values ("-1" means dynamic pricing) are unknown.
func parseUSD(raw json.RawMessage) (float64, bool) {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	if s == "" || s == "null" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 {
		return 0, false
	}
	return v, true
}

func getJSON(ctx context.Context, c *http.Client, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return resp.Body, nil
}

// fetchCatalog downloads and parses the catalog at url.
func fetchCatalog(ctx context.Context, c *http.Client, url string) (map[string]Price, error) {
	body, err := getJSON(ctx, c, url)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	return parseCatalog(body)
}
