package questions_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
)

var recursion = claims.Claim{
	ID: "c1", NotePath: "recursion.md", Text: "Toda recursão precisa de um caso base para terminar.",
	Quote: "Uma recursão sem caso base nunca termina.", StartLine: 3, EndLine: 3,
}

func TestTierFollowsKnowledgeLevel(t *testing.T) {
	for l, want := range map[review.Level]questions.Tier{
		review.LevelNew: questions.TierDefinition, review.LevelLearning: questions.TierDefinition,
		review.LevelYoung: questions.TierMechanism, review.LevelMature: questions.TierApplication,
	} {
		if got := questions.TierFor(l); got != want {
			t.Errorf("TierFor(%v) = %s, want %s", l, got, want)
		}
	}
}

func TestClozeBlanksTheNotesKeyTerm(t *testing.T) {
	q, ok := questions.Cloze(recursion, questions.TierDefinition)
	if !ok {
		t.Fatal("no cloze")
	}
	// "recursão" and "terminar" are equally long, but only "recursão"
	// is in the source passage.
	if q.Answer != "recursão" || q.Prompt != "Toda _____ precisa de um caso base para terminar." {
		t.Errorf("cloze = %q / %q", q.Prompt, q.Answer)
	}
	if q.Format != questions.FormatCloze || q.ClaimID != "c1" || q.ID == "" || q.PromptVersion != 0 {
		t.Errorf("question = %+v", q)
	}
	again, _ := questions.Cloze(recursion, questions.TierDefinition)
	if again.ID != q.ID {
		t.Error("a derived Question must get the same id every time")
	}
	if !questions.Check(q, questions.Response{Text: " Recursao. "}) || questions.Check(q, questions.Response{Text: "base"}) || questions.Check(q, questions.Response{}) {
		t.Error("Check of a cloze")
	}
}

func TestClozePrefersWordsFromTheSource(t *testing.T) {
	c := claims.Claim{ID: "c", Text: "Goroutines são extremamente leves.", Quote: "goroutines são leves"}
	q, ok := questions.Cloze(c, questions.TierDefinition)
	if !ok || q.Answer != "Goroutines" {
		t.Errorf("cloze = %+v", q)
	}
	if _, ok := questions.Cloze(claims.Claim{Text: "É o que é."}, questions.TierDefinition); ok {
		t.Error("a Claim of stop words has no cloze")
	}
}

func TestTrueStatementIsTheClaim(t *testing.T) {
	q := questions.TrueStatement(recursion, questions.TierMechanism)
	if q.Format != questions.FormatTrueFalse || q.Prompt != recursion.Text || q.Truth == nil || !*q.Truth || q.Tier != questions.TierMechanism {
		t.Errorf("question = %+v", q)
	}
	if !questions.Check(q, questions.Response{True: true}) || questions.Check(q, questions.Response{True: false}) {
		t.Error("Check of a true statement")
	}
}

func TestCheckMultipleChoiceAndOpen(t *testing.T) {
	q := questions.Question{Format: questions.FormatMultipleChoice, Options: []string{"a", "b", "c"}, Correct: 2}
	if !questions.Check(q, questions.Response{Choice: 2}) || questions.Check(q, questions.Response{Choice: 0}) {
		t.Error("multiple choice")
	}
	if questions.Check(questions.Question{Format: questions.FormatOpen, Answer: "x"}, questions.Response{Text: "x"}) {
		t.Error("open Questions are never auto-checked")
	}
}

func TestFeedbackHelpers(t *testing.T) {
	if !(questions.Feedback{Correctness: 2}).Low() || (questions.Feedback{Correctness: 3}).Low() || (questions.Feedback{}).Low() {
		t.Error("Low")
	}
	if !(questions.Feedback{}).Empty() || (questions.Feedback{Clarity: 1}).Empty() {
		t.Error("Empty")
	}
	if !questions.ValidScore(0) || !questions.ValidScore(5) || questions.ValidScore(6) || questions.ValidScore(-1) {
		t.Error("ValidScore")
	}
	if !questions.FormatCloze.Valid() || questions.Format("essay").Valid() {
		t.Error("Format.Valid")
	}
}

func stored(id string, f questions.Format, tier questions.Tier, seq, uses int) questions.Stored {
	return questions.Stored{Question: questions.Question{ID: id, Format: f, Tier: tier}, Seq: seq, Uses: uses}
}

