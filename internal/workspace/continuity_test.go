package workspace_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/economy"
	"github.com/us0p/alexandria-app/internal/embed"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/noteedit"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
	"github.com/us0p/alexandria-app/internal/workspace"
)

var (
	noteLine  = regexp.MustCompile(`(?m)^(\d+)\| (.*)$`)
	claimLine = regexp.MustCompile(`(?m)^(\d+)\. (.*)$`)
)

func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return r == ' ' || r == '.' || r == ',' })
}

// revalidating supports a Claim when a line of the new Note shares at
// least 60% of its words, pointing at that line.
func revalidating(req llm.Request) (llm.Response, error) {
	type result struct {
		Claim     int  `json:"claim"`
		Supported bool `json:"supported"`
		StartLine int  `json:"start_line"`
		EndLine   int  `json:"end_line"`
	}
	note, list, _ := strings.Cut(req.User, "<claims>")
	var out []result
	for _, cm := range claimLine.FindAllStringSubmatch(list, -1) {
		n, _ := strconv.Atoi(cm[1])
		r := result{Claim: n}
		want := words(cm[2])
		for _, lm := range noteLine.FindAllStringSubmatch(note, -1) {
			have := words(lm[2])
			shared := 0
			for _, w := range want {
				if slices.Contains(have, w) {
					shared++
				}
			}
			if float64(shared) >= 0.6*float64(len(want)) {
				line, _ := strconv.Atoi(lm[1])
				r = result{Claim: n, Supported: true, StartLine: line, EndLine: line}
				break
			}
		}
		out = append(out, r)
	}
	data, _ := json.Marshal(map[string]any{"results": out})
	return llm.Response{Text: string(data), Usage: llm.Usage{Total: 40}}, nil
}

// judging says two Claims contradict when one says "desordenado", and
// that the second one is wrong.
func judging(req llm.Request) (llm.Response, error) {
	if strings.Contains(req.User, "desordenado") {
		return llm.Response{Text: `{"contradicts":true,"wrong":"b","explanation":"Uma exige ordem e a outra não."}`, Usage: llm.Usage{Total: 20}}, nil
	}
	return llm.Response{Text: `{"contradicts":false,"wrong":"","explanation":"Fatos diferentes."}`, Usage: llm.Usage{Total: 20}}, nil
}

// switchable is an embedder factory that fails until the model is
// "downloaded".
type switchable struct{ ready atomic.Bool }

func (s *switchable) load() (embed.Embedder, error) {
	if !s.ready.Load() {
		return nil, errors.New("model.onnx: no such file")
	}
	return embed.Fake{}, nil
}

type contEnv struct {
	*reviewEnv
	model *switchable
}

// newContEnv opens a Library with these Notes, with extraction, review,
// Note Edits and continuity on (the model ready unless noModel).
func newContEnv(t *testing.T, notes map[string]string, noModel bool, perDay int) *contEnv {
	t.Helper()
	e := &contEnv{reviewEnv: &reviewEnv{t: t, root: t.TempDir(), m: newMachine(t), clock: &testClock{t: time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)}, llm: &fakeLLM{}}, model: &switchable{}}
	e.model.ready.Store(!noModel)
	for path, body := range notes {
		writeNote(t, e.root, path, body)
	}
	base := e.m.cfg()
	base.Clock = e.clock
	base.Extraction = workspace.ExtractionConfig{
		NewExtractor: func(context.Context) (claims.Extractor, error) { return claims.Extractor{LLM: e.llm}, nil },
		Recheck:      10 * time.Millisecond,
	}
	base.Review = workspace.ReviewConfig{
		NewGenerator:    func(context.Context) (questions.Generator, error) { return questions.Generator{LLM: e.llm}, nil },
		NewCorrector:    func(context.Context) (review.Corrector, error) { return review.Corrector{LLM: e.llm}, nil },
		NewClaimsPerDay: func() int { return 50 },
		Location:        time.UTC,
	}
	base.NoteEdits = workspace.NoteEditConfig{NewProvider: func(context.Context) (llm.Provider, error) { return e.llm, nil }}
	base.Continuity = workspace.ContinuityConfig{
		NewEmbedder:          e.model.load,
		NewJudge:             func(context.Context) (claims.Judge, error) { return claims.Judge{LLM: e.llm}, nil },
		ContradictionsPerDay: perDay,
		Recheck:              10 * time.Millisecond,
	}
	e.cfg = base
	e.w = openWith(t, e.root, e.cfg)
	e.rescan()
	return e
}

