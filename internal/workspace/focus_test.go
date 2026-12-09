package workspace_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/focus"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/review"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// focusEnv is a review environment over three Notes of different Topics:
// go/a.md (3 Claims, Topic go), db/b.md (3, db) and c.md (4, misc).
func focusEnv(t *testing.T, perDay int) *reviewEnv {
	t.Helper()
	e := newReviewEnv(t, perDay, nil)
	for path, note := range map[string]struct {
		tag string
		n   int
	}{"go/a.md": {"go", 3}, "db/b.md": {"db", 3}, "c.md": {"misc", 4}} {
		var sb strings.Builder
		fmt.Fprintf(&sb, "---\ntags: [%s]\n---\n# %s\n\n", note.tag, path)
		for i := range note.n {
			fmt.Fprintf(&sb, "O fato %d da nota %s é %s.\n", i+1, path, factAdjectives[i%len(factAdjectives)])
		}
		writeNote(t, e.root, path, sb.String())
	}
	if err := e.w.ApplyScan(t.Context(), scan(t, e.root, library.Snapshot{})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "extraction", allDone(t, e.w))
	return e
}

func (e *reviewEnv) setFocus(f focus.Focus) {
	e.t.Helper()
	if err := e.w.SetFocus(e.t.Context(), f); err != nil {
		e.t.Fatal(err)
	}
}

func (e *reviewEnv) focusCounts() workspace.FocusCounts {
	e.t.Helper()
	c, err := e.w.FocusCounts(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	return c
}

func (e *reviewEnv) session(sel focus.Focus, size int) workspace.ReviewBlock {
	e.t.Helper()
	b, err := e.w.StartFocusSession(e.t.Context(), sel, size)
	if err != nil {
		e.t.Fatal(err)
	}
	return b
}

// notesOf returns the Note paths of a block's Claims.
func notesOf(b workspace.ReviewBlock) []string {
	var out []string
	for _, c := range b.Claims {
		out = append(out, c.NotePath)
	}
	return out
}

// allDueNextDay answers a first block of every Claim wrong, so all are due
// on the next day.
func (e *reviewEnv) allDueNextDay() {
	e.t.Helper()
	e.answerAll(e.start(), func(int) string { return "errado" })
	e.nextDay()
}

func TestFocusFiltersTheDailyReview(t *testing.T) {
	e := focusEnv(t, 10)
	e.allDueNextDay()
	if td := e.today(); td.Due != 10 {
		t.Fatalf("without a Focus %d are due, want 10", td.Due)
	}
	for _, tc := range []struct {
		name         string
		f            focus.Focus
		due, outside int
	}{
		{"a Topic", focus.Focus{Topics: []string{"go"}}, 3, 7},
		{"a Note", focus.Focus{Notes: []string{"c.md"}}, 4, 6},
		{"a Topic and a Note", focus.Focus{Topics: []string{"go"}, Notes: []string{"c.md"}}, 7, 3},
		{"two Topics", focus.Focus{Topics: []string{"go", "db"}}, 6, 4},
		{"a Topic nobody has", focus.Focus{Topics: []string{"nada"}}, 0, 10},
		{"an unknown Note", focus.Focus{Notes: []string{"x.md"}}, 0, 10},
		{"cleared: an empty Focus", focus.Focus{}, 10, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e.setFocus(tc.f)
			c := e.focusCounts()
			if c.Due != tc.due || c.Outside != tc.outside || c.New != 0 {
				t.Errorf("counts = %+v, want %d due and %d outside", c, tc.due, tc.outside)
			}
			if td := e.today(); td.Due != tc.due {
				t.Errorf("the Daily Review has %d due, want %d", td.Due, tc.due)
			}
			if got, err := e.w.Focus(t.Context()); err != nil || !got.Equal(tc.f) {
				t.Errorf("Focus = %+v, %v", got, err)
			}
		})
	}
}