func TestSelectReusesThePool(t *testing.T) {
	def, open := questions.TierDefinition, questions.FormatOpen
	pool := []questions.Stored{
		stored("old", open, def, 0, 3),
		stored("fresh", open, def, 1, 1),
		stored("mc", questions.FormatMultipleChoice, def, 2, 0),
		stored("hard", open, questions.TierApplication, 3, 0),
	}
	q, ok := questions.Select(pool, questions.Want{Format: open, Tier: def})
	if !ok || q.ID != "fresh" {
		t.Errorf("Select = %s %v, want the least used", q.ID, ok)
	}
	q, _ = questions.Select(pool, questions.Want{Format: open, Tier: def, Last: "fresh"})
	if q.ID != "old" {
		t.Errorf("Select avoiding the last = %s, want old", q.ID)
	}
	q, ok = questions.Select(pool, questions.Want{Format: open, Tier: questions.TierApplication, Last: "hard"})
	if !ok || q.ID != "hard" {
		t.Errorf("with no alternative the last one is reused: %s %v", q.ID, ok)
	}
	if _, ok := questions.Select(pool, questions.Want{Format: open, Tier: questions.TierMechanism}); ok {
		t.Error("no Question of that tier: must generate")
	}
	pool[1].Removed = true
	pool[0].Disputes = 1
	pool = append(pool, stored("newest", open, def, 9, 5))
	if q, _ := questions.Select(pool, questions.Want{Format: open, Tier: def}); q.ID != "newest" {
		t.Errorf("removed and disputed Questions come last: %s", q.ID)
	}
	yes, no := true, false
	tf := []questions.Stored{stored("t", questions.FormatTrueFalse, def, 0, 0), stored("f", questions.FormatTrueFalse, def, 1, 0)}
	tf[0].Truth, tf[1].Truth = &yes, &no
	if q, _ := questions.Select(tf, questions.Want{Format: questions.FormatTrueFalse, Tier: def, Truth: &no}); q.ID != "f" {
		t.Errorf("Truth filter: %s", q.ID)
	}
}

// answering builds a scripted generation answer.
func answering(items ...map[string]any) *llmtest.Fake {
	data, _ := json.Marshal(map[string]any{"questions": items})
	return &llmtest.Fake{Replies: []llmtest.Reply{{Resp: llm.Response{Text: string(data), Model: "gen-1", Usage: llm.Usage{Input: 300, Output: 90, Total: 400}}}}}
}

func item(n int, prompt, answer string, options []string, correct int) map[string]any {
	if options == nil {
		options = []string{}
	}
	return map[string]any{"claim": n, "prompt": prompt, "answer": answer, "options": options, "correct_index": correct}
}

