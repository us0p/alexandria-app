package workspace_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/eventlog"

	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/llm/llmtest"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// rewriteReply is a usable rewrite for the Claim in the request.
func rewriteReply(n int) llmtest.Reply {
	text := fmt.Sprintf(`{"prompt":"Pergunta reescrita %d","answer":"Resposta reescrita %d","options":[],"correct_index":0}`, n, n)
	return llmtest.Reply{Resp: llm.Response{Text: text, Model: "rw", Usage: llm.Usage{Total: 60}}}
}

func (e *reviewEnv) pool(claimID string) []questions.Stored {
	e.t.Helper()
	pool, err := projection.QuestionPool(e.t.Context(), workspace.ProjectionDB(e.w), claimID)
	if err != nil {
		e.t.Fatal(err)
	}
	return pool
}

func (e *reviewEnv) removeReason(id string) string {
	e.t.Helper()
	var reason *string
	if err := workspace.ProjectionDB(e.w).QueryRowContext(e.t.Context(), `SELECT remove_reason FROM questions WHERE id = ?`, id).Scan(&reason); err != nil {
		e.t.Fatal(err)
	}
	if reason == nil {
		return ""
	}
	return *reason
}

// failingRewrites makes every rewrite fail until the test replaces it.
func failingRewrites(e *reviewEnv) *llmtest.Fake {
	f := &llmtest.Fake{Func: func(llm.Request) (llm.Response, error) {
		return llm.Response{}, &llm.Error{Kind: llm.KindServer, Message: "fora do ar"}
	}}
	e.llm.rewrite = f
	return f
}

func TestReportSkipsWithoutTouchingTheSchedule(t *testing.T) {
	tests := []struct {
		reason            questions.ReportReason
		clarity, relevant int
	}{
		{questions.ReasonAmbiguous, 1, 0},
		{questions.ReasonGivesAnswerAway, 1, 0},
		{questions.ReasonMissingContext, 1, 0},
		{questions.ReasonIrrelevant, 0, 1},
	}
	for _, tt := range tests {
		t.Run(string(tt.reason), func(t *testing.T) {
			e := newReviewEnv(t, 3, map[string]int{"a.md": 3})
			failingRewrites(e) // the rewrite stays pending; this test is about the skip
			b := e.start()
			reported := b.Items[0]

			got, err := e.w.ReportQuestion(t.Context(), b.ID, 0, tt.reason, "  confuso  ")
			if err != nil {
				t.Fatal(err)
			}
			if !got.IsSkipped(0) || got.IsSkipped(1) || got.Next() != 1 || got.Answered() != 0 || got.Completed {
				t.Errorf("block after the Report: skipped %v next %d answered %d", got.Skipped, got.Next(), got.Answered())
			}
			if card, _ := e.w.ClaimCard(t.Context(), reported.ClaimID); card.Reps != 0 || review.LevelOf(card) != review.LevelNew {
				t.Errorf("a Report changed the schedule: %+v", card)
			}
			// The Claim is still due, and its Question is out of the pool's reach.
			if td := e.today(); td.Due != 3 {
				t.Errorf("today = %+v, want the reported Claim still due", td)
			}
			pool := e.pool(reported.ClaimID)
			if len(pool) != 1 || !pool[0].Reported || pool[0].Removed {
				t.Errorf("pool = %+v, want the Question excluded but not Retired", pool)
			}
			var clarity, relevance int
			if err := workspace.ProjectionDB(e.w).QueryRowContext(t.Context(), `SELECT COALESCE(SUM(clarity), 0), COALESCE(SUM(relevance), 0) FROM question_feedback WHERE question_id = ?`, reported.QuestionID).
				Scan(&clarity, &relevance); err != nil || clarity != tt.clarity || relevance != tt.relevant {
				t.Errorf("evidence = clarity %d relevance %d (%v), want %d and %d", clarity, relevance, err, tt.clarity, tt.relevant)
			}
			if _, err := e.w.Answer(t.Context(), b.ID, 0, "certo"); !errors.Is(err, workspace.ErrReported) {
				t.Errorf("answering a reported position: %v", err)
			}
			if again, err := e.w.ReportQuestion(t.Context(), b.ID, 0, tt.reason, ""); err != nil || again.Resolved() != 1 {
				t.Errorf("reporting twice: %v resolved %d", err, again.Resolved())
			}

			// The rest of the block is answered; the skipped position counts
			// as resolved, so the block completes.
			for i := range got.Items {
				if got.IsSkipped(i) {
					continue
				}
				if _, err := e.w.Answer(t.Context(), b.ID, i, "certo"); err != nil {
					t.Fatal(err)
				}
			}
			done, _ := e.w.Block(t.Context(), b.ID)
			if !done.Completed || done.XP != 20 || done.Answered() != 2 || done.Next() != -1 {
				t.Errorf("completed block = %+v", done.Block)
			}
			// The reported Claim comes back in the next block, with another Question.
			next := e.start()
			if len(next.Items) != 1 || next.Items[0].ClaimID != reported.ClaimID || next.Items[0].QuestionID == reported.QuestionID {
				t.Errorf("next block = %+v, want the reported Claim with a new Question", next.Items)
			}
		})
	}
}

