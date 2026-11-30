package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/embed"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// continuityWorkspace is a memory Workspace with a scripted Continuity.
type continuityWorkspace struct {
	memoryWorkspace
	mu        sync.Mutex
	status    workspace.ContinuityStatus
	proposals []projection.MatchProposal
	retired   []projection.RetiredClaim
	decisions []workspace.MatchDecision
	purgedIDs []string
	topics    []string
	reloads   int
}

func (c *continuityWorkspace) Continuity(context.Context) (workspace.ContinuityStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.status
	st.Pending = len(c.proposals)
	return st, nil
}

func (c *continuityWorkspace) MatchProposals(context.Context) ([]projection.MatchProposal, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.proposals), nil
}

func (c *continuityWorkspace) ResolveMatches(_ context.Context, ds []workspace.MatchDecision) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.decisions = append(c.decisions, ds...)
	for _, d := range ds {
		c.proposals = slices.DeleteFunc(c.proposals, func(p projection.MatchProposal) bool { return p.New.ID == d.ClaimID })
	}
	return len(ds), nil
}

func (c *continuityWorkspace) RetiredClaims(context.Context) ([]projection.RetiredClaim, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.retired), nil
}

func (c *continuityWorkspace) Purge(_ context.Context, ids, topics []string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.purgedIDs, c.topics = append(c.purgedIDs, ids...), append(c.topics, topics...)
	n := 0
	c.retired = slices.DeleteFunc(c.retired, func(r projection.RetiredClaim) bool {
		hit := slices.Contains(ids, r.ID)
		for _, t := range topics {
			if (t == workspace.NoTopic && len(r.Note.Topics) == 0) || slices.Contains(r.Note.Topics, t) {
				hit = true
			}
		}
		if hit {
			n++
		}
		return hit
	})
	return n, nil
}

func (c *continuityWorkspace) ReloadModel() {
	c.mu.Lock()
	c.reloads++
	c.mu.Unlock()
}

func proposal(newID, oldPath, newPath, oldText, newText string, gone bool) projection.MatchProposal {
	return projection.MatchProposal{
		New: claims.Claim{ID: newID, NotePath: newPath, Text: newText}, Old: claims.Claim{ID: "old-" + newID, NotePath: oldPath, Text: oldText},
		OldNote: projection.NoteMeta{Title: "Recursion", Gone: gone}, OldRetired: gone, Similarity: 0.85,
	}
}

func continuityServer(t *testing.T, ws *continuityWorkspace, model SimilarityModel) *Server {
	t.Helper()
	srv := newServerWith(t, Options{Opener: fakeOpener{"/lib": fixtureLibrary()}.open, Workspaces: func(context.Context, string) (Workspace, error) { return ws, nil }, Model: model})
	if err := srv.OpenLibrary("/lib"); err != nil {
		t.Fatal(err)
	}
	return srv
}

func TestContinuityScreenGroupsProposalsAndResolves(t *testing.T) {
	ws := &continuityWorkspace{status: workspace.ContinuityStatus{Enabled: true, ModelReady: true}}
	ws.proposals = []projection.MatchProposal{
		proposal("n1", "recursion.md", "recursion_v2.md", "Recursion needs a base case.", "A recursive function needs a base case.", true),
		proposal("n2", "recursion.md", "recursion_v2.md", "Each call adds a frame.", "Every call pushes a frame.", true),
		proposal("n3", "go.md", "slices.md", "Slices are views.", "Slices view arrays.", false),
	}
	srv := continuityServer(t, ws, nil)

	body := do(t, srv, http.MethodGet, "/continuity").Body.String()
	mustContain(t, body, "Afirmações", "Afirmações para confirmar", "3 Afirmações reconhecidas em 2 notas",
		"2 Afirmações reconhecidas de <span class=\"c-review-file__path\">recursion.md</span> <span class=\"c-chip c-chip--removed c-chip--small\">apagada</span> em <span class=\"c-review-file__path\">recursion_v2.md</span>. Restaurar?",
		"Recursion needs a base case.", "A recursive function needs a base case.", "85% parecidas", "Restaurar todas", "É a mesma", "São diferentes")
	if strings.Contains(body, "Sem o modelo de similaridade") {
		t.Error("the model notice shows with the model ready")
	}

	body = post(t, srv, "/continuity/resolve", url.Values{"accept": {"n3"}}).Body.String()
	mustContain(t, body, "1 decisão registrada: 1 restaurada com o histórico, 0 mantidas como novas.")
	body = post(t, srv, "/continuity/resolve", url.Values{"rejectGroup": {"recursion.md\nrecursion_v2.md"}}).Body.String()
	mustContain(t, body, "2 decisões registradas: 0 restauradas com o histórico, 2 mantidas como novas.", "Nenhuma Afirmação esperando confirmação.")
	want := []workspace.MatchDecision{{ClaimID: "n3", Accept: true}, {ClaimID: "n1"}, {ClaimID: "n2"}}
	if !slices.Equal(ws.decisions, want) {
		t.Errorf("decisions = %+v", ws.decisions)
	}
	body = post(t, srv, "/continuity/resolve", url.Values{"all": {"accept"}}).Body.String()
	mustContain(t, body, "Nenhuma Afirmação selecionada.")
}