// rescan applies a Scan of the folder and waits for extraction and
// matching to settle.
func (e *contEnv) rescan() {
	e.t.Helper()
	applied, _ := e.w.Applied()
	if err := e.w.ApplyScan(e.t.Context(), scan(e.t, e.root, applied)); err != nil {
		e.t.Fatal(err)
	}
	waitFor(e.t, "extraction", func() bool { p := progress(e.t, e.w); return p.Done == p.Total && p.Running == "" })
	e.settle()
}

// settle waits until every active Claim went through matching (when the
// model is ready) and the worker is idle.
func (e *contEnv) settle() {
	e.t.Helper()
	waitFor(e.t, "continuity", func() bool {
		st, err := e.w.Continuity(e.t.Context())
		if err != nil {
			e.t.Fatal(err)
		}
		if !st.ModelReady {
			return true
		}
		for _, c := range e.live() {
			if !c.Retired && !c.Matched {
				return false
			}
		}
		st, _ = e.w.Continuity(e.t.Context())
		return st.Working == ""
	})
	time.Sleep(30 * time.Millisecond)
}

func (e *contEnv) live() []projection.ClaimState {
	e.t.Helper()
	db := workspace.ProjectionDB(e.w)
	ls, err := projection.LiveClaims(e.t.Context(), db)
	if err != nil {
		e.t.Fatal(err)
	}
	return ls
}

func (e *contEnv) claimsOf(path string) []claims.Claim {
	e.t.Helper()
	return noteClaims(e.t, e.w, path)
}

func (e *contEnv) answerClaim(claimID string) {
	e.t.Helper()
	b := e.start()
	e.answerAll(b, allCorrect)
	if !slices.ContainsFunc(b.Items, func(it review.BlockItem) bool { return it.ClaimID == claimID }) {
		e.t.Fatalf("claim %s was not in the block %+v", claimID, b.Items)
	}
}

func (e *contEnv) card(claimID string) review.Card {
	e.t.Helper()
	c, err := e.w.ClaimCard(e.t.Context(), claimID)
	if err != nil {
		e.t.Fatal(err)
	}
	return c
}

func (e *contEnv) remove(path string) {
	e.t.Helper()
	if err := os.Remove(filepath.Join(e.root, path)); err != nil {
		e.t.Fatal(err)
	}
}

func (e *contEnv) write(path, body string) {
	e.t.Helper()
	writeNote(e.t, e.root, path, body)
	later := time.Now().Add(time.Hour)
	_ = os.Chtimes(filepath.Join(e.root, path), later, later)
}

func byText(cs []claims.Claim, text string) (claims.Claim, bool) {
	for _, c := range cs {
		if c.Text == text {
			return c, true
		}
	}
	return claims.Claim{}, false
}

const recursionV1 = "---\ntags: [recursao]\n---\n# Recursão\n\nO fato um é verdadeiro.\nA recursão precisa de um caso base.\nO fato três vai sumir da nota.\n"