func TestReportValidation(t *testing.T) {
	e := newReviewEnv(t, 2, map[string]int{"a.md": 2})
	failingRewrites(e)
	b := e.start()
	tests := []struct {
		name   string
		pos    int
		reason questions.ReportReason
		want   error
	}{
		{"unknown reason", 0, "boring", workspace.ErrInvalidReport},
		{"position out of the block", 5, questions.ReasonAmbiguous, workspace.ErrUnknownBlock},
		{"negative position", -1, questions.ReasonAmbiguous, workspace.ErrUnknownBlock},
	}
	for _, tt := range tests {
		if _, err := e.w.ReportQuestion(t.Context(), b.ID, tt.pos, tt.reason, ""); !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v", tt.name, err)
		}
	}
	if _, err := e.w.ReportQuestion(t.Context(), "nope", 0, questions.ReasonAmbiguous, ""); !errors.Is(err, workspace.ErrUnknownBlock) {
		t.Errorf("unknown block: %v", err)
	}
}

func TestReportAfterAnsweringKeepsTheVerdictAndQueuesTheRewrite(t *testing.T) {
	e := newReviewEnv(t, 2, map[string]int{"a.md": 2})
	fake := &llmtest.Fake{Replies: []llmtest.Reply{rewriteReply(1)}}
	e.llm.rewrite = fake
	b := e.start()
	c, err := e.w.Answer(t.Context(), b.ID, 0, "errado")
	if err != nil {
		t.Fatal(err)
	}
	old := c.Question
	cardBefore, _ := e.w.ClaimCard(t.Context(), c.Answer.ClaimID)
	todayBefore := e.today()

	got, err := e.w.ReportQuestion(t.Context(), b.ID, 0, questions.ReasonWrongAnswer, "a resposta esperada está errada")
	if err != nil {
		t.Fatal(err)
	}
	if got.Answers[0] == nil || got.IsSkipped(0) || got.Resolved() != 1 || got.Completed {
		t.Errorf("block after the Report: answers %v skipped %v resolved %d", got.Answers, got.IsSkipped(0), got.Resolved())
	}
	if a := got.Answers[0]; a.Verdict != c.Answer.Verdict || a.Effective() != c.Answer.Effective() {
		t.Errorf("answer = %+v, want the verdict kept (%+v)", a, c.Answer)
	}
	if cardAfter, _ := e.w.ClaimCard(t.Context(), c.Answer.ClaimID); cardAfter != cardBefore {
		t.Errorf("card = %+v, want %+v", cardAfter, cardBefore)
	}
	if td := e.today(); td.XPToday != todayBefore.XPToday || td.Due != todayBefore.Due {
		t.Errorf("today = %+v, want %+v", td, todayBefore)
	}
	waitFor(t, "the rewrite", func() bool { return len(e.pool(old.ClaimID)) == 2 })
	if e.removeReason(old.ID) != questions.RemovedReplaced {
		t.Errorf("old Question remove reason = %q", e.removeReason(old.ID))
	}
	// The Correctness evidence is kept, but never voids the answer.
	var correctness int
	if err := workspace.ProjectionDB(e.w).QueryRowContext(t.Context(), `SELECT COALESCE(SUM(correctness), 0) FROM question_feedback WHERE question_id = ?`, old.ID).Scan(&correctness); err != nil || correctness != 1 {
		t.Errorf("correctness evidence = %d (%v), want 1", correctness, err)
	}
	if got.Answers[0].Voided {
		t.Error("the Report voided the answer")
	}
	calls := fake.Calls()
	if len(calls) != 1 || !strings.Contains(calls[0].User, "<reason>wrong_answer</reason>") {
		t.Fatalf("rewrite calls = %v", calls)
	}
	// The block goes on: the other Question is still answerable.
	if _, err := e.w.Answer(t.Context(), b.ID, 1, "certo"); err != nil {
		t.Fatal(err)
	}
}

