package projection_test

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/cache"
	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/noteedit"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// stepClock is a clock the test moves; each reading advances a second so
// events stay ordered.
type stepClock struct{ t time.Time }

func (c *stepClock) Now() time.Time { c.t = c.t.Add(time.Second); return c.t }

type reviewHarness struct {
	t     *testing.T
	lib   string
	clock *stepClock
	log   *eventlog.Log
	cache *cache.Cache
}

// allProjectors are the cache tables of a real workspace, so every
// incremental == full rebuild check covers each projector, and their
// interplay, exactly as the app runs them.
func allProjectors() []cache.Projector { return workspace.Projectors() }

func newReviewHarness(t *testing.T) *reviewHarness {
	t.Helper()
	h := &reviewHarness{t: t, lib: t.TempDir(), clock: &stepClock{t: time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)}}
	log, err := eventlog.Open(eventlog.Config{Library: h.lib, ConfigDir: t.TempDir(), Clock: h.clock})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = log.Close() })
	h.log = log
	h.cache = h.openCache()
	return h
}

func (h *reviewHarness) openCache() *cache.Cache {
	h.t.Helper()
	c, _, err := cache.Open(h.t.Context(), cache.Config{BaseDir: h.t.TempDir(), Library: h.lib, LibraryID: h.log.LibraryID(), Source: h.log, Projectors: allProjectors()})
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { _ = c.Close() })
	return c
}

func put[T any](h *reviewHarness, k eventlog.Kind[T], payload T) string {
	h.t.Helper()
	d, err := k.Draft(payload)
	if err != nil {
		h.t.Fatal(err)
	}
	e, err := h.log.Append(d)
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.cache.CatchUp(context.Background()); err != nil {
		h.t.Fatal(err)
	}
	return e.ID
}

func (h *reviewHarness) db() *sql.DB { return h.cache.DB() }

// reviewTables are the Review and Note Edits tables; with the Claim tables
// (continuityDump) and challengeTables they are every table a workspace
// projects, which TestHarnessDumpsEveryProjectedTable keeps true.
var reviewTables = []string{"questions", "question_feedback", "review_blocks", "review_block_items", "review_answers", "review_cards", "review_rechecks", "review_note_age", "question_reports", "question_disputes", "question_cloze_distractors", "note_edits", "note_history", "focus_current"}

// dump renders every review, Note Edit and Challenge table, so two caches
// can be compared.
func dump(t *testing.T, db *sql.DB) string {
	t.Helper()
	var sb strings.Builder
	for _, table := range slices.Concat(reviewTables, challengeTables, linkTables, rereadTables, doubtTables, chatTables, translationTables) {
		fmt.Fprintf(&sb, "## %s\n", table)
		dumpTable(t, db, table, &sb)
	}
	return sb.String()
}

func dumpTable(t *testing.T, db *sql.DB, table string, sb *strings.Builder) {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), "SELECT * FROM "+table+" ORDER BY 1, 2")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	cols, _ := rows.Columns()
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(sb, vals...)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func (h *reviewHarness) checkRebuild(step string) {
	h.t.Helper()
	fresh := h.openCache()
	if got, want := continuityDump(h.t, h.db()), continuityDump(h.t, fresh.DB()); got != want {
		h.t.Fatalf("after %s, incremental != full rebuild:\n--- incremental\n%s\n--- rebuild\n%s", step, got, want)
	}
}

func rclaim(id, path string) claims.Claim {
	return claims.Claim{ID: id, NotePath: path, NoteHash: "h", Text: "text " + id, Quote: "quote " + id, StartLine: 2, EndLine: 3, PromptVersion: 2}
}

func open(id, claimID string) questions.Question {
	return questions.Question{ID: id, ClaimID: claimID, Format: questions.FormatOpen, Tier: questions.TierDefinition, Prompt: "Q " + id, Answer: "A " + id, PromptVersion: 1}
}

// setup records two Notes, three Claims and an open Question for each.
func setup(h *reviewHarness) {
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("b.md", "h")}})
	put(h, library.ScanAppliedKind, library.ScanApplied{Notes: []library.NoteFacts{facts("a.md", "h"), facts("b.md", "h")}})
	for _, c := range []claims.Claim{rclaim("a1", "a.md"), rclaim("b1", "b.md"), rclaim("b2", "b.md")} {
		put(h, claims.ExtractedKind, c)
		put(h, questions.GeneratedKind, open("q-"+c.ID, c.ID))
	}
}

