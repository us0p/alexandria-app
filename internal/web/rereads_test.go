package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/reread"
	"github.com/us0p/alexandria-app/internal/review"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// rereadWS is a Workspace with a fixed Reread list.
type rereadWS struct {
	*memoryWorkspace
	days   []projection.RereadDay
	marked []string
	err    error
}

func (w *rereadWS) Rereads(context.Context) ([]projection.RereadDay, error) { return w.days, w.err }

func (w *rereadWS) RereadsOfNote(_ context.Context, p string) ([]projection.RereadItem, error) {
	var out []projection.RereadItem
	for _, d := range w.days {
		for _, it := range d.Items {
			if it.NotePath == p {
				out = append(out, it)
			}
		}
	}
	return out, w.err
}

func (w *rereadWS) MarkReread(_ context.Context, id string) error {
	for i, d := range w.days {
		for j, it := range d.Items {
			if it.ID == id {
				w.marked = append(w.marked, id)
				w.days[i].Items = append(append([]projection.RereadItem{}, d.Items[:j]...), d.Items[j+1:]...)
				if len(w.days[i].Items) == 0 {
					w.days = append(w.days[:i], w.days[i+1:]...)
				}
				return nil
			}
		}
	}
	return workspace.ErrUnknownReread
}

func rereadItem(id, path, title, section string, start, end, count int, v review.Verdict, srcs ...reread.Source) projection.RereadItem {
	it := projection.RereadItem{NoteTitle: title}
	it.ID, it.NotePath, it.Section, it.StartLine, it.EndLine, it.Count, it.Verdict, it.Sources = id, path, section, start, end, count, v, srcs
	for n := range count {
		r := reread.Record{ID: id + "-" + string(rune('a'+n))}
		r.Verdict, r.Prompt, r.Response, r.NotePath = v, "Pergunta "+string(rune('A'+n))+"?", "resposta <"+string(rune('a'+n))+">", path
		it.Rereads = append(it.Rereads, r)
	}
	return it
}

// rereadServer opens the fixture Library over a Workspace with days.
func rereadServer(t *testing.T, days []projection.RereadDay) (*Server, *rereadWS) {
	t.Helper()
	ws := &rereadWS{memoryWorkspace: &memoryWorkspace{}, days: days}
	srv := newServerWith(t, Options{
		Picker: picker("/lib", nil), Opener: fakeOpener{"/lib": fixtureLibrary()}.open,
		Workspaces: func(context.Context, string) (Workspace, error) { return ws, nil },
	})
	htmx(t, srv, http.MethodPost, "/library/pick")
	if rec := htmx(t, srv, http.MethodPost, "/library/apply"); rec.Code != http.StatusOK {
		t.Fatalf("apply: status %d", rec.Code)
	}
	return srv, ws
}

func TestRereadDayLabels(t *testing.T) {
	s := &Server{}
	for _, tt := range []struct{ day, want string }{
		{"2026-11-30", "Hoje"},
		{"2026-11-29", "Ontem"},
		{"2026-11-26", "26 nov"},
		{"2026-03-01", "1 mar"},
		{"2025-12-31", "31 dez 2025"},
		{"bad", "bad"},
	} {
		if got := s.rereadDayLabel(tt.day, "2026-11-30"); got != tt.want {
			t.Errorf("label(%s) = %q, want %q", tt.day, got, tt.want)
		}
	}
	// Yesterday across a month boundary.
	if got := s.rereadDayLabel("2026-10-31", "2026-11-01"); got != "Ontem" {
		t.Errorf("month boundary = %q", got)
	}
}