func TestRevalidationKeepsIdentityAndExtractsOnlyWhatIsNew(t *testing.T) {
	e := newContEnv(t, map[string]string{"recursion.md": recursionV1}, false, 1)
	v1 := e.claimsOf("recursion.md")
	if len(v1) != 3 {
		t.Fatalf("v1 claims = %+v", v1)
	}
	e.answerClaim(v1[0].ID)
	card := e.card(v1[0].ID)
	if card.Reps != 1 {
		t.Fatalf("card = %+v", card)
	}

	// (a) line one is kept as is but moves down; (b) the base case line is
	// reworded, and line three is gone; (c) one new fact.
	e.write("recursion.md", "---\ntags: [recursao]\n---\n# Recursão\n\nUma introdução.\nO fato um é verdadeiro.\nA recursão precisa de um caso base sempre.\nUm fato novo apareceu aqui.\n")
	e.rescan()

	now := e.claimsOf("recursion.md")
	one, ok := byText(now, v1[0].Text)
	if !ok || one.ID != v1[0].ID || one.StartLine != 4 {
		t.Errorf("(a) verbatim Claim = %+v, want the same id on line 4", one)
	}
	if after := e.card(v1[0].ID); after.Reps != card.Reps || !after.Due.Equal(card.Due) {
		t.Errorf("(a) the kept Claim lost its history: %+v vs %+v", after, card)
	}
	base, ok := byText(now, v1[1].Text)
	if !ok || base.ID != v1[1].ID || base.StartLine != 5 || base.Quote != "A recursão precisa de um caso base sempre." {
		t.Errorf("(b) revalidated Claim = %+v", base)
	}
	_, intro := byText(now, "Uma introdução.")
	if _, ok := byText(now, "Um fato novo apareceu aqui."); !ok || !intro || len(now) != 4 {
		t.Errorf("(c) claims = %+v, want the two kept plus only the two new lines", now)
	}
	retired, err := e.w.RetiredClaims(t.Context())
	if err != nil || len(retired) != 1 || retired[0].ID != v1[2].ID || retired[0].Reason != claims.ReasonFailedRevalidation {
		t.Errorf("(b) retired = %+v %v", retired, err)
	}
	x := extraction(t, e.w, "recursion.md")
	if x.Drops[claims.DropKnown] != 2 {
		t.Errorf("(c) drops = %+v, want both kept Claims dropped as known (exact and by similarity)", x.Drops)
	}
	e.llm.mu.Lock()
	last := e.llm.extractions[len(e.llm.extractions)-1]
	revalidations := e.llm.revalidations
	e.llm.mu.Unlock()
	if !strings.Contains(last, "<known>\n- O fato um é verdadeiro.\n- A recursão precisa de um caso base.\n</known>") {
		t.Errorf("(c) extraction request = %q", last)
	}
	if revalidations != 1 {
		t.Errorf("revalidations = %d, want one call for the Note", revalidations)
	}
}

func TestDeletedNoteRecreatedUnderANewNameGetsItsHistoryBack(t *testing.T) {
	e := newContEnv(t, map[string]string{"recursion.md": recursionV1}, false, 1)
	v1 := e.claimsOf("recursion.md")
	e.answerClaim(v1[0].ID)
	card := e.card(v1[0].ID)

	e.remove("recursion.md")
	e.rescan()
	if r, _ := e.w.RetiredClaims(t.Context()); len(r) != 3 {
		t.Fatalf("retired = %d, want the three Claims of the removed Note", len(r))
	}
	e.write("recursion_v2.md", "---\ntags: [recursao]\n---\n# Recursão de novo\n\nO fato um é verdadeiro.\nA recursão precisa de um caso base.\n")
	e.rescan()

	now := e.claimsOf("recursion_v2.md")
	if len(now) != 2 || !slices.ContainsFunc(now, func(c claims.Claim) bool { return c.ID == v1[0].ID }) ||
		!slices.ContainsFunc(now, func(c claims.Claim) bool { return c.ID == v1[1].ID }) {
		t.Fatalf("claims of the recreated Note = %+v, want the old ids back", now)
	}
	if after := e.card(v1[0].ID); after.Reps != card.Reps || !after.Due.Equal(card.Due) {
		t.Errorf("the restored Claim lost its card: %+v vs %+v", after, card)
	}
	r, _ := e.w.RetiredClaims(t.Context())
	if len(r) != 1 || r[0].ID != v1[2].ID {
		t.Errorf("retired = %+v, want only the Claim the new Note lacks", r)
	}
}