func TestTheDailyReviewAsksOnlyTheFocusAndTheRestStaysDue(t *testing.T) {
	e := focusEnv(t, 10)
	e.allDueNextDay()
	e.setFocus(focus.Focus{Topics: []string{"go"}})
	b := e.start()
	if len(b.Items) != 3 || slices.ContainsFunc(notesOf(b), func(p string) bool { return p != "go/a.md" }) {
		t.Fatalf("the block asks %v", notesOf(b))
	}
	var outside []string
	for _, p := range []string{"db/b.md", "c.md"} {
		cs, _ := e.w.NoteClaims(t.Context(), p)
		for _, c := range cs {
			card, _ := e.w.ClaimCard(t.Context(), c.ID)
			outside = append(outside, fmt.Sprint(card.Reps, card.Due.Unix()))
		}
	}
	e.answerAll(b, allCorrect)
	if td := e.today(); td.Due != 0 || !td.Streak.Today {
		t.Errorf("after the focused block: %+v", td)
	}
	// The items outside the Focus were not touched, and are due again as
	// soon as the Focus is cleared.
	var after []string
	for _, p := range []string{"db/b.md", "c.md"} {
		cs, _ := e.w.NoteClaims(t.Context(), p)
		for _, c := range cs {
			card, _ := e.w.ClaimCard(t.Context(), c.ID)
			after = append(after, fmt.Sprint(card.Reps, card.Due.Unix()))
		}
	}
	if !slices.Equal(outside, after) {
		t.Errorf("cards outside the Focus changed: %v -> %v", outside, after)
	}
	if c := e.focusCounts(); c.Due != 0 || c.Outside != 7 {
		t.Errorf("counts = %+v", c)
	}
	e.setFocus(focus.Focus{})
	if td := e.today(); td.Due != 7 {
		t.Errorf("after clearing the Focus %d are due, want 7", td.Due)
	}
}

func TestTheNewClaimsLimitAppliesWithinTheFocus(t *testing.T) {
	e := focusEnv(t, 2)
	e.setFocus(focus.Focus{Topics: []string{"db"}})
	td := e.today()
	if td.Due != 2 || td.New != 2 || td.Queue != 1 {
		t.Fatalf("today = %+v, want the intake of 2 from the 3 Claims in the Focus", td)
	}
	if c := e.focusCounts(); c.Due != 0 || c.New != 2 || c.Outside != 2 {
		t.Errorf("counts = %+v", c)
	}
	if b := e.start(); len(b.Items) != 2 || slices.ContainsFunc(notesOf(b), func(p string) bool { return p != "db/b.md" }) {
		t.Errorf("the block asks %v", notesOf(b))
	}
}

func TestSetFocusIsIdempotentAndNormalized(t *testing.T) {
	e := focusEnv(t, 5)
	e.setFocus(focus.Focus{Topics: []string{" go ", "db", "go"}, Notes: []string{""}})
	got, _ := e.w.Focus(t.Context())
	if !slices.Equal(got.Topics, []string{"db", "go"}) || len(got.Notes) != 0 {
		t.Errorf("Focus = %+v", got)
	}
	e.setFocus(focus.Focus{Topics: []string{"go", "db"}})
	e.setFocus(focus.Focus{})
	e.setFocus(focus.Focus{})
	if got, _ := e.w.Focus(t.Context()); !got.Empty() {
		t.Errorf("cleared Focus = %+v", got)
	}
}

// foreignFocus writes a focus.set into another device's log at time at, as a
// sync would bring it, and reopens the workspace so it is read.
func (e *reviewEnv) foreignFocus(at time.Time, f focus.Focus, seq int) {
	e.t.Helper()
	dir := filepath.Join(eventlog.EventsDir(e.root), otherDevice)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		e.t.Fatal(err)
	}
	path := filepath.Join(dir, "2026-11.jsonl")
	old, _ := os.ReadFile(path)
	data, _ := json.Marshal(focus.Set{Focus: f})
	line, _ := json.Marshal(eventlog.Event{
		ID: fmt.Sprintf("0194b3a0-0000-7000-8000-0000000f%04d", seq), Device: otherDevice, Seq: uint64(seq),
		At: at, Type: focus.SetKind.Type(), V: 1, Data: data,
	})
	if err := os.WriteFile(path, append(old, append(line, '\n')...), 0o600); err != nil {
		e.t.Fatal(err)
	}
	e.reopen()
}