func TestRereadViewItems(t *testing.T) {
	s := &Server{}
	challenge := reread.Source{Kind: reread.SourceChallenge, Topic: "golang", Level: 2}
	days := []projection.RereadDay{
		{Day: "2026-11-30", Items: []projection.RereadItem{
			rereadItem("a", "n/rec.md", "Recursão", "Caso base", 12, 18, 1, review.Wrong, reread.Source{Kind: reread.SourceReview}),
		}},
		{Day: "2026-11-29", Items: []projection.RereadItem{
			rereadItem("b", "n/str.md", "Strings", "Runes", 8, 15, 2, review.Partial, challenge, reread.Source{Kind: reread.SourceReview}),
			rereadItem("c", "n/one.md", "Uma", "", 4, 4, 1, review.Wrong, reread.Source{Kind: reread.SourceReview}),
			rereadItem("d", "n/link.md", "Ligação", "", 0, 0, 1, review.Wrong, reread.Source{Kind: reread.SourceReview}),
		}},
		{Day: "2026-11-26"},
	}
	v := s.rereadsView(days, "2026-11-30")
	if v.Count != 4 || len(v.Days) != 3 || v.Days[0].Label != "Hoje" || v.Days[1].Label != "Ontem" || v.Days[2].Label != "26 nov" {
		t.Fatalf("view = %+v", v)
	}
	a, b, one, link := v.Days[0].Items[0], v.Days[1].Items[0], v.Days[1].Items[1], v.Days[1].Items[2]
	if a.Where != "§ Caso base · linhas 12–18" || a.Source != "Revisão diária" || a.Times != "" || a.Href != "/notes?path=n%2Frec.md&passage=12-18" {
		t.Errorf("a = %+v", a)
	}
	if b.Times != "×2" || b.Source != "Desafio golang nv 2, Revisão diária" {
		t.Errorf("b = %+v", b)
	}
	if one.Where != "linha 4" {
		t.Errorf("one = %+v", one)
	}
	if link.Where != "" || link.Href != "/notes?path=n%2Flink.md" {
		t.Errorf("link = %+v", link)
	}
}

func TestTodayShowsTheRereadColumn(t *testing.T) {
	today := todayDay(nil)
	srv, _ := rereadServer(t, []projection.RereadDay{
		{Day: today, Items: []projection.RereadItem{
			rereadItem("a1", "notes/recursion.md", "Recursion", "Caso base", 3, 4, 2, review.Wrong, reread.Source{Kind: reread.SourceReview}),
			rereadItem("a2", "loose.md", "Solta", "", 0, 0, 1, review.Partial, reread.Source{Kind: reread.SourceChallenge, Topic: "go", Level: 3}),
		}},
	})
	body := do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, body, "Para reler", `id="reread-count"`, ">2</span>", "Trechos das notas ligados às perguntas que você errou.",
		">Hoje</h3>", "Errada", "×2", "Revisão diária", "Parcial", "Desafio go nv 3",
		`href="/notes?path=notes%2Frecursion.md&amp;passage=3-4"`, `data-open-tab data-reread-id="a1"`, `data-note-path="notes/recursion.md"`,
		"§ Caso base · linhas 3–4", `href="/notes?path=loose.md"`, `data-reread-id="a2"`)
	mustNotContain(t, body, "Nada para reler por enquanto.")
}

func TestTodayRereadEmptyState(t *testing.T) {
	srv, _ := rereadServer(t, nil)
	body := do(t, srv, http.MethodGet, "/").Body.String()
	mustContain(t, body, "Para reler", "Nada para reler por enquanto.", `id="reread-count"`, "hidden></span>")
	mustNotContain(t, body, "c-reread__day")
	// Without a Reread list at all (the in-memory Workspace) the column is empty too.
	srv, _ = openServer(t)
	mustContain(t, do(t, srv, http.MethodGet, "/").Body.String(), "Nada para reler por enquanto.")
}

func TestTodayRereadReadFailureShowsTheEmptyColumn(t *testing.T) {
	srv, ws := rereadServer(t, nil)
	ws.err = errors.New("boom")
	mustContain(t, do(t, srv, http.MethodGet, "/").Body.String(), "Nada para reler por enquanto.")
}

// twoRereads is a Note with two open Rereads, at lines 1 and 3.
func twoRereads() []projection.RereadDay {
	return []projection.RereadDay{{Day: todayDay(nil), Items: []projection.RereadItem{
		rereadItem("r1", "notes/recursion.md", "Recursion", "Recursion", 3, 3, 2, review.Partial, reread.Source{Kind: reread.SourceReview}),
		rereadItem("r2", "notes/recursion.md", "Recursion", "", 1, 1, 1, review.Wrong, reread.Source{Kind: reread.SourceReview}),
	}}}
}

