package web

import (
	"net/http"
	"net/url"
	"strconv"
	"testing"
)

// A wrong answer in the Daily Review reaches the column and the reader, and
// "Já reli" clears it, with the real Workspace behind.
func TestRereadFromADailyReviewAnswerEndToEnd(t *testing.T) {
	srv, ws := reviewServer(t, 3)
	post(t, srv, "/review/start", nil)
	b, _, err := ws.OpenBlock(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for pos, text := range []string{"não lembro", "meio certo", "certo"} {
		post(t, srv, "/review/answer", url.Values{"block": {b.ID}, "position": {strconv.Itoa(pos)}, "answer": {text}})
	}
	days, err := ws.Rereads(t.Context())
	if err != nil || len(days) != 1 || len(days[0].Items) != 1 {
		t.Fatalf("rereads = %+v, %v", days, err)
	}
	it := days[0].Items[0]

	body := do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, body, ">Hoje</h3>", "Errada", "×2", "Revisão diária", `data-reread-id="`+it.ID+`"`, `data-note-path="recursion.md"`, "linhas ")
	body = do(t, srv, http.MethodGet, rereadHref(it.NotePath, it.StartLine, it.EndLine)).Body.String()
	mustContain(t, body, "c-rereadbar", "Você respondeu: não lembro", "Você respondeu: meio certo", `id="passage"`, "✓ Já reli")

	mustContain(t, post(t, srv, "/rereads/"+it.ID+"/done", nil).Body.String(), `id="reread-count"`, "hidden")
	mustContain(t, do(t, srv, http.MethodGet, "/").Body.String(), "Nada para reler por enquanto.")
	mustContain(t, post(t, srv, "/rereads/"+it.ID+"/done", nil).Body.String(), "Esse trecho já saiu de Para reler.")
}