func TestContinuityGroupOfTheSameNoteReadsAsAReExtraction(t *testing.T) {
	ws := &continuityWorkspace{status: workspace.ContinuityStatus{Enabled: true, ModelReady: true}}
	ws.proposals = []projection.MatchProposal{
		proposal("n1", "notes/binary.md", "notes/binary.md", "A Byte is a group of 8 bits.", "A Byte (B) is a group of 8 bits.", true),
		proposal("n2", "notes/binary.md", "notes/binary.md", "A Kilobyte is 1024 Bytes.", "A Kilobyte (KB) is 1024 Bytes.", true),
		proposal("n3", "notes/bits.md", "notes/binary.md", "A Bit is 0 or 1.", "A Bit (b) is an individual 0 or 1.", false),
	}
	body := do(t, continuityServer(t, ws, nil), http.MethodGet, "/continuity").Body.String()
	mustContain(t, body,
		`aria-label="notes/binary.md, nova extração"`,
		`2 Afirmações da nova extração reconhecidas na mesma nota (<span class="c-review-file__path">notes/binary.md</span>). Restaurar as antigas?`,
		`1 Afirmação reconhecida de <span class="c-review-file__path">notes/bits.md</span> em <span class="c-review-file__path">notes/binary.md</span>. Restaurar?`)
	if strings.Contains(body, `de <span class="c-review-file__path">notes/binary.md</span>`) {
		t.Error("a re-extraction of the same Note must not read as from one Note into itself")
	}

	ws.proposals = ws.proposals[:1]
	body = do(t, continuityServer(t, ws, nil), http.MethodGet, "/continuity").Body.String()
	mustContain(t, body, `1 Afirmação da nova extração reconhecida na mesma nota (<span class="c-review-file__path">notes/binary.md</span>).`)
}

func TestContinuityBadgeAndAcceptAll(t *testing.T) {
	ws := &continuityWorkspace{status: workspace.ContinuityStatus{Enabled: true}}
	ws.proposals = []projection.MatchProposal{proposal("n1", "a.md", "b.md", "x", "y", true), proposal("n2", "c.md", "b.md", "z", "w", false)}
	srv := continuityServer(t, ws, nil)
	body := do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, body, `class="c-topbar__dot"`, `aria-label="Há itens esperando você em Notas"`)
	body = do(t, srv, http.MethodGet, "/continuity").Body.String()
	mustContain(t, body, `href="/continuity" aria-current="page">Para confirmar <span class="c-chip c-chip--info c-chip--small">2</span>`, "Sem o modelo de similaridade", "Ir para Configurações")
	post(t, srv, "/continuity/resolve", url.Values{"all": {"accept"}})
	if len(ws.decisions) != 2 || !ws.decisions[0].Accept || !ws.decisions[1].Accept {
		t.Errorf("decisions = %+v", ws.decisions)
	}
}

func TestRetiredScreenGroupsByTopicAndPurges(t *testing.T) {
	at := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	ws := &continuityWorkspace{status: workspace.ContinuityStatus{Enabled: true, ModelReady: true}}
	ws.retired = []projection.RetiredClaim{
		{
			Claim: claims.Claim{ID: "r1", NotePath: "go/maps.md", Text: "Maps are not safe for concurrent writes."}, Reason: claims.ReasonNoteRemoved, At: at,
			Note: projection.NoteMeta{Topics: []string{"go", "concurrency"}, Gone: true}, Questions: []string{"Is a map safe?"},
		},
		{Claim: claims.Claim{ID: "r2", NotePath: "loose.md", Text: "A loose fact."}, Reason: claims.ReasonFailedRevalidation, At: at},
	}
	srv := continuityServer(t, ws, nil)
	body := do(t, srv, http.MethodGet, "/retired").Body.String()
	mustContain(t, body, "Afirmações aposentadas", "2 Afirmações aposentadas", "concurrency", "go", "Sem Tópico",
		"Maps are not safe for concurrent writes.", "a nota foi apagada", "a nota mudou e não sustenta mais", "1 pergunta aposentada", "Is a map safe?",
		"Apagar todas de go", "Apagar de vez", "(apagada)")
	if i, j, k := strings.Index(body, ">concurrency<"), strings.Index(body, ">go<"), strings.Index(body, ">Sem Tópico<"); i < 0 || i > j || j > k {
		t.Errorf("topics out of order: %d %d %d", i, j, k)
	}

	body = post(t, srv, "/retired/purge", url.Values{"claim": {"r2"}}).Body.String()
	mustContain(t, body, "1 Afirmação apagada de vez, com as suas perguntas.")
	body = post(t, srv, "/retired/purge", url.Values{"topic": {noTopicValue, "go"}}).Body.String()
	mustContain(t, body, "1 Afirmação apagada de vez", "Nenhuma Afirmação aposentada.")
	if !slices.Equal(ws.topics, []string{workspace.NoTopic, "go"}) || !slices.Equal(ws.purgedIDs, []string{"r2"}) {
		t.Errorf("purged %v topics %q", ws.purgedIDs, ws.topics)
	}
	body = post(t, srv, "/retired/purge", url.Values{}).Body.String()
	mustContain(t, body, "Nada para apagar.")
}

