package doubt_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/doubt"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
)

func reply(text string, sources ...llm.Source) llmtest.Reply {
	return llmtest.Reply{Resp: llm.Response{Text: text, Model: "m", Sources: sources}}
}

func TestAnswerWithSearchRecordsTheSources(t *testing.T) {
	fake := &llmtest.Fake{Search: true, Replies: []llmtest.Reply{reply("  Porque sim &amp; pronto.  ",
		llm.Source{Title: "A", URL: "https://a"}, llm.Source{Title: "sem url"}, llm.Source{Title: "B", URL: "https://b"})}}
	got, err := doubt.Answerer{LLM: fake, Language: applang.EN}.Answer(t.Context(), doubt.Input{Text: "Why?"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "Porque sim & pronto." || !got.Searched || got.Model != "m" {
		t.Errorf("answer = %+v", got)
	}
	want := []doubt.Source{{Title: "A", URL: "https://a"}, {Title: "B", URL: "https://b"}}
	if len(got.Sources) != 2 || got.Sources[0] != want[0] || got.Sources[1] != want[1] {
		t.Errorf("sources = %+v", got.Sources)
	}
	req := fake.Calls()[0]
	if !req.WebSearch || req.Purpose != llm.PurposeDoubtAnswer || req.Schema != nil || req.System != doubt.AnswerPrompt {
		t.Errorf("request = %+v", req)
	}
	if !strings.HasPrefix(req.User, "<app_language>English</app_language>\n") || !strings.Contains(req.User, "<doubt>\nWhy?\n</doubt>") {
		t.Errorf("user content = %q", req.User)
	}
}

func TestAnswerWithoutSearchSaysSoAndKeepsNoSources(t *testing.T) {
	// A provider without search ignores the flag; even if it returned
	// sources they are not trusted as a grounded answer.
	fake := &llmtest.Fake{Replies: []llmtest.Reply{reply("Só pela nota.", llm.Source{URL: "https://stray"})}}
	a := doubt.Answerer{LLM: fake, Language: applang.PTBR}
	if a.CanSearch() {
		t.Fatal("a provider without search must not report it")
	}
	got, err := a.Answer(t.Context(), doubt.Input{Text: "Por quê?"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Searched || len(got.Sources) != 0 {
		t.Errorf("answer = %+v", got)
	}
	if fake.Calls()[0].WebSearch {
		t.Error("asked for search from a provider that has none")
	}
}

func TestAnswerSendsTheNoteAndTheQuestion(t *testing.T) {
	fake := &llmtest.Fake{Replies: []llmtest.Reply{reply("ok")}}
	_, err := doubt.Answerer{LLM: fake}.Answer(t.Context(), doubt.Input{
		Text: "Por quê?", NoteTitle: `Recursão "viva"`, NoteExcerpt: "Todo caso base para.",
		Question: doubt.Snapshot{Prompt: "Pergunta?", Answer: "Minha resposta", Correction: "A correção"},
	})
	if err != nil {
		t.Fatal(err)
	}
	u := fake.Calls()[0].User
	for _, want := range []string{
		"<app_language>Brazilian Portuguese</app_language>", `<note title="Recursão 'viva'">`, "Todo caso base para.",
		"Question: Pergunta?", "Student's answer: Minha resposta", "Correction: A correção",
	} {
		if !strings.Contains(u, want) {
			t.Errorf("user content lacks %q:\n%s", want, u)
		}
	}
	// Without a link there is neither section.
	fake = &llmtest.Fake{Replies: []llmtest.Reply{reply("ok")}}
	if _, err := (doubt.Answerer{LLM: fake}).Answer(t.Context(), doubt.Input{Text: "x"}); err != nil {
		t.Fatal(err)
	}
	if u := fake.Calls()[0].User; strings.Contains(u, "<note") || strings.Contains(u, "<question>") {
		t.Errorf("unlinked doubt sends context:\n%s", u)
	}
}

func TestAnswerFailures(t *testing.T) {
	boom := errors.New("boom")
	if _, err := (doubt.Answerer{}).Answer(t.Context(), doubt.Input{Text: "x"}); !errors.Is(err, doubt.ErrNoLLM) {
		t.Errorf("no model: %v", err)
	}
	fake := &llmtest.Fake{Replies: []llmtest.Reply{{Err: boom}}}
	if _, err := (doubt.Answerer{LLM: fake}).Answer(t.Context(), doubt.Input{Text: "x"}); !errors.Is(err, boom) {
		t.Errorf("provider error: %v", err)
	}
	fake = &llmtest.Fake{Replies: []llmtest.Reply{reply("  \n ")}}
	_, err := doubt.Answerer{LLM: fake}.Answer(t.Context(), doubt.Input{Text: "x"})
	if llm.KindOf(err) != llm.KindInvalidResponse {
		t.Errorf("empty answer: %v", err)
	}
}

func TestStateAndHelpers(t *testing.T) {
	if !doubt.Open.Valid() || !doubt.Resolved.Valid() || doubt.State("x").Valid() {
		t.Error("State.Valid")
	}
	if !(doubt.Snapshot{}).Empty() || (doubt.Snapshot{Prompt: "p"}).Empty() {
		t.Error("Snapshot.Empty")
	}
	if got := doubt.Clean("  a\nb \n"); got != "a\nb" {
		t.Errorf("Clean = %q", got)
	}
}
