package workspace_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/us0p/alexandria-app/internal/challenge"
	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/links"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// hubNote links n01…nNN (the first one typed depends-on), a Note with no
// Claim (empty.md), a Knowledge Gap and an image.
func hubNote(n int, skip ...int) string {
	var sb strings.Builder
	sb.WriteString("---\nid: hub\ntags: [t]\n---\n# Hub\n\n- depends-on: [N01](n01.md)\n\n")
	for i := 2; i <= n; i++ {
		if !slices.Contains(skip, i) {
			fmt.Fprintf(&sb, "O hub usa a [nota %02d](n%02d.md) neste fato.\n", i, i)
		}
	}
	sb.WriteString("Ver [vazia](empty.md), [falta](missing.md) e ![img](d.png).\n")
	return sb.String()
}

func leafNote(i int, fact string) string {
	return fmt.Sprintf("---\nid: n%02d\ntags: [t]\n---\n# N%02d\n\n%s\n", i, i, fact)
}

// newLinkEnv opens a Library whose hub Note links n Notes of Topic "t",
// with intakes of claimsPerDay new Claims and linksPerDay new Link items,
// and waits for extraction and relation inference.
func newLinkEnv(t *testing.T, n, claimsPerDay, linksPerDay int) *reviewEnv {
	t.Helper()
	return newSeededLinkEnv(t, testSeed, n, claimsPerDay, linksPerDay)
}

// newSeededLinkEnv is newLinkEnv whose Challenges draw with seed.
func newSeededLinkEnv(t *testing.T, seed uint64, n, claimsPerDay, linksPerDay int) *reviewEnv {
	t.Helper()
	e := &reviewEnv{t: t, root: t.TempDir(), m: newMachine(t), clock: &testClock{t: time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)}, llm: &fakeLLM{}}
	writeNote(t, e.root, "hub.md", hubNote(n))
	for i := 1; i <= n; i++ {
		writeNote(t, e.root, fmt.Sprintf("n%02d.md", i), leafNote(i, fmt.Sprintf("O fato da nota %02d é verdadeiro.", i)))
	}
	writeNote(t, e.root, "empty.md", "---\ntags: [t]\n---\n# Vazia\n")
	e.cfg = e.m.cfg()
	e.cfg.Challenges = seeded(seed)
	e.cfg.Clock = e.clock
	e.cfg.Extraction = workspace.ExtractionConfig{
		NewExtractor: func(context.Context) (claims.Extractor, error) { return claims.Extractor{LLM: e.llm}, nil },
		NewInferrer:  func(context.Context) (links.Inferrer, error) { return links.Inferrer{LLM: e.llm}, nil },
		Recheck:      10 * time.Millisecond,
	}
	e.cfg.Review = workspace.ReviewConfig{
		NewGenerator:    func(context.Context) (questions.Generator, error) { return questions.Generator{LLM: e.llm}, nil },
		NewCorrector:    func(context.Context) (review.Corrector, error) { return review.Corrector{LLM: e.llm}, nil },
		NewClaimsPerDay: func() int { return claimsPerDay },
		NewLinksPerDay:  func() int { return linksPerDay },
		Location:        time.UTC,
	}
	e.w = openWith(t, e.root, e.cfg)
	e.rescan()
	return e
}

// rescan applies a Scan of the folder and waits for extraction and
// inference to settle.
func (e *reviewEnv) rescan() {
	e.t.Helper()
	prev, _ := e.w.Applied()
	if err := e.w.ApplyScan(e.t.Context(), scan(e.t, e.root, prev)); err != nil {
		e.t.Fatal(err)
	}
	waitFor(e.t, "extraction", allDone(e.t, e.w))
	waitFor(e.t, "inference", func() bool {
		p, err := projection.PendingRelations(e.t.Context(), workspace.ProjectionDB(e.w))
		return err == nil && len(p) == 0
	})
}

func (e *reviewEnv) knowledge() map[string]projection.LinkItem {
	e.t.Helper()
	ls, err := projection.KnowledgeLinks(e.t.Context(), workspace.ProjectionDB(e.w))
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[string]projection.LinkItem{}
	for _, l := range ls {
		out[l.Source+">"+l.Target] = l
	}
	return out
}