func TestContinuityScreensWithoutAWorkspaceThatSupportsThem(t *testing.T) {
	srv := newServerWith(t, Options{Opener: fakeOpener{"/lib": fixtureLibrary()}.open})
	mustContain(t, do(t, srv, http.MethodGet, "/continuity").Body.String(), "Escolha a pasta da Biblioteca")
	if err := srv.OpenLibrary("/lib"); err != nil {
		t.Fatal(err)
	}
	mustContain(t, do(t, srv, http.MethodGet, "/retired").Body.String(), "não está disponível neste modo")
	mustContain(t, post(t, srv, "/continuity/resolve", url.Values{}).Body.String(), "não está disponível neste modo")
	mustContain(t, post(t, srv, "/retired/purge", url.Values{}).Body.String(), "não está disponível neste modo")
}

// fakeModel is a scripted SimilarityModel.
type fakeModel struct {
	mu     sync.Mutex
	status ModelStatus
	starts int
	done   func()
}

func (m *fakeModel) ModelStatus() ModelStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

func (m *fakeModel) DownloadModel(onDone func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.starts++
	m.done = onDone
	m.status.Downloading = true
	m.status.Progress = embed.DownloadProgress{File: "model.onnx", Index: 1, Files: 3, Done: 50 << 20, Total: 100 << 20}
}

func TestSettingsDownloadsTheModelWithProgress(t *testing.T) {
	ws := &continuityWorkspace{}
	model := &fakeModel{status: ModelStatus{Dir: "/cache/models"}}
	srv := continuityServer(t, ws, model)
	body := do(t, srv, http.MethodGet, "/settings").Body.String()
	mustContain(t, body, "Modelo de similaridade", "Baixar modelo de similaridade", "conferidos por soma de verificação")

	body = post(t, srv, "/settings/model/download", nil).Body.String()
	mustContain(t, body, `hx-get="/settings/model"`, "Baixando model.onnx (1 de 3): 50 de 100 MB", `aria-valuenow="50"`)
	model.mu.Lock()
	model.status = ModelStatus{Installed: true, Dir: "/cache/models"}
	done := model.done
	model.mu.Unlock()
	done()
	if ws.reloads != 1 {
		t.Errorf("reloads = %d, want the workspace told to load the model", ws.reloads)
	}
	body = do(t, srv, http.MethodGet, "/settings/model").Body.String()
	mustContain(t, body, "instalado", "/cache/models")
	if strings.Contains(body, "every 1s") {
		t.Error("an installed model must stop polling")
	}

	model.status = ModelStatus{Err: embed.ErrChecksum}
	mustContain(t, do(t, srv, http.MethodGet, "/settings/model").Body.String(), "O download falhou", "não confere com a soma de verificação")
	model.status = ModelStatus{Err: errors.New("network down")}
	mustContain(t, do(t, srv, http.MethodGet, "/settings/model").Body.String(), "network down", "Baixar modelo de similaridade")

	plain := newServerWith(t, Options{})
	mustContain(t, do(t, plain, http.MethodGet, "/settings/model").Body.String(), "não está disponível neste modo")
}

func TestSettingsShowsTheModelDownloadSize(t *testing.T) {
	model := &fakeModel{status: ModelStatus{Bytes: 127 << 20, BundledRuntime: true}}
	srv := continuityServer(t, &continuityWorkspace{}, model)
	mustContain(t, do(t, srv, http.MethodGet, "/settings/model").Body.String(), "cerca de 127 MB", "o ONNX Runtime já vem com o app")

	model.status = ModelStatus{Bytes: 287 << 20}
	mustContain(t, do(t, srv, http.MethodGet, "/settings/model").Body.String(), "cerca de 287 MB", "modelo, tokenizador e ONNX Runtime")
}