func TestMediumMatchWaitsForConfirmation(t *testing.T) {
	e := newContEnv(t, map[string]string{"a.md": "# A\n\nSlices em Go são visões sobre um array subjacente.\nMaps não aceitam escrita concorrente.\n"}, false, 1)
	old := e.claimsOf("a.md")
	e.remove("a.md")
	e.write("b.md", "# B\n\nSlices em Go são visões de um array subjacente comum.\nMaps em Go não aceitam escrita concorrente.\n")
	e.rescan()
	ps, err := e.w.MatchProposals(t.Context())
	if err != nil || len(ps) != 2 {
		t.Fatalf("proposals = %+v %v", ps, err)
	}
	for _, p := range ps {
		if p.Similarity < claims.MatchConfirm || p.Similarity >= claims.MatchSame || !p.OldRetired || !p.OldNote.Gone {
			t.Errorf("proposal = %+v", p)
		}
	}
	st, _ := e.w.Continuity(t.Context())
	if st.Pending != 2 {
		t.Errorf("status = %+v", st)
	}
	n, err := e.w.ResolveMatches(t.Context(), []workspace.MatchDecision{
		{ClaimID: ps[0].New.ID, Accept: true}, {ClaimID: ps[1].New.ID, Accept: false}, {ClaimID: "unknown", Accept: true},
	})
	if err != nil || n != 2 {
		t.Fatalf("resolved %d, %v", n, err)
	}
	now := e.claimsOf("b.md")
	if !slices.ContainsFunc(now, func(c claims.Claim) bool { return c.ID == ps[0].Old.ID }) ||
		!slices.ContainsFunc(now, func(c claims.Claim) bool { return c.ID == ps[1].New.ID }) {
		t.Errorf("claims = %+v: accepted restores the old id, rejected keeps the new", now)
	}
	if ps, _ := e.w.MatchProposals(t.Context()); len(ps) != 0 {
		t.Errorf("proposals left = %+v", ps)
	}
	_ = old
}

func TestSplitAndMoveKeepClaimIdentity(t *testing.T) {
	e := newContEnv(t, map[string]string{
		"a.md": "# A\n\nO primeiro fato fica aqui.\nO segundo fato muda de nota.\n",
		"z.md": "# Z\n\nUm fato que vai para outra nota.\nUm fato que fica em Z.\n",
	}, false, 1)
	a, z := e.claimsOf("a.md"), e.claimsOf("z.md")

	// Split: a.md loses its second line to a new Note sorted after it.
	e.write("a.md", "# A\n\nO primeiro fato fica aqui.\n")
	e.write("b.md", "# B\n\nO segundo fato muda de nota.\n")
	// Move: z.md's first line goes to a Note sorted before it.
	e.write("m.md", "# M\n\nUm fato que vai para outra nota.\n")
	e.write("z.md", "# Z\n\nUm fato que fica em Z.\n")
	e.rescan()

	if got := e.claimsOf("b.md"); len(got) != 1 || got[0].ID != a[1].ID {
		t.Errorf("split: claims of b.md = %+v, want %s", got, a[1].ID)
	}
	if got := e.claimsOf("a.md"); len(got) != 1 || got[0].ID != a[0].ID {
		t.Errorf("split: claims of a.md = %+v", got)
	}
	if got := e.claimsOf("m.md"); len(got) != 1 || got[0].ID != z[0].ID {
		t.Errorf("move: claims of m.md = %+v, want %s", got, z[0].ID)
	}
	if got := e.claimsOf("z.md"); len(got) != 1 || got[0].ID != z[1].ID {
		t.Errorf("move: claims of z.md = %+v", got)
	}
	if r, _ := e.w.RetiredClaims(t.Context()); len(r) != 0 {
		t.Errorf("retired = %+v, want none", r)
	}
}

func TestWithoutTheModelNothingMatchesUntilItIsInstalled(t *testing.T) {
	e := newContEnv(t, map[string]string{"recursion.md": recursionV1}, true, 1)
	v1 := e.claimsOf("recursion.md")
	st, err := e.w.Continuity(t.Context())
	if err != nil || !st.Enabled || st.ModelReady || !errors.Is(st.ModelErr, workspace.ErrModelMissing) {
		t.Fatalf("status = %+v %v", st, err)
	}
	e.remove("recursion.md")
	e.rescan()
	e.write("again.md", recursionV1)
	e.rescan()
	if got := e.claimsOf("again.md"); len(got) != 3 || got[0].ID == v1[0].ID {
		t.Fatalf("without the model the recreated Note gets new Claims: %+v", got)
	}

	e.model.ready.Store(true)
	e.w.ReloadModel()
	waitFor(t, "model", func() bool { st, _ := e.w.Continuity(t.Context()); return st.ModelReady })
	e.settle()
	got := e.claimsOf("again.md")
	if len(got) != 3 || !slices.ContainsFunc(got, func(c claims.Claim) bool { return c.ID == v1[0].ID }) {
		t.Errorf("after installing the model = %+v, want the old ids", got)
	}
}

