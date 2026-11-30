package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/us0p/alexandria-app/internal/workspace"
)

// playLevel1 plays level 1 of "recursao" with every answer right.
func playLevel1(t *testing.T, srv *Server, ws *workspace.Workspace) {
	t.Helper()
	post(t, srv, "/challenges/start", url.Values{"topic": {"recursao"}, "level": {"1"}})
	open, ok, err := ws.OpenChallenge(t.Context())
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	for i := range open.Items {
		post(t, srv, "/challenges/runs/"+open.ID+"/answer", answerForm(open.Questions[i], i, true))
	}
}

func TestDashboardShowsTheDailyMissions(t *testing.T) {
	srv, ws := reviewServer(t, 12)
	body := do(t, srv, http.MethodGet, "/").Body.String()
	// 10 due: only "Adicionar conhecimento" is eligible besides the Daily
	// Review, and the extraction of 12 new Claims today met it.
	mustContain(t, body, "Missões do dia", "Concluir a Revisão diária", "Adicionar conhecimento", "✓</span> Feita", "○</span> A fazer",
		"+10 de 40 Moedas hoje", "Complete todas para ganhar +10 de bônus.", `data-countup="0"`, "Começar a Revisão diária",
		`href="/progress"`, `class="c-daily__coins" href="/shop"`)
	mustNotContain(t, body, `action="/missions/swap"`, "c-banner", "Você pode trocar")
	// Nothing to swap to.
	mustContain(t, post(t, srv, "/missions/swap", url.Values{"mission": {"add_knowledge"}}).Body.String(), "Esta missão não pode ser trocada.")

	b, err := ws.StartBlock(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for i := range b.Items {
		if _, err := ws.Answer(t.Context(), b.ID, i, "certo"); err != nil {
			t.Fatal(err)
		}
	}
	body = do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, body, "+30 de 40 Moedas hoje", "Bônus de +10 por completar todas", `data-countup="20"`)
	mustNotContain(t, body, "○</span> A fazer")
}

func TestCelebrationBannerUntilDismissed(t *testing.T) {
	srv, ws := seenServer(t, 10)
	playLevel1(t, srv, ws)
	body := do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, body, "c-banner__item--milestone", "Conquista: Primeiro nível", "+25 Moedas",
		"Conquista: Sem erros", "+50 Moedas", `action="/celebrations/dismiss"`)
	rec := post(t, srv, "/celebrations/dismiss", url.Values{"key": {"achievement:first_level", "achievement:first_flawless"}})
	mustNotContain(t, rec.Body.String(), "c-banner")
	mustNotContain(t, do(t, srv, http.MethodGet, "/").Body.String(), "c-banner")

	// The Topic Level shows on Desafios and in the Topic list.
	mustContain(t, do(t, srv, http.MethodGet, "/challenges").Body.String(), "Nível do Tópico 1/5")
	mustContain(t, do(t, srv, http.MethodGet, "/notes").Body.String(), `title="Nível do Tópico 1 de 5">Nv 1</span>`)
}

func TestAchievementsScreen(t *testing.T) {
	srv, ws := seenServer(t, 10)
	body := do(t, srv, http.MethodGet, "/achievements").Body.String()
	mustContain(t, body, `href="/progress" aria-current="page">Progresso`, `aria-label="Progresso"`, `href="/achievements" aria-current="page">Conquistas`, `href="/shop">Loja`, "0 de 18 desbloqueadas", "Sequência de 7 dias",
		`aria-valuemax="7" aria-valuenow="1"`, "1 / 7", "Impecável", "1000 Afirmações consolidadas", "Primeira Lacuna fechada")
	playLevel1(t, srv, ws)
	body = do(t, srv, http.MethodGet, "/achievements").Body.String()
	mustContain(t, body, "2 de 18 desbloqueadas", "c-achievement--unlocked", "✓</span> Desbloqueada")
	// Progresso opens on Conquistas.
	body = do(t, srv, http.MethodGet, "/progress").Body.String()
	mustContain(t, body, `href="/achievements" aria-current="page">Conquistas`, "2 de 18 desbloqueadas")
}

func TestShopBuysAStreakFreeze(t *testing.T) {
	srv, ws := seenServer(t, 10)
	body := do(t, srv, http.MethodGet, "/shop").Body.String()
	mustContain(t, body, `href="/progress" aria-current="page">Progresso`, `href="/achievements">Conquistas`, `href="/shop" aria-current="page">Loja`, "Congelar sequência", "100 Moedas", "0 de 2", "Moedas insuficientes.", "disabled")
	mustContain(t, post(t, srv, "/shop/freeze", nil).Body.String(), "Moedas insuficientes.")

	playLevel1(t, srv, ws) // 50 Coins for the level, 75 from Achievements
	coins, _ := ws.CoinBalance(t.Context())
	if coins != 125 {
		t.Fatalf("coins = %d", coins)
	}
	rec := post(t, srv, "/shop/freeze", nil)
	if got := rec.Header().Get("HX-Push-Url"); got != "/shop" {
		t.Errorf("push url = %q", got)
	}
	mustContain(t, rec.Body.String(), "Congelar sequência comprado.", "1 de 2", `</span> 25</span>`)
	body = do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, body, `title="Congelar sequência"><span aria-hidden="true">❄</span> 1`)
	mustContain(t, post(t, srv, "/shop/freeze", nil).Body.String(), "Moedas insuficientes.")
}

func TestEconomyWithoutALibrary(t *testing.T) {
	srv := newTestServer(t)
	mustContain(t, do(t, srv, http.MethodGet, "/achievements").Body.String(), "Abra uma Biblioteca para ver as Conquistas.")
	mustContain(t, do(t, srv, http.MethodGet, "/shop").Body.String(), "Abra uma Biblioteca para usar a Loja.")
	mustContain(t, post(t, srv, "/shop/freeze", nil).Body.String(), "Abra uma Biblioteca para usar a Loja.")
	mustContain(t, post(t, srv, "/missions/swap", url.Values{"mission": {"x"}}).Body.String(), "Abra uma Biblioteca")
	if rec := post(t, srv, "/celebrations/dismiss", nil); rec.Code != http.StatusOK {
		t.Errorf("dismiss: %d", rec.Code)
	}
	// The theme toggle re-renders these screens.
	for path, want := range map[string]string{"/achievements": "Abra uma Biblioteca para ver as Conquistas.", "/shop": "Abra uma Biblioteca para usar a Loja."} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/theme", nil)
		req.Header.Set("HX-Request", "true")
		req.Header.Set("HX-Current-URL", "http://app"+path)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		mustContain(t, rec.Body.String(), want)
	}
}

func TestSwapAMissionFromTheDashboard(t *testing.T) {
	srv, ws := seenServer(t, 10) // level 1 is playable: three missions are eligible
	body := do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, body, "Você pode trocar uma missão por dia.", `action="/missions/swap"`)
	m, err := ws.DailyMissions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var from string
	for _, x := range m.Missions {
		if x.CanSwap {
			from = string(x.ID)
		}
	}
	rec := post(t, srv, "/missions/swap", url.Values{"mission": {from}})
	if got := rec.Header().Get("HX-Push-Url"); got != "/" {
		t.Errorf("push url = %q", got)
	}
	mustContain(t, rec.Body.String(), "A troca de hoje já foi usada.")
	mustNotContain(t, rec.Body.String(), `action="/missions/swap"`, `value="`+from+`"`)
}