func TestTwoDevicesConvergeOnTheLastFocus(t *testing.T) {
	e := focusEnv(t, 5)
	e.setFocus(focus.Focus{Topics: []string{"go"}}) // this device, at the test clock
	now := e.clock.Now()

	// The other device chose later: its Focus wins here.
	e.foreignFocus(now.Add(time.Hour), focus.Focus{Notes: []string{"c.md"}}, 1)
	if got, _ := e.w.Focus(t.Context()); !got.Equal(focus.Focus{Notes: []string{"c.md"}}) {
		t.Errorf("a later Focus from the other device: %+v", got)
	}
	// One chosen earlier than ours loses, whatever the order it arrives in.
	e.foreignFocus(now.Add(-time.Hour), focus.Focus{Topics: []string{"db"}}, 2)
	if got, _ := e.w.Focus(t.Context()); !got.Equal(focus.Focus{Notes: []string{"c.md"}}) {
		t.Errorf("an earlier Focus from the other device: %+v", got)
	}
	// A later clear from the other device clears it here.
	e.foreignFocus(now.Add(2*time.Hour), focus.Focus{}, 3)
	if got, _ := e.w.Focus(t.Context()); !got.Empty() {
		t.Errorf("a later clear: %+v", got)
	}
	// And a rebuild of the cache from the log agrees.
	if err := os.RemoveAll(e.m.cache); err != nil {
		t.Fatal(err)
	}
	e.reopen()
	if got, _ := e.w.Focus(t.Context()); !got.Empty() {
		t.Errorf("after a rebuild: %+v", got)
	}
}

func TestPreviewAndDrawOrderOfAFocusSession(t *testing.T) {
	e := focusEnv(t, 4)
	// Day 1: a block of 4; answer two right (seen, not due tomorrow) and
	// two wrong (due tomorrow).
	b1 := e.start()
	e.answerAll(b1, func(i int) string { return []string{"certo", "certo", "errado", "errado"}[i] })
	e.nextDay()
	var due, seen []string
	for i, it := range b1.Items {
		if i < 2 {
			seen = append(seen, it.ClaimID)
		} else {
			due = append(due, it.ClaimID)
		}
	}

	all := focus.Focus{}
	p, err := e.w.PreviewFocusSession(t.Context(), all, 20)
	if err != nil {
		t.Fatal(err)
	}
	if p.DueAvailable != 2 || p.SeenAvailable != 2 || p.NewAvailable != 6 || p.DueDrawn != 2 || p.SeenDrawn != 2 || p.NewDrawn != 6 || len(p.Items) != 10 {
		t.Errorf("preview = %+v", p)
	}
	if p, _ := e.w.PreviewFocusSession(t.Context(), all, 10); len(p.Items) != 10 {
		t.Errorf("a session of 10 holds %d", len(p.Items))
	}
	if _, err := e.w.PreviewFocusSession(t.Context(), all, 15); !errors.Is(err, workspace.ErrInvalidSessionSize) {
		t.Errorf("size 15: %v", err)
	}
	if _, err := e.w.StartFocusSession(t.Context(), all, 0); !errors.Is(err, workspace.ErrInvalidSessionSize) {
		t.Errorf("size 0: %v", err)
	}
	if _, err := e.w.StartFocusSession(t.Context(), focus.Focus{Notes: []string{"nada.md"}}, 10); !errors.Is(err, workspace.ErrNothingToStudy) {
		t.Errorf("a selection with nothing: %v", err)
	}

	s := e.session(all, 20)
	if s.Kind != review.BlockFocus || s.Requested != 20 || len(s.Items) != 10 {
		t.Fatalf("session = %+v", s.Block)
	}
	for i, it := range s.Items {
		want := review.KindNew
		switch {
		case i < 2:
			want = review.KindDue
			if !slices.Contains(due, it.ClaimID) {
				t.Errorf("item %d is not a due Claim", i)
			}
		case i < 4:
			want = review.KindSeen
			if !slices.Contains(seen, it.ClaimID) {
				t.Errorf("item %d is not a seen Claim", i)
			}
		}
		if it.Kind != want {
			t.Errorf("item %d kind = %s, want %s", i, it.Kind, want)
		}
	}
	// A selection narrows the draw to its Notes.
	// (The open session is resumed, whatever the new selection.)
	if again := e.session(focus.Focus{Notes: []string{"c.md"}}, 10); again.ID != s.ID {
		t.Error("starting again must resume the open session")
	}
	// The Daily Review has its own block meanwhile.
	if d := e.start(); d.ID == s.ID || d.Kind != review.BlockDaily {
		t.Errorf("the Daily Review block = %+v", d.Block)
	}
}