func TestReaderShowsTheRereadColumnAndHighlightsOnlyTheSelectedPassage(t *testing.T) {
	srv, _ := rereadServer(t, twoRereads())
	body := do(t, srv, http.MethodGet, "/notes?path=notes%2Frecursion.md&passage=3-3").Body.String()
	mustContain(t, body, "c-rereadlayout", "c-rereadcol-slot", "Para reler nesta nota · 2", "§ Recursion", "Parcial", "Errada",
		"Pergunta A?", "Pergunta B?", "Você respondeu: resposta &lt;a&gt;", "✓ Já reli", "×2",
		`hx-post="/rereads/r1/done"`, `hx-target="closest .c-rereadcol-slot"`, `src="/static/js/rereads.js"`,
		`href="/notes?path=notes%2Frecursion.md&amp;passage=3-3"`, `href="/notes?path=notes%2Frecursion.md&amp;passage=1-1"`, "data-reread-pick",
		`id="passage"`, `src="/static/js/passage.js"`)
	// The vals "Já reli" sends carry the Note and the highlighted lines.
	mustContain(t, body, `&#34;note&#34;:&#34;notes/recursion.md&#34;`, `&#34;passage&#34;:&#34;3-3&#34;`)
	// Exactly the selected item is selected, and exactly one passage is highlighted.
	if c := strings.Count(body, "c-rereadcol__item is-selected"); c != 1 {
		t.Errorf("%d selected items, want 1", c)
	}
	if c := strings.Count(body, `class="c-prose__passage"`); c != 1 {
		t.Errorf("%d highlighted passages, want 1", c)
	}
	if c := strings.Count(body, `aria-current="true"`); c != 1 {
		t.Errorf("%d aria-current items, want 1", c)
	}
	// The narrow bar shows the count and the selected item, and opens the list.
	mustContain(t, body, "c-rereadcol__bar", `aria-expanded="false"`, `aria-controls="reread-col-list"`, "Para reler · 2", `c-rereadcol__barsel">§ Recursion<`)
	// The other item selects the other passage.
	other := do(t, srv, http.MethodGet, "/notes?path=notes%2Frecursion.md&passage=1-1").Body.String()
	if c := strings.Count(other, `class="c-prose__passage"`); c != 1 || strings.Contains(other, `c-rereadcol__barsel">§ Recursion<`) {
		t.Errorf("passage 1-1: %d highlights, want 1 and the other item's title on the bar", c)
	}
	mustContain(t, other, `c-rereadcol__barsel">linha 1<`)
}

func TestReaderWithoutASelectionHasNoHighlight(t *testing.T) {
	srv, _ := rereadServer(t, twoRereads())
	body := do(t, srv, http.MethodGet, "/notes?path=notes%2Frecursion.md").Body.String()
	mustContain(t, body, "c-rereadcol", "Para reler · 2")
	mustNotContain(t, body, `id="passage"`, "c-prose__passage", "is-selected", "c-rereadcol__barsel", `aria-current="true"`, "passage.js")
	// A range outside the Note, or one no item has, selects nothing.
	for _, passage := range []string{"90-95", "x", "2-2"} {
		body = do(t, srv, http.MethodGet, "/notes?path=notes%2Frecursion.md&passage="+passage).Body.String()
		mustNotContain(t, body, "is-selected", "c-rereadcol__barsel")
	}
	// A Note with no Rereads has no column.
	mustNotContain(t, do(t, srv, http.MethodGet, "/notes?path=loose.md").Body.String(), "c-rereadcol", "rereads.js")
}

func TestNoteTabHasTheColumnWithTheSelectedPassage(t *testing.T) {
	srv, _ := rereadServer(t, twoRereads())
	body := htmx(t, srv, http.MethodGet, "/tabs/note?path=notes%2Frecursion.md&passage=3-3").Body.String()
	mustContain(t, body, "c-reader--tab", "c-rereadcol", "✓ Já reli", `hx-post="/rereads/r1/done"`,
		`hx-target="closest .c-rereadcol-slot"`, `id="passage"`, "is-selected")
	if c := strings.Count(body, `class="c-prose__passage"`); c != 1 {
		t.Errorf("%d highlighted passages, want 1", c)
	}
	mustNotContain(t, body, `id="reread-list"`, `id="reread-count"`, "<html")
	mustNotContain(t, htmx(t, srv, http.MethodGet, "/tabs/note?path=notes%2Frecursion.md").Body.String(), `id="passage"`)
}