func TestPurgeOneAndByTopic(t *testing.T) {
	e := newContEnv(t, map[string]string{
		"a.md": "---\ntags: [go]\n---\n# A\n\nPrimeiro fato de Go.\nSegundo fato de Go.\n",
		"b.md": "---\ntags: [rede]\n---\n# B\n\nUm fato de rede.\n",
		"c.md": "# C\n\nUm fato sem tópico.\n",
	}, true, 1)
	e.remove("a.md")
	e.remove("b.md")
	e.remove("c.md")
	e.rescan()
	r, _ := e.w.RetiredClaims(t.Context())
	if len(r) != 4 {
		t.Fatalf("retired = %d", len(r))
	}
	n, err := e.w.Purge(t.Context(), []string{r[0].ID, "not-retired"}, nil)
	if err != nil || n != 1 {
		t.Fatalf("purge one = %d %v", n, err)
	}
	if n, _ := e.w.Purge(t.Context(), nil, []string{"rede", workspace.NoTopic}); n != 2 {
		t.Errorf("purge by topic = %d, want 2", n)
	}
	left, _ := e.w.RetiredClaims(t.Context())
	if len(left) != 1 || !slices.Equal(left[0].Note.Topics, []string{"go"}) {
		t.Errorf("left = %+v", left)
	}
	if n, _ := e.w.Purge(t.Context(), nil, nil); n != 0 {
		t.Error("nothing asked, nothing purged")
	}
}

func TestContradictionsAreJudgedOnceAndProposeACorrection(t *testing.T) {
	e := newContEnv(t, map[string]string{
		"busca.md":  "# Busca\n\nBusca binária exige um array ordenado sempre.\n",
		"outra.md":  "# Outra\n\nBusca binária exige um array desordenado.\n",
		"outra2.md": "# Mais\n\nBusca binária pede um vetor ordenado sempre.\n",
	}, false, 1)
	waitFor(t, "a judgement", func() bool { e.llm.mu.Lock(); defer e.llm.mu.Unlock(); return e.llm.judgements >= 1 })
	e.settle()
	time.Sleep(100 * time.Millisecond)
	e.llm.mu.Lock()
	judged := e.llm.judgements
	e.llm.mu.Unlock()
	if judged != 1 {
		t.Errorf("judgements = %d, want 1 (the daily cap)", judged)
	}
	pending, err := e.w.PendingEdits(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].Kind != noteedit.KindCorrection || !strings.HasPrefix(pending[0].Reason, "Contradição: ") ||
		!strings.Contains(pending[0].Comment, "Contradição com «") {
		t.Fatalf("pending = %+v", pending)
	}

	// The next day the cap resets; the judged pair is not judged again.
	e.nextDay()
	e.w.ReloadModel()
	waitFor(t, "the other pairs", func() bool { e.llm.mu.Lock(); defer e.llm.mu.Unlock(); return e.llm.judgements >= 2 })
	e.nextDay()
	e.w.ReloadModel()
	e.settle()
	time.Sleep(100 * time.Millisecond)
	db := workspace.ProjectionDB(e.w)
	cs, _ := projection.Contradictions(t.Context(), db)
	seen := map[string]bool{}
	for _, c := range cs {
		if seen[c.Key] {
			t.Errorf("pair %s judged twice", c.Key)
		}
		seen[c.Key] = true
	}
	e.llm.mu.Lock()
	defer e.llm.mu.Unlock()
	if e.llm.judgements != len(cs) {
		t.Errorf("judgements = %d, recorded = %d", e.llm.judgements, len(cs))
	}
}

func state(id, path, origin string, seq int, text string) projection.ClaimState {
	return projection.ClaimState{Claim: claims.Claim{ID: id, NotePath: path, NoteHash: origin, Text: text}, Seq: seq, OriginHash: origin}
}

