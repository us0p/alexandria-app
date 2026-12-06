package chat_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/chat"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
)

func TestParseRef(t *testing.T) {
	tests := []struct {
		ref, kind, id string
		ok            bool
	}{
		{chat.AnswerRef("a1"), "answer", "a1", true},
		{chat.DoubtRef("d1"), "doubt", "d1", true},
		{"answer:", "", "", false},
		{"doubt:", "", "", false},
		{"question:q", "", "", false},
		{"", "", "", false},
	}
	for _, tt := range tests {
		kind, id, ok := chat.ParseRef(tt.ref)
		if kind != tt.kind || id != tt.id || ok != tt.ok {
			t.Errorf("ParseRef(%q) = %q, %q, %v", tt.ref, kind, id, ok)
		}
	}
}

func TestContextRenderSkipsEmptyFieldsAndCapsThePassage(t *testing.T) {
	full := chat.Context{
		Question: "Q?", Expected: "E", Answer: "A", Correction: "C", Claim: "CL", Passage: "P", NoteTitle: `Ti"tle`,
	}.Render()
	for _, want := range []string{"Question: Q?", "Expected answer: E", "Student's answer: A", "Correction: C", "Claim: CL", "<note_passage title=\"Ti'tle\">\nP\n"} {
		if !strings.Contains(full, want) {
			t.Errorf("context lacks %q:\n%s", want, full)
		}
	}
	sparse := chat.Context{Question: "Q?"}.Render()
	for _, no := range []string{"Expected", "Correction", "Claim", "note_passage", "Doubt"} {
		if strings.Contains(sparse, no) {
			t.Errorf("sparse context has %q:\n%s", no, sparse)
		}
	}
	long := chat.Context{Passage: strings.Repeat("ab\n", chat.MaxPassage)}.Render()
	if n := len([]rune(long)); n > chat.MaxPassage+200 {
		t.Errorf("passage not capped: %d runes", n)
	}
}

func TestHistoryKeepsTheNewestMessagesAndAlwaysTheLast(t *testing.T) {
	msgs := []chat.Message{
		{Role: chat.User, Text: "one"},
		{Role: chat.Assistant, Text: "two"},
		{Role: chat.User, Text: "three"},
	}
	got := chat.History(msgs)
	if got != "<conversation>\nStudent: one\nTutor: two\nStudent: three\n</conversation>\n" {
		t.Errorf("history = %q", got)
	}
	big := []chat.Message{
		{Role: chat.User, Text: "old"},
		{Role: chat.Assistant, Text: strings.Repeat("x", chat.MaxHistory)},
		{Role: chat.User, Text: "last"},
	}
	got = chat.History(big)
	if strings.Contains(got, "old") || !strings.Contains(got, "Student: last") {
		t.Errorf("trimmed history = %.80q", got)
	}
	huge := chat.History([]chat.Message{{Role: chat.User, Text: strings.Repeat("y", chat.MaxHistory*2)}})
	if !strings.Contains(huge, "Student: yyy") {
		t.Error("the last message must stay even when it alone is over the cap")
	}
}

func TestReply(t *testing.T) {
	thread := []chat.Message{{Role: chat.User, Text: "Why?"}}
	c := chat.Context{Question: "Q?"}

	t.Run("search", func(t *testing.T) {
		f := &llmtest.Fake{Search: true, Replies: []llmtest.Reply{{Resp: llm.Response{
			Text: "  Because &amp; so.  ", Model: "m", Sources: []llm.Source{{Title: "A", URL: "https://a"}, {Title: "none"}},
		}}}}
		r, err := chat.Replier{LLM: f, Language: applang.Default}.Reply(t.Context(), c, thread)
		if err != nil || r.Text != "Because & so." || !r.Searched || r.Model != "m" || len(r.Sources) != 1 || r.Sources[0].URL != "https://a" {
			t.Fatalf("reply = %+v, %v", r, err)
		}
		req := f.Calls()[0]
		if !req.WebSearch || req.Purpose != llm.PurposeQuestionChat || !strings.HasPrefix(req.User, applang.Header(applang.Default)) ||
			!strings.Contains(req.User, "Question: Q?") || !strings.Contains(req.User, "Student: Why?") {
			t.Errorf("request = %+v", req)
		}
	})

	t.Run("no search drops the sources", func(t *testing.T) {
		f := &llmtest.Fake{Replies: []llmtest.Reply{{Resp: llm.Response{Text: "ok", Sources: []llm.Source{{URL: "https://a"}}}}}}
		r, err := chat.Replier{LLM: f}.Reply(t.Context(), c, thread)
		if err != nil || r.Searched || len(r.Sources) != 0 || f.Calls()[0].WebSearch {
			t.Fatalf("reply = %+v, %v, call %+v", r, err, f.Calls()[0])
		}
	})

	t.Run("errors", func(t *testing.T) {
		if _, err := (chat.Replier{}).Reply(t.Context(), c, thread); !errors.Is(err, chat.ErrNoLLM) {
			t.Errorf("no model: %v", err)
		}
		boom := errors.New("boom")
		if _, err := (chat.Replier{LLM: &llmtest.Fake{Replies: []llmtest.Reply{{Err: boom}}}}).Reply(t.Context(), c, thread); !errors.Is(err, boom) {
			t.Errorf("model error: %v", err)
		}
		if _, err := (chat.Replier{LLM: &llmtest.Fake{Replies: []llmtest.Reply{{Resp: llm.Response{Text: "  "}}}}}).Reply(t.Context(), c, thread); err == nil {
			t.Error("an empty answer must fail")
		}
	})
}