func TestReviewProjectionIncrementalEqualsRebuild(t *testing.T) {
	h := newReviewHarness(t)
	setup(h)
	h.checkRebuild("setup")

	block := put(h, review.BlockStartedKind, review.BlockStarted{Day: "2026-11-02", Items: []review.BlockItem{
		{ClaimID: "b1", QuestionID: "q-b1", Kind: review.KindNew},
		{ClaimID: "b2", QuestionID: "q-b2", Kind: review.KindNew},
	}})
	a1 := put(h, review.AnsweredKind, review.Answered{BlockID: block, Position: 0, ClaimID: "b1", QuestionID: "q-b1", Kind: review.KindNew, Answer: "x", Verdict: review.Wrong})
	h.checkRebuild("a wrong answer")
	a2 := put(h, review.AnsweredKind, review.Answered{BlockID: block, Position: 1, ClaimID: "b2", QuestionID: "q-b2", Kind: review.KindNew, Answer: "y", Verdict: review.Correct})
	put(h, review.BlockCompletedKind, review.BlockCompleted{BlockID: block, Day: "2026-11-02", XP: 20})
	h.checkRebuild("a completed block")
	put(h, review.DisputedKind, review.Disputed{AnswerID: a1})
	h.checkRebuild("a Dispute")
	fix := proposal(noteedit.KindCorrection, "b.md", "wrong\n", "right\n")
	fix.ClaimID, fix.Comment = "b1", "a nota está errada"
	put(h, noteedit.ProposedKind, fix)
	h.checkRebuild("a correction proposed from the Dispute")
	put(h, questions.FeedbackKind, questions.Feedback{QuestionID: "q-b2", AnswerID: a2, BlockID: block, Correctness: 1, Clarity: 4})
	h.checkRebuild("low Correctness")
	put(h, noteedit.AppliedKind, noteedit.ApplyEdits([]byte("wrong\n"), []noteedit.Edit{fix}).Applied[0])
	h.checkRebuild("an approved correction")
	put(h, review.RecheckFlaggedKind, review.RecheckFlagged{ClaimID: "b1", QuestionID: "q-b1", Source: "challenge"})
	next := put(h, review.BlockStartedKind, review.BlockStarted{Day: "2026-11-02", Items: []review.BlockItem{{ClaimID: "b1", QuestionID: "q-b1", Kind: review.KindRecheck, Recheck: true}}})
	put(h, review.AnsweredKind, review.Answered{BlockID: next, Position: 0, ClaimID: "b1", QuestionID: "q-b1", Kind: review.KindRecheck, Verdict: review.Wrong})
	h.checkRebuild("a confirmed Recheck")
	put(h, library.ScanAppliedKind, library.ScanApplied{
		Notes:   []library.NoteFacts{facts("a.md", "h"), facts("c.md", "h")},
		Renamed: []library.Rename{{From: "b.md", To: "c.md"}},
	})
	h.checkRebuild("a rename")
}

