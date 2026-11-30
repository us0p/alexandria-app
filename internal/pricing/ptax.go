package pricing

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DefaultPTAXURL is the Banco Central Olinda PTAX service (no API key).
const DefaultPTAXURL = "https://olinda.bcb.gov.br/olinda/servico/PTAX/versao/v1/odata/CotacaoDolarPeriodo"

// DayLayout is how days key the rate map.
const DayLayout = "2006-01-02"

// ptaxURL builds the CotacaoDolarPeriodo query for the inclusive range.
func ptaxURL(base string, from, to time.Time) string {
	return base + "(dataInicial=@dataInicial,dataFinalCotacao=@dataFinalCotacao)" +
		"?@dataInicial='" + from.Format("01-02-2006") + "'" +
		"&@dataFinalCotacao='" + to.Format("01-02-2006") + "'" +
		"&$format=json"
}

// parsePTAX reads the Olinda response into the selling rate per day. A day
// has several bulletins; the last one by time wins (the closing PTAX).
func parsePTAX(r io.Reader) (map[string]float64, error) {
	var doc struct {
		Value []struct {
			Venda *float64 `json:"cotacaoVenda"`
			When  string   `json:"dataHoraCotacao"`
		} `json:"value"`
	}
	if err := json.NewDecoder(io.LimitReader(r, maxBody)).Decode(&doc); err != nil {
		return nil, fmt.Errorf("read the PTAX response: %w", err)
	}
	rates := map[string]float64{}
	latest := map[string]string{}
	for _, v := range doc.Value {
		if v.Venda == nil || *v.Venda <= 0 || len(v.When) < len(DayLayout) {
			continue
		}
		day := v.When[:len(DayLayout)]
		if _, err := time.Parse(DayLayout, day); err != nil {
			continue
		}
		if v.When >= latest[day] {
			latest[day] = v.When
			rates[day] = *v.Venda
		}
	}
	return rates, nil
}

// fetchPTAX downloads the rates from..to (inclusive).
func fetchPTAX(ctx context.Context, c *http.Client, base string, from, to time.Time) (map[string]float64, error) {
	body, err := getJSON(ctx, c, ptaxURL(strings.TrimRight(base, "/"), from, to))
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	return parsePTAX(body)
}