func TestMatchingsTiersDowngradeAndSiblings(t *testing.T) {
	texts := map[string]string{
		"old":     "a recursão precisa de um caso base",
		"sib":     "a recursão precisa de um caso base", // same Note version as new: never a candidate
		"new":     "a recursão precisa de um caso base",
		"medium":  "slices em go são visões sobre arrays",
		"medium2": "slices em go são visões de arrays",
		"far":     "fotossíntese acontece nas folhas",
	}
	vecs := map[string][]float32{}
	for id, txt := range texts {
		v, _ := embed.Fake{}.Embed(t.Context(), []string{txt})
		vecs[id] = v[0]
	}
	old := state("old", "r.md", "h1", 0, texts["old"])
	old.Retired, old.RetireReason, old.RetiredHash, old.Matched = true, claims.ReasonFailedRevalidation, "h2", true
	medium := state("medium", "s.md", "h1", 1, texts["medium"])
	medium.Matched = true
	live := []projection.ClaimState{
		old, medium,
		state("sib", "r.md", "h2", 2, texts["sib"]),
		state("new", "r.md", "h2", 3, texts["new"]),
		state("medium2", "t.md", "h1", 4, texts["medium2"]),
		state("far", "u.md", "h1", 5, texts["far"]),
	}
	got := map[string]claims.Matching{}
	for _, m := range workspace.Matchings(live, vecs, "m") {
		got[m.ClaimID] = m
	}
	if m := got["sib"]; m.Tier != claims.TierConfirm || m.OldClaimID != "old" || !m.Downgraded {
		t.Errorf("sib = %+v, want old, downgraded: its Note's Revalidation just retired old", m)
	}
	if m := got["new"]; m.OldClaimID == "sib" {
		t.Errorf("new = %+v: a Claim of the same Note version is never a candidate", m)
	}
	if m := got["medium2"]; m.Tier != claims.TierConfirm || m.OldClaimID != "medium" {
		t.Errorf("medium2 = %+v", m)
	}
	if m := got["far"]; m.Tier != claims.TierNew {
		t.Errorf("far = %+v", m)
	}
	if _, ok := got["old"]; ok {
		t.Error("Retired or already matched Claims are not matched again")
	}

	// Moved to another Note, the same text is not downgraded and restores.
	moved := state("moved", "other.md", "h9", 6, texts["old"])
	ms := workspace.Matchings([]projection.ClaimState{old, moved}, map[string][]float32{"old": vecs["old"], "moved": vecs["new"]}, "m")
	if len(ms) != 1 || ms[0].Tier != claims.TierSame || ms[0].OldClaimID != "old" {
		t.Errorf("moved = %+v", ms)
	}
}

func TestContradictionCandidatesSkipSameNoteRetiredAndJudged(t *testing.T) {
	vec := func(s string) []float32 { v, _ := embed.Fake{}.Embed(t.Context(), []string{s}); return v[0] }
	a := state("a", "x.md", "h", 0, "busca binária exige um array ordenado sempre")
	b := state("b", "y.md", "h", 1, "busca binária exige um array desordenado")
	c := state("c", "x.md", "h", 2, "busca binária exige um array desordenado")
	d := state("d", "z.md", "h", 3, "busca binária exige um array desordenado")
	d.Retired = true
	vecs := map[string][]float32{"a": vec(a.Text), "b": vec(b.Text), "c": vec(c.Text), "d": vec(d.Text)}
	got := workspace.ContradictionCandidates([]projection.ClaimState{a, b, c, d}, vecs, nil)
	if len(got) != 2 || got[0].Similarity < got[1].Similarity {
		t.Fatalf("candidates = %+v", got)
	}
	for _, p := range got {
		if p.A.NotePath == p.B.NotePath || p.A.Retired || p.B.Retired {
			t.Errorf("bad pair %+v", p)
		}
	}
	judged := map[string]bool{claims.PairKey(a.Claim, b.Claim): true}
	if got := workspace.ContradictionCandidates([]projection.ClaimState{a, b}, vecs, judged); len(got) != 0 {
		t.Errorf("a judged pair version is not judged again: %+v", got)
	}
	b.Text = "busca binária exige um array desordenado agora"
	if got := workspace.ContradictionCandidates([]projection.ClaimState{a, b}, vecs, judged); len(got) != 1 {
		t.Errorf("a reworded Claim is a new pair version: %+v", got)
	}
}