func TestDisputeAndVoidReplayTheCard(t *testing.T) {
	h := newReviewHarness(t)
	setup(h)
	ctx := t.Context()
	b1 := put(h, review.BlockStartedKind, review.BlockStarted{Day: "2026-11-02", Items: []review.BlockItem{{ClaimID: "a1", QuestionID: "q-a1", Kind: review.KindNew}}})
	first := put(h, review.AnsweredKind, review.Answered{BlockID: b1, ClaimID: "a1", QuestionID: "q-a1", Kind: review.KindNew, Verdict: review.Correct})
	h.clock.t = h.clock.t.AddDate(0, 0, 3)
	b2 := put(h, review.BlockStartedKind, review.BlockStarted{Day: "2026-11-05", Items: []review.BlockItem{{ClaimID: "a1", QuestionID: "q-a1", Kind: review.KindDue}}})
	wrong := put(h, review.AnsweredKind, review.Answered{BlockID: b2, ClaimID: "a1", QuestionID: "q-a1", Kind: review.KindDue, Verdict: review.Wrong})

	answers := func() []review.Answer {
		h, err := projection.ClaimHistories(ctx, h.db())
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range h {
			if c.ClaimID == "a1" {
				return c.Answers
			}
		}
		return nil
	}
	card := func() review.Card {
		c, err := projection.CardOf(ctx, h.db(), "a1")
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	before := card()
	if before.Lapses != 1 {
		t.Fatalf("before the Dispute: %+v", before)
	}

	put(h, review.DisputedKind, review.Disputed{AnswerID: wrong})
	hist := answers()
	if len(hist) != 2 || !hist[1].Disputed {
		t.Fatalf("history = %+v", hist)
	}
	asCorrect := []review.Answer{hist[0], hist[1]}
	asCorrect[1].Disputed, asCorrect[1].Verdict = false, review.Correct
	if got, want := card(), review.Replay(asCorrect); !sameCard(got, want) || got.Lapses != 0 {
		t.Errorf("after the Dispute card = %+v\nwant replay with a correct answer %+v", got, want)
	}
	q, _, _ := projection.QuestionByID(ctx, h.db(), "q-a1")
	if q.Disputes != 1 || q.Uses != 2 {
		t.Errorf("question = %+v", q)
	}
	// Disputing twice, or disputing a correct answer, changes nothing.
	put(h, review.DisputedKind, review.Disputed{AnswerID: wrong})
	put(h, review.DisputedKind, review.Disputed{AnswerID: first})
	if q, _, _ := projection.QuestionByID(ctx, h.db(), "q-a1"); q.Disputes != 1 {
		t.Errorf("disputes = %d", q.Disputes)
	}

	// Low Correctness after the second block voids its answer and removes
	// the Question.
	put(h, questions.FeedbackKind, questions.Feedback{QuestionID: "q-a1", BlockID: b2, Correctness: 2})
	if got, want := card(), review.Replay(hist[:1]); !sameCard(got, want) {
		t.Errorf("after voiding card = %+v\nwant the replay without it %+v", got, want)
	}
	if a, _, _ := projection.AnswerByID(ctx, h.db(), wrong); !a.Voided {
		t.Error("answer not voided")
	}
	if a, _, _ := projection.AnswerByID(ctx, h.db(), first); a.Voided {
		t.Error("only the answer of the rated block is voided")
	}
	pool, _ := projection.QuestionPool(ctx, h.db(), "a1")
	if len(pool) != 1 || !pool[0].Removed {
		t.Errorf("pool = %+v", pool)
	}
	if _, ok := questions.Select(pool, questions.Want{Format: questions.FormatOpen, Tier: questions.TierDefinition}); ok {
		t.Error("a removed Question is still selected")
	}
}

// sameCard compares cards ignoring time zones.
func sameCard(a, b review.Card) bool {
	return a.Due.Equal(b.Due) && a.LastReview.Equal(b.LastReview) && a.Stability == b.Stability && a.Difficulty == b.Difficulty &&
		a.State == b.State && a.Reps == b.Reps && a.Lapses == b.Lapses && a.ScheduledDays == b.ScheduledDays
}

func TestReviewQueries(t *testing.T) {
	h := newReviewHarness(t)
	setup(h)
	ctx := t.Context()
	db := h.db()

	q, err := projection.ReviewQueue(ctx, db)
	// b.md was seen first, so its Claims come first.
	if err != nil || !slices.Equal(q, []string{"b1", "b2", "a1"}) {
		t.Fatalf("queue = %v, %v", q, err)
	}
	if _, ok, _ := projection.OpenBlock(ctx, db, "2026-11-02"); ok {
		t.Error("no block yet")
	}

	block := put(h, review.BlockStartedKind, review.BlockStarted{Day: "2026-11-02", Items: []review.BlockItem{
		{ClaimID: "b1", QuestionID: "q-b1", Kind: review.KindNew},
		{ClaimID: "a1", QuestionID: "q-a1", Kind: review.KindNew},
	}})
	b, ok, err := projection.OpenBlock(ctx, db, "2026-11-02")
	if err != nil || !ok || b.ID != block || len(b.Items) != 2 || b.Next() != 0 || b.Answered() != 0 {
		t.Fatalf("open block = %+v %v %v", b, ok, err)
	}
	ans := put(h, review.AnsweredKind, review.Answered{BlockID: block, Position: 1, ClaimID: "a1", QuestionID: "q-a1", Kind: review.KindNew, Answer: "resp", Verdict: review.Partial, Explanation: "falta"})
	// A second answer to the same position is ignored.
	put(h, review.AnsweredKind, review.Answered{BlockID: block, Position: 1, ClaimID: "a1", QuestionID: "q-a1", Kind: review.KindNew, Verdict: review.Correct})
	b, _, _ = projection.BlockByID(ctx, db, block)
	if b.Next() != 0 || b.Answered() != 1 || b.Answers[1].ID != ans || b.Answers[1].Verdict != review.Partial || b.Answers[1].Explanation != "falta" {
		t.Errorf("block = %+v / %+v", b, b.Answers[1])
	}
	if n, _ := projection.IntroducedOn(ctx, db, "2026-11-02"); n != 1 {
		t.Errorf("introduced = %d", n)
	}
	if q, _ := projection.ReviewQueue(ctx, db); !slices.Equal(q, []string{"b1", "b2"}) {
		t.Errorf("queue after answering a1 = %v", q)
	}
	cards, _ := projection.ReviewCards(ctx, db)
	if len(cards) != 1 || cards[0].ClaimID != "a1" || cards[0].Card.Reps != 1 {
		t.Errorf("cards = %+v", cards)
	}
	if last, _ := projection.LastQuestion(ctx, db, "a1"); last != "q-a1" {
		t.Errorf("last question = %q", last)
	}

	put(h, review.AnsweredKind, review.Answered{BlockID: block, Position: 0, ClaimID: "b1", QuestionID: "q-b1", Kind: review.KindNew, Verdict: review.Correct})
	put(h, review.BlockCompletedKind, review.BlockCompleted{BlockID: block, Day: "2026-11-02", XP: 20})
	if _, ok, _ := projection.OpenBlock(ctx, db, "2026-11-02"); ok {
		t.Error("a completed block is not open")
	}
	totals, _ := projection.TotalsOn(ctx, db, "2026-11-02")
	xp, _ := projection.TotalXP(ctx, db)
	days, first, _ := projection.CompletedDays(ctx, db)
	if totals != (projection.DayTotals{BlocksCompleted: 1, XP: 20, Answered: 2}) || xp != 20 || !days["2026-11-02"] || first != "2026-11-02" {
		t.Errorf("totals = %+v, xp = %d, days = %v, first = %s", totals, xp, days, first)
	}

	put(h, review.RecheckFlaggedKind, review.RecheckFlagged{ClaimID: "a1", QuestionID: "q-a1"})
	put(h, review.RecheckFlaggedKind, review.RecheckFlagged{ClaimID: "a1"})
	if r, _ := projection.OpenRechecks(ctx, db); len(r) != 1 || r[0] != (projection.Recheck{ClaimID: "a1", QuestionID: "q-a1"}) {
		t.Errorf("rechecks = %+v", r)
	}
	next := put(h, review.BlockStartedKind, review.BlockStarted{Day: "2026-11-02", Items: []review.BlockItem{{ClaimID: "a1", QuestionID: "q-a1", Kind: review.KindRecheck, Recheck: true}}})
	put(h, review.AnsweredKind, review.Answered{BlockID: next, ClaimID: "a1", QuestionID: "q-a1", Kind: review.KindRecheck, Verdict: review.Correct})
	if r, _ := projection.OpenRechecks(ctx, db); len(r) != 0 {
		t.Errorf("an answer clears the Rechecks: %+v", r)
	}
	hist, _ := projection.ClaimHistories(ctx, db)
	if len(hist) != 3 || len(hist[0].Answers) != 2 || len(hist[0].Rechecks) != 2 || hist[0].Rechecks[0].Until.IsZero() {
		t.Errorf("histories = %+v", hist)
	}

	put(h, claims.RetiredKind, claims.Retired{ClaimID: "a1", Reason: claims.ReasonNoteRemoved})
	if cards, _ := projection.ReviewCards(ctx, db); len(cards) != 1 || cards[0].ClaimID != "b1" {
		t.Errorf("a retired Claim leaves review: %+v", cards)
	}
	if c, ok, _ := projection.ClaimByID(ctx, db, "a1"); !ok || c.Quote != "quote a1" || c.StartLine != 2 {
		t.Errorf("a retired Claim can still be read: %+v", c)
	}
}

func TestAnswerToAnUnknownBlockIsSkipped(t *testing.T) {
	h := newReviewHarness(t)
	setup(h)
	d, _ := review.AnsweredKind.Draft(review.Answered{BlockID: "nope", ClaimID: "a1"})
	if _, err := h.log.Append(d); err != nil {
		t.Fatal(err)
	}
	r, err := h.cache.CatchUp(t.Context())
	if err != nil || len(r.Skipped) != 1 {
		t.Errorf("report = %+v, %v", r, err)
	}
}