func TestMarkRereadRedrawsTheNoteColumnAndUpdatesHoje(t *testing.T) {
	srv, ws := rereadServer(t, append(twoRereads(), projection.RereadDay{Day: "2026-01-01", Items: []projection.RereadItem{
		rereadItem("r3", "loose.md", "Solta", "", 0, 0, 1, review.Wrong, reread.Source{Kind: reread.SourceReview}),
	}}))
	vals := url.Values{"note": {"notes/recursion.md"}, "passage": {"3-3"}}
	rec := post(t, srv, "/rereads/r1/done", vals)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || len(ws.marked) != 1 || ws.marked[0] != "r1" {
		t.Fatalf("status %d, marked %v", rec.Code, ws.marked)
	}
	// The column is redrawn without the item, and the selection that went
	// with it is gone; Hoje follows out of band.
	mustContain(t, body, "c-rereadcol-slot", "Para reler nesta nota · 1", `hx-post="/rereads/r2/done"`,
		`id="reread-count"`, `hx-swap-oob="true"`, ">2</span>", `id="reread-list"`, `data-reread-id="r2"`)
	mustNotContain(t, body, `hx-post="/rereads/r1/done"`, "is-selected", "c-notice")
	if c := strings.Count(body, "hx-swap-oob"); c != 2 {
		t.Errorf("%d out-of-band swaps, want 2 (the count and the list)", c)
	}
	// Marking the last item takes the column away: nothing replaces it.
	body = post(t, srv, "/rereads/r2/done", url.Values{"note": {"notes/recursion.md"}}).Body.String()
	mustNotContain(t, body, "c-rereadcol", "c-notice")
	mustContain(t, body, ">1</span>", `data-reread-id="r3"`)
	// The reader no longer shows a column, and the count on Hoje follows.
	mustNotContain(t, do(t, srv, http.MethodGet, "/notes?path=notes%2Frecursion.md").Body.String(), "c-rereadcol")
	mustContain(t, do(t, srv, http.MethodGet, "/").Body.String(), ">1</span>")
}

func TestMarkRereadWithoutANoteAnswersOnlyForHoje(t *testing.T) {
	srv, _ := rereadServer(t, twoRereads())
	body := post(t, srv, "/rereads/r2/done", url.Values{}).Body.String()
	mustNotContain(t, body, "c-rereadcol")
	mustContain(t, body, `id="reread-count"`, `id="reread-list"`)
}

func TestMarkRereadWithAStaleIDKeepsTheColumnWithANotice(t *testing.T) {
	srv, ws := rereadServer(t, twoRereads())
	body := post(t, srv, "/rereads/gone/done", url.Values{"note": {"notes/recursion.md"}}).Body.String()
	mustContain(t, body, "Esse trecho já saiu de Para reler.", "c-notice--info", "Para reler nesta nota · 2")
	if len(ws.marked) != 0 {
		t.Errorf("marked %v", ws.marked)
	}
}

func TestMarkRereadWithAStaleIDShowsAFriendlyNotice(t *testing.T) {
	srv, ws := rereadServer(t, nil)
	rec := post(t, srv, "/rereads/gone/done", url.Values{})
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	mustContain(t, rec.Body.String(), "Esse trecho já saiu de Para reler.", "c-notice--info", "hidden")
	if len(ws.marked) != 0 {
		t.Errorf("marked %v", ws.marked)
	}
}

func TestMarkRereadWithoutARereadList(t *testing.T) {
	srv, _ := openServer(t)
	mustContain(t, post(t, srv, "/rereads/x/done", url.Values{}).Body.String(), "Para reler não está disponível nesta Biblioteca.")
}

