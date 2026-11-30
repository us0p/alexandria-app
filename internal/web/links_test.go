package web

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/links"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// linkLLM is reviewLLM that also infers relations.
func linkLLM(ctx context.Context, req llm.Request) (llm.Response, error) {
	if req.System == links.InferPrompt {
		return llm.Response{Text: `{"relation":"expands","rationale":"Recursão aprofunda o assunto da nota ligada."}`, Usage: llm.Usage{Total: 10}}, nil
	}
	return reviewLLM(ctx, req)
}

// linkServer opens a Library whose Note "Recursão" links n Notes of Topic
// "recursao" (the first one, Stack, typed depends-on), and waits for
// extraction and inference.
func linkServer(t *testing.T, n int) (*Server, *workspace.Workspace) {
	t.Helper()
	root := t.TempDir()
	write := func(name, src string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var hub strings.Builder
	hub.WriteString("---\ntags: [recursao]\n---\n# Recursão\n\n- depends-on: [Stack](n01.md)\n\n")
	for i := 1; i <= n; i++ {
		title := fmt.Sprintf("Nota %02d", i)
		if i == 1 {
			title = "Stack"
		} else {
			fmt.Fprintf(&hub, "A recursão usa a [nota %02d](n%02d.md).\n", i, i)
		}
		write(fmt.Sprintf("n%02d.md", i), fmt.Sprintf("---\ntags: [recursao]\n---\n# %s\n\nO fato %02d é verdadeiro.\n", title, i))
	}
	write("recursion.md", hub.String())
	p := llm.ProviderFunc(linkLLM)
	cfg := workspace.Config{
		ConfigDir: t.TempDir(), CacheDir: t.TempDir(),
		// A fixed seed, so no test depends on a random Challenge draw.
		Challenges: workspace.ChallengeConfig{Seed: func() uint64 { return 1 }},
		Extraction: workspace.ExtractionConfig{
			NewExtractor: func(context.Context) (claims.Extractor, error) { return claims.Extractor{LLM: p}, nil },
			NewInferrer:  func(context.Context) (links.Inferrer, error) { return links.Inferrer{LLM: p}, nil },
		},
		Review: workspace.ReviewConfig{
			NewGenerator:   func(context.Context) (questions.Generator, error) { return questions.Generator{LLM: p}, nil },
			NewCorrector:   func(context.Context) (review.Corrector, error) { return review.Corrector{LLM: p}, nil },
			NewLinksPerDay: func() int { return n },
			Location:       time.UTC,
		},
	}
	var ws *workspace.Workspace
	srv := newServerWith(t, Options{Workspaces: func(ctx context.Context, root string) (Workspace, error) {
		w, err := workspace.Open(ctx, root, cfg)
		ws = w
		return w, err
	}})
	t.Cleanup(func() { _ = srv.Close() })
	if err := srv.OpenLibrary(root); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		p, err := ws.ExtractionProgress(t.Context())
		pending, perr := ws.PendingRelations(t.Context())
		if err == nil && perr == nil && p.Total > 0 && p.Done == p.Total && p.Running == "" && len(pending) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("extraction or inference did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return srv, ws
}

func TestReaderShowsRelations(t *testing.T) {
	srv, _ := linkServer(t, 3)
	body := do(t, srv, "GET", "/notes?path=recursion.md").Body.String()
	mustContain(t, body, "Relações", "Esta nota <strong>depende de</strong>", "Stack", "tipada",
		"<strong>expande</strong>", "inferida", "Recursão aprofunda o assunto da nota ligada.")
	back := do(t, srv, "GET", "/notes?path=n02.md").Body.String()
	mustContain(t, back, "Relações", "Recursão</a> <strong>expande esta nota</strong>")
	stack := do(t, srv, "GET", "/notes?path=n01.md").Body.String()
	mustContain(t, stack, "Recursão</a> <strong>depende desta nota</strong>")
}

func TestLinkQuestionAndItsCorrectionInTheDailyReview(t *testing.T) {
	srv, ws := linkServer(t, 3)
	mustContain(t, do(t, srv, "GET", "/").Body.String(), "3 conexões novas")
	b, err := ws.StartBlock(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	pos := -1
	for i, it := range b.Items {
		if links.IsItemID(it.ClaimID) {
			pos = i
			break
		}
	}
	if pos < 0 {
		t.Fatalf("no Link item in %+v", b.Items)
	}
	for i := 0; i < pos; i++ {
		if _, err := ws.Answer(t.Context(), b.ID, i, "certo"); err != nil {
			t.Fatal(err)
		}
	}
	q := do(t, srv, "GET", "/review").Body.String()
	mustContain(t, q, "Conexão nova", "Conexão entre notas", "Como Recursão se relaciona com Stack?")
	body := postForm(t, srv, "/review/answer", url.Values{"block": {b.ID}, "position": {fmt.Sprint(pos)}, "answer": {"não sei"}}).Body.String()
	mustContain(t, body, "Errada", "Releia as duas notas", `href="/notes?path=recursion.md"`, `href="/notes?path=n01.md"`, "Recursão depende de Stack.", "Contestar correção")
	if strings.Contains(body, "A nota está errada") {
		t.Error("a Correction about a Link offers to correct a Note passage")
	}
}

func TestDesafiosShowsConexoesAndStartsAConnectionChallenge(t *testing.T) {
	srv, ws := linkServer(t, 11)
	body := do(t, srv, "GET", "/challenges").Body.String()
	mustContain(t, body, "Conexões · 0 de 11 conexões vistas", "Conexões de recursao", "faltam 10 perguntas vistas")
	for {
		b, err := ws.StartBlock(t.Context())
		if err != nil {
			break
		}
		for i := range b.Items {
			if _, err := ws.Answer(t.Context(), b.ID, i, "certo"); err != nil {
				t.Fatal(err)
			}
		}
	}
	body = do(t, srv, "GET", "/challenges").Body.String()
	href := levelHref("connection", "recursao", 1)
	mustContain(t, body, "Conexões · 11 de 11 conexões vistas", strings.ReplaceAll(href, "&", "&amp;"))
	mustContain(t, do(t, srv, "GET", href).Body.String(), "Desafio de conexões", `name="kind" value="connection"`, "conexões que você já viu")
	run := postForm(t, srv, "/challenges/start", url.Values{"kind": {"connection"}, "topic": {"recursao"}, "level": {"1"}}).Body.String()
	mustContain(t, run, "Desafio de conexões · recursao · nível 1", "Pergunta", "1/10")
}
