package web

import (
	"net/http"
	"net/url"
	"strconv"
	"testing"
)

// hoje is the body of Hoje, whose Daily Review card shows the Streak.
func hoje(t *testing.T, srv *Server) string {
	t.Helper()
	return do(t, srv, http.MethodGet, "/").Body.String()
}

func TestHojeStreakCountsAFocusedDailyReview(t *testing.T) {
	srv, ws := reviewServer(t, 3)
	mustContain(t, post(t, srv, "/focus/save", url.Values{"topic": {"recursao"}}).Body.String(), "Foco salvo.")
	mustContain(t, hoje(t, srv), "0 dias")

	post(t, srv, "/review/start", nil)
	b, ok, err := ws.OpenBlock(t.Context())
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	for i := range b.Items {
		post(t, srv, "/review/answer", url.Values{"block": {b.ID}, "position": {strconv.Itoa(i)}, "answer": {"certo"}})
	}
	mustContain(t, do(t, srv, http.MethodGet, "/review/blocks/"+b.ID+"/done").Body.String(), "Sequência de 1 dia")
	mustContain(t, hoje(t, srv), "1 dia")
}

func TestHojeStreakCountsAFocusSession(t *testing.T) {
	srv, ws := reviewServer(t, 3)
	post(t, srv, "/focus/session/start", url.Values{"topic": {"recursao"}, "size": {"10"}})
	b, ok, err := ws.OpenFocusSession(t.Context())
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	mustContain(t, hoje(t, srv), "0 dias")
	for i := range b.Items {
		post(t, srv, "/review/answer", url.Values{"block": {b.ID}, "position": {strconv.Itoa(i)}, "answer": {"certo"}})
	}
	mustContain(t, do(t, srv, http.MethodGet, "/review/blocks/"+b.ID+"/done").Body.String(), "Sessão de foco concluída", "Sequência de 1 dia")
	mustContain(t, hoje(t, srv), "1 dia")
}

func TestHojeStreakIgnoresAnAllSkippedFocusSession(t *testing.T) {
	srv, ws := reviewServer(t, 3)
	post(t, srv, "/focus/session/start", url.Values{"topic": {"recursao"}, "size": {"10"}})
	b, _, _ := ws.OpenFocusSession(t.Context())
	for i := range b.Items {
		post(t, srv, "/review/skip", url.Values{"block": {b.ID}, "position": {strconv.Itoa(i)}})
	}
	mustContain(t, hoje(t, srv), "0 dias")
}