func TestReportAfterAnsweringTwiceRewritesOnce(t *testing.T) {
	e := newReviewEnv(t, 1, map[string]int{"a.md": 1})
	fake := &llmtest.Fake{Replies: []llmtest.Reply{rewriteReply(1), rewriteReply(2)}}
	e.llm.rewrite = fake
	b := e.start()
	c, err := e.w.Answer(t.Context(), b.ID, 0, "certo")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []questions.ReportReason{questions.ReasonAmbiguous, questions.ReasonWrongAnswer} {
		if _, err := e.w.ReportQuestion(t.Context(), b.ID, 0, r, ""); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "the rewrite", func() bool { return len(e.pool(c.Question.ClaimID)) == 2 })
	if _, err := e.w.RewriteReports(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := len(fake.Calls()); n != 1 {
		t.Errorf("rewrite calls = %d, want 1", n)
	}
	if n := len(e.pool(c.Question.ClaimID)); n != 2 {
		t.Errorf("pool = %d Questions, want 2", n)
	}
}

func TestReportingEveryQuestionCompletesTheBlockWithoutXP(t *testing.T) {
	e := newReviewEnv(t, 2, map[string]int{"a.md": 2})
	failingRewrites(e)
	b := e.start()
	for i := range b.Items {
		var err error
		if b, err = e.w.ReportQuestion(t.Context(), b.ID, i, questions.ReasonIrrelevant, ""); err != nil {
			t.Fatal(err)
		}
	}
	if !b.Completed || b.XP != 0 || b.Next() != -1 {
		t.Errorf("block = %+v", b.Block)
	}
	if td := e.today(); td.Due != 2 || td.XPToday != 0 || td.Open != nil {
		t.Errorf("today = %+v", td)
	}
}

func TestReportRewritesTheQuestion(t *testing.T) {
	e := newReviewEnv(t, 1, map[string]int{"a.md": 1})
	fake := &llmtest.Fake{Replies: []llmtest.Reply{rewriteReply(1)}}
	e.llm.rewrite = fake
	b := e.start()
	old := b.Items[0]

	if _, err := e.w.ReportQuestion(t.Context(), b.ID, 0, questions.ReasonGivesAnswerAway, "a pergunta já traz a resposta"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the rewrite", func() bool { return len(e.pool(old.ClaimID)) == 2 })

	pool := e.pool(old.ClaimID)
	if !pool[0].Removed || pool[0].Reported || pool[0].ID != old.QuestionID {
		t.Errorf("old Question = %+v, want Retired", pool[0])
	}
	if got := e.removeReason(old.QuestionID); got != questions.RemovedReplaced {
		t.Errorf("retire reason = %q", got)
	}
	nq := pool[1]
	if nq.Replaces != old.QuestionID || nq.Excluded() || nq.Prompt != "Pergunta reescrita 1" || nq.Format != questions.FormatOpen || nq.Tier != b.Questions[0].Tier ||
		nq.PromptVersion != questions.RewritePromptVersion || nq.Model != "rw" || nq.Usage.Total != 60 {
		t.Errorf("new Question = %+v", nq)
	}
	calls := fake.Calls()
	if len(calls) != 1 {
		t.Fatalf("rewrite calls = %d", len(calls))
	}
	for _, want := range []string{b.Claims[0].Text, b.Questions[0].Prompt, "<reason>gives_answer_away</reason>", "<comment>a pergunta já traz a resposta</comment>"} {
		if !strings.Contains(calls[0].User, want) {
			t.Errorf("the rewrite request lacks %q:\n%s", want, calls[0].User)
		}
	}

	// The Claim is still due, and its next Question is the rewritten one,
	// with no new generation.
	_, generated, _ := e.llm.counts()
	next := e.start()
	if next.Items[0].QuestionID != nq.ID {
		t.Errorf("next block asks %s, want the rewritten %s", next.Items[0].QuestionID, nq.ID)
	}
	if _, after, _ := e.llm.counts(); after != generated {
		t.Error("a Question was generated although the rewrite was in the pool")
	}
	if c, err := e.w.Answer(t.Context(), next.ID, 0, "certo"); err != nil || c.Question.ID != nq.ID {
		t.Fatalf("answer = %+v, %v", c.Question, err)
	}
}

func TestFailedRewriteKeepsTheQuestionExcludedAndRetries(t *testing.T) {
	tests := []struct {
		name string
		fail llmtest.Reply
	}{
		{"server error", llmtest.Reply{Err: &llm.Error{Kind: llm.KindServer, Message: "fora do ar"}}},
		{"network", llmtest.Reply{Err: &llm.Error{Kind: llm.KindNetwork, Message: "sem rede"}}},
		{"not JSON", llmtest.Reply{Resp: llm.Response{Text: "não sei"}}},
		{"unusable", llmtest.Reply{Resp: llm.Response{Text: `{"prompt":"","answer":"","options":[],"correct_index":0}`}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newReviewEnv(t, 1, map[string]int{"a.md": 1})
			fake := &llmtest.Fake{Replies: []llmtest.Reply{tt.fail, rewriteReply(1)}}
			e.llm.rewrite = fake
			b := e.start()
			old := b.Items[0]

			if _, err := e.w.ReportQuestion(t.Context(), b.ID, 0, questions.ReasonAmbiguous, ""); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "the failed attempt", func() bool { return len(fake.Calls()) == 1 })
			// Let the background run end, then look at the state.
			if n, err := e.w.RewriteReports(t.Context()); n != 1 || err != nil {
				// The retry above may have been the background's own
				// second pass; either way exactly one rewrite lands.
				t.Logf("manual run: %d %v", n, err)
			}
			pool := e.pool(old.ClaimID)
			if len(pool) != 2 || !pool[0].Removed || pool[1].Replaces != old.QuestionID {
				t.Fatalf("after the retry the pool = %+v", pool)
			}
			if got := len(fake.Calls()); got != 2 {
				t.Errorf("rewrite calls = %d, want the failure and one retry", got)
			}
		})
	}
}

func TestFailedRewriteLeavesTheQuestionPending(t *testing.T) {
	e := newReviewEnv(t, 1, map[string]int{"a.md": 1})
	var healthy atomic.Bool
	fake := &llmtest.Fake{Func: func(llm.Request) (llm.Response, error) {
		if !healthy.Load() {
			return llm.Response{}, &llm.Error{Kind: llm.KindServer, Message: "fora do ar"}
		}
		return rewriteReply(2).Resp, nil
	}}
	e.llm.rewrite = fake
	b := e.start()
	old := b.Items[0]
	if _, err := e.w.ReportQuestion(t.Context(), b.ID, 0, questions.ReasonMissingContext, "falta contexto"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the failed attempt", func() bool { return len(fake.Calls()) >= 1 })

	n, err := e.w.RewriteReports(t.Context())
	if n != 0 || llm.KindOf(err) != llm.KindServer {
		t.Fatalf("run = %d, %v; want the failure reported", n, err)
	}
	pool := e.pool(old.ClaimID)
	if len(pool) != 1 || !pool[0].Reported || pool[0].Removed {
		t.Errorf("pool = %+v, want the Question excluded, not Retired, not purged", pool)
	}
	// While it waits, the Claim gets a fresh Question, never the reported one.
	next := e.start()
	if next.Items[0].QuestionID == old.QuestionID {
		t.Error("the reported Question was asked again")
	}

	// The next run succeeds.
	healthy.Store(true)
	if n, err := e.w.RewriteReports(t.Context()); n != 1 || err != nil {
		t.Fatalf("retry = %d, %v", n, err)
	}
	if got := e.removeReason(old.QuestionID); got != questions.RemovedReplaced {
		t.Errorf("retire reason = %q", got)
	}
	calls := len(fake.Calls())
	if n, err := e.w.RewriteReports(t.Context()); n != 0 || err != nil || len(fake.Calls()) != calls {
		t.Errorf("idle run = %d, %v, %d calls (had %d)", n, err, len(fake.Calls()), calls)
	}
}

func TestTwoReportsOnOneQuestionRewriteItOnce(t *testing.T) {
	e := newReviewEnv(t, 2, map[string]int{"a.md": 2})
	fake := &llmtest.Fake{Replies: []llmtest.Reply{rewriteReply(1), rewriteReply(2)}}
	e.llm.rewrite = fake
	b := e.start()

	// The same position reported twice, and the job kicked again by hand.
	for range 2 {
		if _, err := e.w.ReportQuestion(t.Context(), b.ID, 0, questions.ReasonAmbiguous, "confuso"); err != nil {
			t.Fatal(err)
		}
	}
	e.w.RetryRewrites()
	waitFor(t, "the rewrite", func() bool { return len(e.pool(b.Items[0].ClaimID)) == 2 })
	for range 3 {
		if _, err := e.w.RewriteReports(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(fake.Calls()); got != 1 {
		t.Errorf("rewrite calls = %d, want 1", got)
	}
	if got := len(e.pool(b.Items[0].ClaimID)); got != 2 {
		t.Errorf("pool = %d Questions, want the old and one new", got)
	}
}

// foreignBlockCompleted writes a block_completed into another device's log,
// as if a sync brought it, and reopens the workspace (which reads it).
func (e *reviewEnv) foreignBlockCompleted(b workspace.ReviewBlock, xp int) {
	e.t.Helper()
	dir := filepath.Join(eventlog.EventsDir(e.root), otherDevice)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		e.t.Fatal(err)
	}
	path := filepath.Join(dir, "2026-11.jsonl")
	old, _ := os.ReadFile(path)
	seq := strings.Count(string(old), "\n") + 1
	data, _ := json.Marshal(review.BlockCompleted{BlockID: b.ID, Day: string(b.Day), XP: xp})
	line, _ := json.Marshal(eventlog.Event{
		ID: fmt.Sprintf("0194b3a0-0000-7000-8000-%012d", 500+seq), Device: otherDevice, Seq: uint64(seq),
		At: e.clock.Now().Add(time.Minute), Type: review.BlockCompletedKind.Type(), V: 1, Data: data,
	})
	if err := os.WriteFile(path, append(old, append(line, '\n')...), 0o600); err != nil {
		e.t.Fatal(err)
	}
	e.reopen()
}

func TestABlockOfOnlyReportsEarnsNothing(t *testing.T) {
	tests := []struct {
		name       string
		answered   []int // positions answered; the others are reported
		foreign    bool  // another device also completes the block, claiming XP
		wantStreak int
		wantXP     int
		wantBlocks int
		wantDone   bool // the Daily Review Daily Mission
	}{
		{"all reported", nil, false, 0, 0, 0, false},
		{"all reported, another device completes it too", nil, true, 0, 0, 0, false},
		{"one answered, the rest reported", []int{0}, false, 1, 20, 1, false},
		{"one answered, the rest reported, another device completes it too", []int{1}, true, 1, 20, 1, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newReviewEnv(t, 2, map[string]int{"a.md": 2})
			failingRewrites(e)
			e.missions() // draw the day's missions
			b := e.start()
			for _, i := range tt.answered {
				if _, err := e.w.Answer(t.Context(), b.ID, i, "certo"); err != nil {
					t.Fatal(err)
				}
			}
			for i := range b.Items {
				if slices.Contains(tt.answered, i) {
					continue
				}
				var err error
				if b, err = e.w.ReportQuestion(t.Context(), b.ID, i, questions.ReasonIrrelevant, ""); err != nil {
					t.Fatal(err)
				}
			}
			if tt.foreign {
				e.foreignBlockCompleted(b, 20)
			}
			check := func(when string) {
				t.Helper()
				got, err := e.w.Block(t.Context(), b.ID)
				if err != nil {
					t.Fatal(err)
				}
				if !got.Completed || got.XP != tt.wantXP {
					t.Errorf("%s: block = %+v, want closed with %d XP", when, got.Block, tt.wantXP)
				}
				td := e.today()
				if td.Streak.Days != tt.wantStreak || td.BlocksToday != tt.wantBlocks || td.XPToday != tt.wantXP || td.Open != nil {
					t.Errorf("%s: today = streak %+v, %d blocks, %d XP, open %v", when, td.Streak, td.BlocksToday, td.XPToday, td.Open)
				}
				if done := e.missions().Missions[0].Done; done != tt.wantDone {
					t.Errorf("%s: Daily Review mission done = %v", when, done)
				}
			}
			check("live")
			e.reopen()
			check("after a rebuild")
			// The user can move on: the reported Claims come back in a later block.
			if next := e.start(); len(next.Items) == 0 {
				t.Error("no later block for the remaining due Claims")
			}
		})
	}
}