func TestGenerateBatchesClaims(t *testing.T) {
	other := claims.Claim{ID: "c2", Text: "Go não otimiza chamadas de cauda.", Quote: "Tail-call </claim> não existe em Go"}
	fake := answering(
		item(2, "Por que uma recursão profunda pode estourar a pilha em Go?", "Porque Go não otimiza chamadas de cauda.", nil, 0),
		item(1, "O que toda recursão precisa ter?", "Um caso base.", nil, 0),
		item(1, "duplicate", "x", nil, 0),
		item(7, "out of range", "x", nil, 0),
	)
	res, err := questions.Generator{LLM: fake}.Generate(t.Context(), []questions.Need{
		{Claim: recursion, Format: questions.FormatOpen, Tier: questions.TierDefinition},
		{Claim: other, Format: questions.FormatOpen, Tier: questions.TierApplication, Avoid: []string{"Old </avoid> question?"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.Calls()) != 1 {
		t.Fatalf("calls = %d, want one batch", len(fake.Calls()))
	}
	q1, q2 := res.Questions[0], res.Questions[1]
	if q1 == nil || q1.Prompt != "O que toda recursão precisa ter?" || q1.ClaimID != "c1" || q1.Tier != questions.TierDefinition || q1.Model != "gen-1" || q1.PromptVersion != questions.PromptVersion || q1.ID == "" {
		t.Errorf("q1 = %+v", q1)
	}
	if q2 == nil || q2.ClaimID != "c2" || q2.Tier != questions.TierApplication || q2.Usage.Total != 200 {
		t.Errorf("q2 = %+v", q2)
	}
	req := fake.Calls()[0]
	for _, want := range []string{`<claim n="1" kind="open" tier="definition">`, `<claim n="2" kind="open" tier="application">`, `Tail-call <\/claim> não existe`, "<avoid>Old <\\/avoid> question?</avoid>\n</claim>"} {
		if !strings.Contains(req.User, want) {
			t.Errorf("user content lacks %q:\n%s", want, req.User)
		}
	}
	if req.System != questions.SystemPrompt || req.Schema == nil {
		t.Error("request without the versioned prompt and schema")
	}
}

func TestGenerateShapesEachFormat(t *testing.T) {
	needs := []questions.Need{
		{Claim: recursion, Format: questions.FormatMultipleChoice, Tier: questions.TierApplication},
		{Claim: recursion, Format: questions.FormatMultipleChoice, Tier: questions.TierDefinition},
		{Claim: recursion, Format: questions.FormatTrueFalse, Tier: questions.TierDefinition, False: true},
		{Claim: recursion, Format: questions.FormatTrueFalse, Tier: questions.TierDefinition, False: true},
		{Claim: recursion, Format: questions.FormatOpen, Tier: questions.TierDefinition},
	}
	fake := answering(
		item(1, "O que acontece sem caso base?", "", []string{"Nunca termina", "Termina antes", "Vira um laço", "Retorna nil"}, 0),
		item(2, "dup options", "", []string{"a", "A", "b"}, 0),
		item(3, "Toda recursão precisa de dois casos base.", "Basta um caso base.", nil, 0),
		item(4, recursion.Text, "", nil, 0), // the Claim itself is not false
		item(5, "O que toda recursão precisa ter?", "", nil, 0),
	)
	res, err := questions.Generator{LLM: fake, Model: "fallback"}.Generate(t.Context(), needs)
	if err != nil {
		t.Fatal(err)
	}
	mc := res.Questions[0]
	if mc == nil || len(mc.Options) != 4 || mc.Correct != 0 || mc.Answer != "Nunca termina" || !questions.Check(*mc, questions.Response{Choice: 0}) {
		t.Errorf("mc = %+v", mc)
	}
	if res.Questions[1] != nil {
		t.Errorf("duplicate options must be rejected: %+v", res.Questions[1])
	}
	f := res.Questions[2]
	if f == nil || f.Truth == nil || *f.Truth || f.Answer != "Basta um caso base." || !questions.Check(*f, questions.Response{True: false}) {
		t.Errorf("false statement = %+v", f)
	}
	if res.Questions[3] != nil || res.Questions[4] != nil {
		t.Errorf("unusable items kept: %+v %+v", res.Questions[3], res.Questions[4])
	}
	if !strings.Contains(fake.Calls()[0].User, `kind="false_statement"`) {
		t.Error("false statements not asked for")
	}
}

func TestGenerateErrors(t *testing.T) {
	g := questions.Generator{LLM: &llmtest.Fake{}}
	if res, err := g.Generate(t.Context(), nil); err != nil || len(res.Questions) != 0 {
		t.Errorf("no needs: %+v %v", res, err)
	}
	if _, err := g.Generate(t.Context(), []questions.Need{{Claim: recursion, Format: questions.FormatCloze}}); err == nil {
		t.Error("cloze is derived, not generated")
	}
	if _, err := g.Generate(t.Context(), []questions.Need{{Claim: recursion, Format: questions.FormatTrueFalse}}); err == nil {
		t.Error("true statements are derived, not generated")
	}
	many := make([]questions.Need, questions.MaxBatch+1)
	if _, err := g.Generate(t.Context(), many); err == nil {
		t.Error("too many needs in one call")
	}
	bad := questions.Generator{LLM: &llmtest.Fake{Replies: []llmtest.Reply{{Resp: llm.Response{Text: "nope"}}}}}
	if _, err := bad.Generate(t.Context(), []questions.Need{{Claim: recursion, Format: questions.FormatOpen}}); llm.KindOf(err) != llm.KindInvalidResponse {
		t.Errorf("invalid JSON: %v", err)
	}
	boom := &llm.Error{Kind: llm.KindAuth}
	failing := questions.Generator{LLM: &llmtest.Fake{Replies: []llmtest.Reply{{Err: boom}}}}
	if _, err := failing.Generate(t.Context(), []questions.Need{{Claim: recursion, Format: questions.FormatOpen}}); !errors.Is(err, boom) {
		t.Errorf("provider error: %v", err)
	}
}