func TestLinkItemsAreRecordedAndTheirRelationsInferred(t *testing.T) {
	e := newLinkEnv(t, 3, 10, 3)
	k := e.knowledge()
	if len(k) != 3 {
		t.Fatalf("knowledge items = %v, want hub>n01..n03 only (no gap, attachment or Note without Claims)", k)
	}
	typed, inferred := k["hub.md>n01.md"], k["hub.md>n02.md"]
	if typed.Relation != links.RelationDependsOn || typed.Inferred {
		t.Errorf("typed = %+v", typed)
	}
	if inferred.Relation != links.RelationExpands || !inferred.Inferred || inferred.Rationale == "" || !inferred.Current {
		t.Errorf("inferred = %+v", inferred)
	}
	if e.llm.inferences != 2 {
		t.Errorf("inferences = %d, want one per untyped Link", e.llm.inferences)
	}
	// Relações in the reader also lists the Link to the Note with no Claim.
	rel, err := e.w.NoteLinks(t.Context(), "hub.md")
	if err != nil || len(rel) != 4 {
		t.Fatalf("hub's relations = %+v, %v", rel, err)
	}

	// Changing a target Note re-infers its relation only.
	writeNote(t, e.root, "n02.md", leafNote(2, "O fato da nota 02 mudou e é verdadeiro."))
	e.rescan()
	if e.llm.inferences != 3 {
		t.Errorf("inferences after n02 changed = %d, want 3", e.llm.inferences)
	}
	if l := e.knowledge()["hub.md>n02.md"]; !l.Current || l.TargetHash == inferred.TargetHash || l.ID != inferred.ID {
		t.Errorf("after re-inference: %+v", l)
	}
}

func TestLinkItemsFollowRenamesAndRetireWhenTheLinkGoes(t *testing.T) {
	e := newLinkEnv(t, 3, 10, 3)
	before := e.knowledge()
	// n03.md moves (the hub is updated to follow it); the hub drops n02.
	writeNote(t, e.root, "sub/n03b.md", leafNote(3, "O fato da nota 03 é verdadeiro."))
	removeNote(t, e.root, "n03.md")
	writeNote(t, e.root, "hub.md", strings.ReplaceAll(hubNote(3, 2), "(n03.md)", "(sub/n03b.md)"))
	e.rescan()
	after := e.knowledge()
	if _, ok := after["hub.md>n02.md"]; ok {
		t.Error("the Link removed from the hub is still a knowledge item")
	}
	moved, ok := after["hub.md>sub/n03b.md"]
	if !ok || moved.ID != before["hub.md>n03.md"].ID {
		t.Fatalf("after the rename: %v, want the same item as before (%s)", after, before["hub.md>n03.md"].ID)
	}
	recorded, _ := projection.RecordedLinks(t.Context(), workspace.ProjectionDB(e.w))
	var retired []string
	for _, it := range recorded {
		if it.Retired {
			retired = append(retired, it.Target)
		}
	}
	if !slices.Equal(retired, []string{"n02.md"}) {
		t.Errorf("retired = %v, want the dropped Link kept as Retired", retired)
	}
	// Putting the Link back revives the same item.
	writeNote(t, e.root, "hub.md", strings.ReplaceAll(hubNote(3), "(n03.md)", "(sub/n03b.md)"))
	e.rescan()
	if l, ok := e.knowledge()["hub.md>n02.md"]; !ok || l.ID != before["hub.md>n02.md"].ID {
		t.Errorf("revived = %+v", l)
	}
}

func TestLinkQuestionsInTheDailyReview(t *testing.T) {
	e := newLinkEnv(t, 5, 2, 3)
	td := e.today()
	if td.New != 2 || td.NewLinks != 3 {
		t.Fatalf("today = %d new Claims and %d new Links, want the two intakes 2 and 3", td.New, td.NewLinks)
	}
	b := e.start()
	var linkPos []int
	for i, it := range b.Items {
		if links.IsItemID(it.ClaimID) {
			linkPos = append(linkPos, i)
			l := b.Links[i]
			if l == nil || b.Questions[i].Format != questions.FormatOpen || b.Questions[i].Prompt != "Como "+l.SourceTitle+" se relaciona com "+l.TargetTitle+"?" {
				t.Errorf("link item %d: %+v / %+v", i, l, b.Questions[i].Question)
			}
		}
	}
	if len(linkPos) != 3 {
		t.Fatalf("block items = %+v", b.Items)
	}
	c, err := e.w.Answer(t.Context(), b.ID, linkPos[0], "não sei")
	if err != nil {
		t.Fatal(err)
	}
	if c.Link == nil || c.Answer.Verdict != review.Wrong || c.Claim.ID != "" {
		t.Fatalf("correction = %+v", c)
	}
	if !strings.Contains(e.llm.lastCorrection(), "Fatos de N0") || !strings.Contains(e.llm.lastCorrection(), "depende de") && !strings.Contains(e.llm.lastCorrection(), "expande") {
		t.Errorf("the Correction did not check against the relation and both Notes:\n%s", e.llm.lastCorrection())
	}
	d, err := e.w.Dispute(t.Context(), c.Answer.ID, "motivo", false)
	if err != nil || !d.Answer.Disputed || d.Answer.Effective() != review.Correct {
		t.Fatalf("dispute = %+v, %v", d.Answer, err)
	}
	card, _ := e.w.ClaimCard(t.Context(), b.Items[linkPos[0]].ClaimID)
	if card.Reps == 0 || card.Lapses != 0 {
		t.Errorf("the disputed Link card was not replayed as correct: %+v", card)
	}
	if _, _, err := e.w.ReportNoteError(t.Context(), c.Answer.ID, ""); !errors.Is(err, workspace.ErrNoClaimToCorrect) {
		t.Errorf("note error on a Link answer: %v", err)
	}
	e.answerAll(b, allCorrect)
	if td := e.today(); td.NewLinks != 0 || td.LinksInReview != 3 {
		t.Errorf("after the block: %+v, want the Link intake used up today", td)
	}
	e.nextDay()
	if td := e.today(); td.NewLinks != 2 {
		t.Errorf("next day NewLinks = %d, want the 2 Link items left", td.NewLinks)
	}
}