func TestMatchingsInheritAnOldClaimOnce(t *testing.T) {
	text := "a recursão precisa de um caso base"
	v, _ := embed.Fake{}.Embed(t.Context(), []string{text})
	old := state("old", "r.md", "h1", 0, text)
	old.Retired, old.RetireReason, old.Matched = true, claims.ReasonNoteRemoved, true
	n1, n2 := state("n1", "s.md", "h2", 1, text), state("n2", "s.md", "h2", 2, text)
	vecs := map[string][]float32{"old": v[0], "n1": v[0], "n2": v[0]}
	ms := workspace.Matchings([]projection.ClaimState{old, n1, n2}, vecs, "m")
	if len(ms) != 2 || ms[0].ClaimID != "n1" || ms[0].Tier != claims.TierSame || ms[0].OldClaimID != "old" {
		t.Fatalf("matchings = %+v, want n1 to inherit old", ms)
	}
	if ms[1].OldClaimID == "old" {
		t.Errorf("n2 = %+v: old was inherited by n1 already", ms[1])
	}

	// Inherited in the log (and active since): not a candidate either.
	old.Retired, old.Inherited = false, true
	ms = workspace.Matchings([]projection.ClaimState{old, n2}, map[string][]float32{"old": v[0], "n2": v[0]}, "m")
	if len(ms) != 1 || ms[0].Tier != claims.TierNew || ms[0].OldClaimID != "" {
		t.Errorf("matchings = %+v, want n2 new", ms)
	}
}

// A correction proposed for a judged Contradiction, once approved and
// written, resolves it: "Primeira Contradiction resolvida" unlocks and pays
// its Coins once, and the user's own correction Achievement does not.
func TestApprovingAContradictionFixUnlocksItsAchievementOnce(t *testing.T) {
	e := newContEnv(t, map[string]string{
		"busca.md": "# Busca\n\nBusca binária exige um array ordenado sempre.\n",
		"outra.md": "# Outra\n\nBusca binária exige um array desordenado.\n",
	}, false, 1)
	waitFor(t, "a judgement", func() bool { e.llm.mu.Lock(); defer e.llm.mu.Unlock(); return e.llm.judgements >= 1 })
	var pending []projection.EditRow
	waitFor(t, "the proposal", func() bool {
		var err error
		pending, err = e.w.PendingEdits(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return len(pending) == 1
	})
	if p := pending[0]; p.Kind != noteedit.KindCorrection || p.Source != noteedit.SourceContradiction {
		t.Fatalf("proposal = %+v, want a correction from a Contradiction", p)
	}
	unlocked := func() map[economy.AchievementID]bool {
		as, err := e.w.Achievements(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		out := map[economy.AchievementID]bool{}
		for _, a := range as {
			out[a.ID] = a.Unlocked
		}
		return out
	}
	balance := func() int {
		s, err := e.w.Shop(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return s.Coins
	}
	if unlocked()["contradiction"] {
		t.Fatal("unlocked by a proposal alone")
	}
	before := balance()

	a, err := e.w.ApproveEdits(t.Context(), []string{pending[0].ID})
	if err != nil || a.Applied != 1 {
		t.Fatalf("approval = %+v, %v", a, err)
	}
	got := unlocked()
	if !got["contradiction"] || got["content_corrected"] {
		t.Errorf("unlocked = %v, want contradiction and not content_corrected", got)
	}
	ach, _ := economy.AchievementByID("contradiction")
	if ach.Coins != 50 {
		t.Fatalf("contradiction pays %d Coins", ach.Coins)
	}
	if got := balance() - before; got != ach.Coins {
		t.Errorf("credited %d Coins, want %d", got, ach.Coins)
	}

	// The written Note is scanned again, and a rebuild changes nothing.
	e.rescan()
	e.reopen()
	if got := balance() - before; got != ach.Coins {
		t.Errorf("after a rescan and a rebuild: credited %d Coins, want %d once", got, ach.Coins)
	}
}