func TestASelectionNarrowsTheSession(t *testing.T) {
	e := focusEnv(t, 4)
	p, err := e.w.PreviewFocusSession(t.Context(), focus.Focus{Topics: []string{"db"}, Notes: []string{"c.md"}}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if p.NewAvailable != 7 || p.DueAvailable != 0 || p.SeenAvailable != 0 || len(p.Items) != 7 {
		t.Errorf("preview = %+v", p)
	}
	s := e.session(focus.Focus{Topics: []string{"db"}}, 10)
	if len(s.Items) != 3 || slices.ContainsFunc(notesOf(s), func(p string) bool { return p != "db/b.md" }) {
		t.Errorf("session over a Topic = %v", notesOf(s))
	}
}

func TestSessionNewClaimsAreOutsideTheDailyLimit(t *testing.T) {
	e := focusEnv(t, 1)
	s := e.session(focus.Focus{Notes: []string{"c.md"}}, 10)
	if len(s.Items) != 4 {
		t.Fatalf("a session draws %d new Claims, want the 4 of c.md despite a daily limit of 1", len(s.Items))
	}
	e.answerAll(s, allCorrect)
	// The session did not use the day's intake of new Claims.
	if td := e.today(); td.New != 1 {
		t.Errorf("after the session the Daily Review brings %d new Claims, want its 1", td.New)
	}
	if b := e.start(); len(b.Items) != 1 || b.Items[0].Kind != review.KindNew {
		t.Errorf("the Daily Review block = %+v", b.Items)
	}
}

func TestSessionAnswersScheduleLikeTheDailyReview(t *testing.T) {
	e := focusEnv(t, 1)
	daily := e.start()
	dc := e.answerAll(daily, func(int) string { return "meio" })[0]
	want, _ := e.w.ClaimCard(t.Context(), dc.Answer.ClaimID)

	s := e.session(focus.Focus{Notes: []string{"c.md"}}, 10)
	cs := e.answerAll(s, func(int) string { return "meio" })
	var got review.Card
	for _, c := range cs {
		if c.Answer.ClaimID != dc.Answer.ClaimID {
			got, _ = e.w.ClaimCard(t.Context(), c.Answer.ClaimID)
			break
		}
	}
	if got.Reps != 1 || got.State != want.State || !got.Due.Equal(want.Due) || got.Stability != want.Stability || got.Difficulty != want.Difficulty {
		t.Errorf("a Partial in a session gave %+v, in the Daily Review %+v", got, want)
	}
	if cs[0].Answer.Verdict != review.Partial || cs[0].Answer.Explanation == "" {
		t.Errorf("the model did not correct it: %+v", cs[0].Answer)
	}
	// A later Dispute replays the schedule, as in the Daily Review.
	if c, err := e.w.Dispute(t.Context(), cs[0].Answer.ID, "motivo", false); err != nil || !c.Answer.Disputed {
		t.Errorf("dispute: %+v %v", c.Answer, err)
	}
}

func TestSessionWrongAndPartialAnswersAddRereads(t *testing.T) {
	e := focusEnv(t, 1)
	s := e.session(focus.Focus{Notes: []string{"c.md"}}, 10)
	e.answerAll(s, func(i int) string { return []string{"certo", "certo", "certo", "meio"}[i] })
	days, err := e.w.Rereads(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// The Rereads of one Note section merge into one item.
	if len(days) != 1 || len(days[0].Items) != 1 || days[0].Items[0].Verdict != review.Partial {
		t.Errorf("Rereads = %+v, want the one of the Partial answer", days)
	}
	// A Wrong answer adds one too, and a Correct one to the same Claim
	// clears it (as in the Daily Review).
	e2 := focusEnv(t, 1)
	s2 := e2.session(focus.Focus{Notes: []string{"c.md"}}, 10)
	e2.answerAll(s2, func(int) string { return "errado" })
	if days, _ := e2.w.Rereads(t.Context()); len(days) != 1 || days[0].Items[0].Verdict != review.Wrong {
		t.Errorf("Rereads of Wrong answers = %+v", days)
	}
}

func TestSessionXPIsHalfTheDailyReviewRate(t *testing.T) {
	e := focusEnv(t, 10)
	s := e.session(focus.Focus{}, 10)
	if len(s.Items) != 10 {
		t.Fatalf("items = %d", len(s.Items))
	}
	cs := e.answerAll(s, allCorrect)
	if last := cs[len(cs)-1]; !last.Block.Completed || last.Block.XP != 10 {
		t.Errorf("a full session earned %+v, want half of 20", last.Block)
	}
	td := e.today()
	if td.XPToday != 10 || td.XPTotal != 10 || td.BlocksToday != 0 {
		t.Errorf("today = XP %d/%d, blocks %d; want the 10 XP and no Daily Review block", td.XPToday, td.XPTotal, td.BlocksToday)
	}

	// A shorter session is pro-rated: 4 items of the 20 asked earn 4 XP.
	e2 := focusEnv(t, 10)
	s2 := e2.session(focus.Focus{Notes: []string{"c.md"}}, 20)
	cs = e2.answerAll(s2, allCorrect)
	if got := cs[len(cs)-1].Block.XP; got != 4 {
		t.Errorf("4 items of 20 earned %d XP", got)
	}
}

func TestSessionCountsForTheStreakWhenReallyAnswered(t *testing.T) {
	e := focusEnv(t, 1)
	if td := e.today(); td.Streak.Days != 0 {
		t.Fatalf("streak = %+v", td.Streak)
	}
	s := e.session(focus.Focus{Notes: []string{"c.md"}}, 10)
	for i := range s.Items[:3] {
		if _, err := e.w.Skip(t.Context(), s.ID, i); err != nil {
			t.Fatal(err)
		}
	}
	if td := e.today(); td.Streak.Days != 0 || td.Streak.Today {
		t.Errorf("a session of skips counts: %+v", td.Streak)
	}
	// The last position is really answered: the session closes and counts.
	if _, err := e.w.Answer(t.Context(), s.ID, 3, "certo"); err != nil {
		t.Fatal(err)
	}
	td := e.today()
	if td.Streak.Days != 1 || !td.Streak.Today {
		t.Errorf("a completed session does not count: %+v", td.Streak)
	}
	if td.BlocksToday != 0 {
		t.Errorf("a session counts as %d Daily Review blocks", td.BlocksToday)
	}
	// It counts for the day once more blocks come.
	e.answerAll(e.start(), allCorrect)
	if td := e.today(); td.Streak.Days != 1 {
		t.Errorf("a session and a block make %d days", td.Streak.Days)
	}
	// And the Streak of a rebuilt cache is the same.
	e.reopen()
	if td := e.today(); td.Streak.Days != 1 {
		t.Errorf("after a rebuild: %+v", td.Streak)
	}
}

func TestSessionOnlyOfSkipsEarnsNothing(t *testing.T) {
	e := focusEnv(t, 1)
	s := e.session(focus.Focus{Notes: []string{"c.md"}}, 10)
	for i := range s.Items {
		if _, err := e.w.Skip(t.Context(), s.ID, i); err != nil {
			t.Fatal(err)
		}
	}
	got, err := e.w.Block(t.Context(), s.ID)
	if err != nil || !got.Completed || got.XP != 0 {
		t.Errorf("block = %+v, %v", got.Block, err)
	}
	if td := e.today(); td.Streak.Days != 0 || td.XPToday != 0 {
		t.Errorf("today = %+v", td)
	}
}

// "No foco" counts everything the Daily Review asks inside the Focus today,
// new items included, and "Fora do foco" what waits outside, so the two add
// up with the plan without a Focus.
func TestFocusCountsIncludeNewItemsInAndOutOfTheFocus(t *testing.T) {
	e := focusEnv(t, 10)
	for _, tc := range []struct {
		name    string
		f       focus.Focus
		in, out int
	}{
		{"a Topic", focus.Focus{Topics: []string{"go"}}, 3, 7},
		{"nothing matches", focus.Focus{Topics: []string{"nada"}}, 0, 10},
		{"cleared", focus.Focus{}, 10, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e.setFocus(tc.f)
			c := e.focusCounts()
			if c.In() != tc.in || c.Outside != tc.out || c.Due != 0 || c.New != tc.in {
				t.Errorf("counts = %+v, want %d in and %d outside", c, tc.in, tc.out)
			}
			if td := e.today(); td.Due != c.In() {
				t.Errorf("Para hoje = %d, No foco = %d", td.Due, c.In())
			}
		})
	}
}