func TestMarkRereadFailure(t *testing.T) {
	srv := newServerWith(t, Options{
		Picker: picker("/lib", nil), Opener: fakeOpener{"/lib": fixtureLibrary()}.open,
		Workspaces: func(context.Context, string) (Workspace, error) {
			return &failingRereadWS{rereadWS: &rereadWS{memoryWorkspace: &memoryWorkspace{}}}, nil
		},
	})
	htmx(t, srv, http.MethodPost, "/library/pick")
	htmx(t, srv, http.MethodPost, "/library/apply")
	body := post(t, srv, "/rereads/x/done", url.Values{}).Body.String()
	mustContain(t, body, "Não foi possível marcar agora.", "c-notice--error")
	mustNotContain(t, body, "hx-swap-oob")
}

type failingRereadWS struct{ *rereadWS }

func (*failingRereadWS) MarkReread(context.Context, string) error { return errors.New("disk full") }

func TestPassageMarker(t *testing.T) {
	r := newNoteRenderer()
	n := library.Note{Path: "x.md", Body: "# T\n\numa\nduas\n\n- a\n- b\n\n```\ncode\n```\n\nfim\n"}
	for _, tt := range []struct {
		name       string
		from, to   int
		wantMarked int
		first      string
	}{
		{"one paragraph", 3, 3, 1, "<p"},
		{"paragraph lines", 4, 4, 1, "<p"},
		{"across blocks", 4, 6, 2, "<p"},
		{"list", 6, 7, 1, "<ul"},
		{"code", 10, 10, 1, "<div"},
		{"heading", 1, 1, 1, "<h1"},
		{"outside", 50, 60, 0, ""},
	} {
		html, err := r.RenderPassage(nil, n, linesRange{tt.from, tt.to})
		if err != nil {
			t.Fatal(err)
		}
		got := string(html)
		if c := strings.Count(got, "c-prose__passage"); c != tt.wantMarked {
			t.Errorf("%s: %d blocks marked, want %d\n%s", tt.name, c, tt.wantMarked, got)
		}
		if tt.wantMarked > 0 && !strings.Contains(got, tt.first+` class="c-prose__passage" id="passage"`) && !strings.Contains(got, tt.first+` id="passage" class="c-prose__passage"`) {
			t.Errorf("%s: first marked block is not %s\n%s", tt.name, tt.first, got)
		}
	}
	if got, _ := r.Render(nil, n); strings.Contains(string(got), "passage") {
		t.Error("Render marks a passage")
	}
}

func TestParseLines(t *testing.T) {
	for in, want := range map[string]linesRange{
		"3-5": {3, 5}, "7": {7, 7}, "0-2": {}, "5-3": {}, "": {}, "a-b": {}, "-3": {},
	} {
		if got := parseLines(in); got != want {
			t.Errorf("parseLines(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestReaderShowsTheExpectedAnswerAndWhyOfTheLastAttempt(t *testing.T) {
	it := rereadItem("r1", "notes/recursion.md", "Recursion", "Recursion", 3, 3, 3, review.Wrong, reread.Source{Kind: reread.SourceReview})
	for n := range it.Rereads {
		it.Rereads[n].QuestionID = "q1"
		it.Rereads[n].Day = "2026-12-0" + string(rune('1'+n))
		it.Rereads[n].Expected = "esperado " + string(rune('a'+n))
		it.Rereads[n].Explanation = "motivo " + string(rune('a'+n))
	}
	skipped := rereadItem("r2", "notes/recursion.md", "Recursion", "", 1, 1, 1, review.Wrong, reread.Source{Kind: reread.SourceReview})
	skipped.Rereads[0].Response, skipped.Rereads[0].Expected = "", "gabarito <b>"
	srv, _ := rereadServer(t, []projection.RereadDay{{Day: todayDay(nil), Items: []projection.RereadItem{it, skipped}}})
	body := do(t, srv, http.MethodGet, "/notes?path=notes%2Frecursion.md").Body.String()
	// Three attempts at one Question show once, from the last one.
	mustContain(t, body, "×3", "última em 3 dez", "Esperado", "esperado c", "Por que errei", "motivo c", "resposta &lt;c&gt;", "gabarito &lt;b&gt;")
	mustNotContain(t, body, "esperado a", "esperado b", "motivo a", "motivo b", "resposta &lt;a&gt;")
	// A Skip has no explanation: no details for it.
	if c := strings.Count(body, "<details"); c != 1 {
		t.Errorf("%d details, want 1", c)
	}
}