// linkQuestionKind names the three Questions a Connection Challenge asks
// about a Link item.
type linkQuestionKind string

const (
	relationChoice linkQuestionKind = "relation type"
	noteChoice     linkQuestionKind = "which Note"
	trueFalse      linkQuestionKind = "true/false"
)

// TestConnectionChallengeRunsOnSeenLinksWithItsOwnProgress plays a run per
// seed. The seeds are fixed, so the runs are the same on every machine,
// and chosen so every kind of Question is asked: seeds 1 and 2 leave the
// depends-on Link off a "which Note" slot, and seed 3 puts it on one.
func TestConnectionChallengeRunsOnSeenLinksWithItsOwnProgress(t *testing.T) {
	asked := map[linkQuestionKind]int{}
	for _, seed := range []uint64{1, 2, 3} {
		t.Run(fmt.Sprint("seed ", seed), func(t *testing.T) {
			for k, n := range connectionRun(t, seed) {
				asked[k] += n
			}
		})
	}
	for _, k := range []linkQuestionKind{relationChoice, noteChoice, trueFalse} {
		if asked[k] == 0 {
			t.Errorf("no seed asked a %s Question: %v", k, asked)
		}
	}
}

// connectionRun plays a level 1 Connection Challenge drawn with seed and
// returns how many Questions of each kind it asked.
func connectionRun(t *testing.T, seed uint64) map[linkQuestionKind]int {
	t.Helper()
	e := newSeededLinkEnv(t, seed, 12, 1, 12)
	conn := func() workspace.TopicChallenge {
		ts, err := e.w.ChallengeTopics(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range ts {
			if tc.Topic == "t" {
				return tc
			}
		}
		t.Fatal("no Topic t")
		return workspace.TopicChallenge{}
	}
	if tc := conn(); tc.Links != 12 || tc.LinksSeen != 0 || tc.Connection[0].Missing != 10 {
		t.Fatalf("before the Daily Review: links %d seen %d level 1 %+v", tc.Links, tc.LinksSeen, tc.Connection[0])
	}
	if _, err := e.w.StartConnectionChallenge(t.Context(), "t", challenge.Level1); err == nil {
		t.Fatal("a Connection Challenge started with no Link seen")
	}
	e.review(13, allCorrect)
	tc := conn()
	if tc.LinksSeen != 12 || !tc.Connection[0].Playable() {
		t.Fatalf("after the Daily Review: seen %d, level 1 %+v", tc.LinksSeen, tc.Connection[0])
	}
	gensBefore, _, _ := e.llm.counts()
	r, err := e.w.StartConnectionChallenge(t.Context(), "t", challenge.Level1)
	if err != nil {
		t.Fatal(err)
	}
	asked := map[linkQuestionKind]int{}
	for i, it := range r.Items {
		q := r.Questions[i]
		if !links.IsItemID(it.ClaimID) || !challengeFormatOK(q.Format) {
			t.Fatalf("item %d: %+v %+v", i, it, q.Question)
		}
		switch {
		case strings.HasPrefix(q.Prompt, "Qual nota completa a frase?"):
			asked[noteChoice]++
			// The hub expands N02…N12, so "Hub expande _____" has a
			// second true option and is never asked. Only N01 has its
			// own relation: "Hub depende de _____" has one true option,
			// and the Notes the hub expands are wrong ones.
			if q.Prompt != "Qual nota completa a frase? Hub depende de _____." || q.Options[q.Correct] != "N01" {
				t.Errorf("which Note Question %q, answer %q", q.Prompt, q.Options[q.Correct])
			}
			for _, o := range q.Options {
				if (!strings.HasPrefix(o, "N") && o != "Vazia") || (o == "N01") != (o == q.Options[q.Correct]) {
					t.Errorf("note option %q is not a wrong Note of the Topic", o)
				}
			}
		case q.Format == questions.FormatTrueFalse:
			asked[trueFalse]++
		case q.Format == questions.FormatMultipleChoice:
			asked[relationChoice]++
		default:
			t.Errorf("item %d: unexpected format %s", i, q.Format)
		}
	}
	if asked[trueFalse] == 0 || asked[relationChoice] == 0 {
		t.Errorf("asked = %v, want the relation type and true/false in every run", asked)
	}
	if gens, _, _ := e.llm.counts(); gens != gensBefore {
		t.Errorf("Link Questions called the generator %d times; they are derived", gens-gensBefore)
	}
	// A run in time with a mistake completes nothing: no Coins, no unlock.
	r = e.play(r, time.Second, 4)
	if r.Outcome == nil || !r.Outcome.Completed || r.Outcome.Clears() || r.Reward == nil || r.Reward.Coins != 0 || r.Levels[1].Unlocked {
		t.Fatalf("run with a mistake: outcome = %+v reward %+v levels %+v", r.Outcome, r.Reward, r.Levels)
	}
	if r, err = e.w.StartConnectionChallenge(t.Context(), "t", challenge.Level1); err != nil {
		t.Fatal(err)
	}
	r = e.play(r, time.Second)
	if r.Outcome == nil || !r.Outcome.Clears() || r.Reward == nil || r.Reward.Coins != challenge.FirstCompletionCoins {
		t.Fatalf("outcome = %+v reward %+v", r.Outcome, r.Reward)
	}
	if r.Levels[1].Unlocked != true {
		t.Errorf("outcome levels = %+v, want the Connection levels", r.Levels)
	}
	tc = conn()
	if tc.Connection[0].Completions != 1 || !tc.Connection[1].Unlocked || tc.Levels[0].Completions != 0 || tc.Levels[1].Unlocked {
		t.Errorf("progress is not separate: timed %+v / connection %+v", tc.Levels, tc.Connection)
	}
	// The wrong answer flags its Link item for the next Daily Review.
	e.nextDay()
	if td := e.today(); td.Rechecks != 1 {
		t.Errorf("rechecks = %d, want the missed Link", td.Rechecks)
	}
	return asked
}

func challengeFormatOK(f questions.Format) bool {
	return f == questions.FormatMultipleChoice || f == questions.FormatTrueFalse || f == questions.FormatCloze
}

func TestRestartKeepsLinkItems(t *testing.T) {
	e := newLinkEnv(t, 3, 10, 3)
	before := e.knowledge()
	if err := e.w.Close(); err != nil {
		t.Fatal(err)
	}
	w := openWith(t, e.root, e.cfg)
	ls, err := projection.KnowledgeLinks(t.Context(), workspace.ProjectionDB(w))
	if err != nil || len(ls) != len(before) {
		t.Fatalf("after restart: %+v, %v", ls, err)
	}
}

func removeNote(t *testing.T, root, rel string) {
	t.Helper()
	if err := os.Remove(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
		t.Fatal(err)
	}
}

func TestNoteChoiceNeverOffersASecondTrueOption(t *testing.T) {
	e := &reviewEnv{t: t, root: t.TempDir(), m: newMachine(t), clock: &testClock{t: time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)}, llm: &fakeLLM{}}
	writeNote(t, e.root, "a.md", "---\ntags: [t]\n---\n# A\n\n- expands: [B](b.md)\n- expands: [C](c.md)\n- depends-on: [D](d.md)\n\nO fato de A.\n")
	for _, n := range []string{"B", "C", "D", "E", "F", "G"} {
		writeNote(t, e.root, strings.ToLower(n)+".md", "---\ntags: [t]\n---\n# "+n+"\n\nO fato de "+n+".\n")
	}
	e.cfg = e.m.cfg()
	e.cfg.Clock = e.clock
	e.cfg.Extraction = workspace.ExtractionConfig{NewExtractor: func(context.Context) (claims.Extractor, error) { return claims.Extractor{LLM: e.llm}, nil }}
	e.cfg.Review = workspace.ReviewConfig{Location: time.UTC}
	e.w = openWith(t, e.root, e.cfg)
	e.rescan()
	id := e.knowledge()["a.md>b.md"].ID
	qs, err := e.w.Questions(t.Context(), []workspace.QuestionRequest{{ClaimID: id, Format: questions.FormatCloze, Topic: "t"}})
	if err != nil || qs[0] == nil {
		t.Fatalf("questions = %v, %v", qs, err)
	}
	q := qs[0]
	if q.Prompt != "Qual nota completa a frase? A expande _____." || q.Options[q.Correct] != "B" {
		t.Fatalf("question = %+v", q)
	}
	if slices.Contains(q.Options, "C") {
		t.Errorf("options %v offer C, which A also expands", q.Options)
	}
	// A new card asks at the definition tier: Notes linked to neither.
	if slices.Contains(q.Options, "D") || !slices.Contains(q.Options, "E") {
		t.Errorf("options %v, want the Notes not linked to A or B", q.Options)
	}
}
