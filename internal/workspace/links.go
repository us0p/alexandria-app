package workspace

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/links"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
)

// Link items (M8): the Links between Notes that both have Claims, asked in
// the Daily Review and in Connection Challenges.

// DefaultNewLinksPerDay is the daily intake of new Link items when the
// settings give none.
const DefaultNewLinksPerDay = 3

func (r *reviewer) newLinksPerDay() int {
	if r.cfg.NewLinksPerDay == nil {
		return DefaultNewLinksPerDay
	}
	if n := r.cfg.NewLinksPerDay(); n > 0 {
		return n
	}
	return DefaultNewLinksPerDay
}

// snapshotLibrary tells links.Sync what the applied snapshot knows.
type snapshotLibrary map[string]library.Note

func (s snapshotLibrary) Exists(p string) bool { _, ok := s[p]; return ok }

func (s snapshotLibrary) Read(p string) bool { n, ok := s[p]; return ok && n.Size >= 0 }

// syncLinks records the Link items the applied snapshot adds or changes,
// and retires those its Notes no longer write. A Note this machine knows
// only by its identity facts keeps its items until its body is read. The
// caller holds writeMu.
func (w *Workspace) syncLinks(ctx context.Context) error {
	snap, _ := w.Applied()
	byPath := make(snapshotLibrary, len(snap.Notes))
	for _, n := range snap.Notes {
		byPath[n.Path] = n
	}
	items, err := projection.RecordedLinks(ctx, w.cache.DB())
	if err != nil {
		return err
	}
	rec, ret := links.Sync(links.Observe(library.New(snap)), items, byPath)
	if len(rec) == 0 && len(ret) == 0 {
		return nil
	}
	var drafts []eventlog.Draft
	for _, r := range rec {
		if err := draft(links.RecordedKind, r, &drafts); err != nil {
			return err
		}
	}
	for _, r := range ret {
		if err := draft(links.RetiredKind, r, &drafts); err != nil {
			return err
		}
	}
	for _, d := range drafts {
		if _, err := w.log.Append(d); err != nil {
			return fmt.Errorf("record link: %w", err)
		}
	}
	if _, err := w.cache.CatchUp(ctx); err != nil {
		return fmt.Errorf("project links: %w", err)
	}
	return nil
}

func (w *Workspace) syncLinksLocked(ctx context.Context) error {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	return w.syncLinks(ctx)
}

// NoteLinks returns the active Link items from and to the Note at path,
// with their relations, for the reader's "Relações".
func (w *Workspace) NoteLinks(ctx context.Context, path string) ([]projection.LinkItem, error) {
	return projection.NoteLinks(ctx, w.cache.DB(), path)
}

// LinkItem returns an active Link item.
func (w *Workspace) LinkItem(ctx context.Context, id string) (projection.LinkItem, bool, error) {
	return projection.LinkByID(ctx, w.cache.DB(), id)
}

// linkSource finds the Link as written in the source Note of l and the
// lines around it, from the applied snapshot. ok is false when this
// machine has not read the source Note's body.
func (w *Workspace) linkSource(l projection.LinkItem) (context string, ok bool) {
	snap, _ := w.Applied()
	lib := library.New(snap)
	n, found := lib.Note(l.Source)
	if !found || n.Size < 0 {
		return "", false
	}
	for _, link := range n.Links {
		if lib.Resolve(n.Path, link).Target == l.Target {
			return links.Context(n.Body, link), true
		}
	}
	return "", true
}

func claimTexts(ctx context.Context, w *Workspace, path string) ([]string, error) {
	cs, err := projection.NoteClaims(ctx, w.cache.DB(), path)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.Text
	}
	return out, nil
}

// inferInput gathers what the relation of an untyped Link is inferred
// from. ok is false while the source Note's body is not read.
func (w *Workspace) inferInput(ctx context.Context, l projection.LinkItem) (links.InferInput, bool, error) {
	lines, ok := w.linkSource(l)
	if !ok {
		return links.InferInput{}, false, nil
	}
	in := links.InferInput{
		ItemID: l.ID, SourceTitle: l.SourceTitle, SourceHash: l.SourceHash, TargetTitle: l.TargetTitle, TargetHash: l.TargetHash, Context: lines,
	}
	var err error
	if in.SourceClaims, err = claimTexts(ctx, w, l.Source); err != nil {
		return in, false, err
	}
	if in.TargetClaims, err = claimTexts(ctx, w, l.Target); err != nil {
		return in, false, err
	}
	return in, true, nil
}

// linkCorrectionSource is what a Correction of an answer about a Link
// checks against: the lines around the Link and both Notes' Claims.
func (w *Workspace) linkCorrectionSource(ctx context.Context, l projection.LinkItem) (string, error) {
	var sb strings.Builder
	if lines, _ := w.linkSource(l); lines != "" {
		fmt.Fprintf(&sb, "Trecho de %s em torno do link para %s:\n%s\n\n", l.SourceTitle, l.TargetTitle, lines)
	}
	for _, n := range []struct{ title, path string }{{l.SourceTitle, l.Source}, {l.TargetTitle, l.Target}} {
		texts, err := claimTexts(ctx, w, n.path)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&sb, "Fatos de %s:\n", n.title)
		for _, t := range texts {
			fmt.Fprintf(&sb, "- %s\n", t)
		}
		sb.WriteString("\n")
	}
	return strings.TrimSpace(sb.String()), nil
}

// linkQuestion returns the Question asked about a Link item for r: the
// open one for the Daily Review, or an auto-checked one for a Connection
// Challenge. Every format is derived without the LLM. A derived Question
// not in the pool yet is returned in fresh, for the caller to record; one
// removed from the pool by Question Feedback stays removed, and nil comes
// back. A multiple-choice request asks for the relation type, a cloze one
// for "which Note completes this sentence?" (from r.Topic's Notes), and a
// true/false one for a true or a false statement, alternating; each falls
// back to the other formats when it cannot be made.
func (w *Workspace) linkQuestion(ctx context.Context, r QuestionRequest) (q *questions.Question, fresh bool, err error) {
	db := w.cache.DB()
	l, ok, err := projection.LinkByID(ctx, db, r.ClaimID)
	if err != nil || !ok || !l.Askable() {
		return nil, false, err
	}
	card, err := projection.CardOf(ctx, db, l.ID)
	if err != nil {
		return nil, false, err
	}
	pool, err := projection.QuestionPool(ctx, db, l.ID)
	if err != nil {
		return nil, false, err
	}
	if p, ok := preferred(pool, r); ok {
		return &p, false, nil
	}
	tier := questions.TierFor(review.LevelOf(card))
	s := l.Subject()
	var candidates []questions.Question
	add := func(q questions.Question, ok bool) {
		if ok {
			candidates = append(candidates, q)
		}
	}
	noteChoice := func() {
		if r.Topic == "" {
			return
		}
		others, err2 := w.noteCandidates(ctx, r.Topic, l)
		if err2 != nil {
			err = err2
			return
		}
		add(links.NoteChoice(s, tier, others))
	}
	trueFalse := func() {
		truth := true
		if t, _ := links.TrueFalse(s, tier, true); inPool(pool, t.ID) {
			truth = false
		}
		if q, ok := links.TrueFalse(s, tier, truth); ok {
			add(q, true)
		} else {
			add(links.TrueFalse(s, tier, true))
		}
	}
	switch r.Format {
	case questions.FormatOpen:
		add(links.Open(s, tier), true)
	case questions.FormatMultipleChoice:
		add(links.RelationChoice(s, tier))
		noteChoice()
		trueFalse()
	case questions.FormatCloze:
		noteChoice()
		add(links.RelationChoice(s, tier))
		trueFalse()
	case questions.FormatTrueFalse:
		trueFalse()
		add(links.RelationChoice(s, tier))
		noteChoice()
	}
	if err != nil {
		return nil, false, err
	}
	for _, c := range candidates {
		if removed(pool, c.ID) {
			continue
		}
		return &c, !inPool(pool, c.ID), nil
	}
	return nil, false, nil
}

// noteCandidates are the other Notes of a Topic, offered as the wrong
// options of a "which Note completes this sentence?" Question about l. A
// Note linked to either Note of l is a closer one. A Note that would also
// complete the sentence truly is never offered (alsoTrue).
func (w *Workspace) noteCandidates(ctx context.Context, topic string, l projection.LinkItem) ([]links.Candidate, error) {
	db := w.cache.DB()
	notes, err := projection.TopicNotes(ctx, db, topic)
	if err != nil {
		return nil, err
	}
	linked, err := projection.LinkedPaths(ctx, db)
	if err != nil {
		return nil, err
	}
	near := map[string]bool{}
	for _, p := range append(linked[l.Source], linked[l.Target]...) {
		near[p] = true
	}
	also, err := alsoTrue(ctx, db, l)
	if err != nil {
		return nil, err
	}
	var out []links.Candidate
	for _, n := range notes {
		if n.Path == l.Source || n.Path == l.Target || also[n.Path] {
			continue
		}
		out = append(out, links.Candidate{Title: n.Title, Near: near[n.Path]})
	}
	return out, nil
}

// relationKey names the inference of an untyped Link from two Note
// versions; one that failed is not tried again until a version changes or
// the app restarts.
type relationKey struct{ item, source, target string }

// inferStep infers the relation of one untyped knowledge item. It reports
// whether it did any work.
func (q *queue) inferStep(ctx context.Context) bool {
	if q.cfg.NewInferrer == nil {
		return false
	}
	pending, err := projection.PendingRelations(ctx, q.w.cache.DB())
	if err != nil {
		q.log.Error("find links to infer", "err", err)
		return false
	}
	for _, l := range pending {
		key := relationKey{l.ID, l.SourceHash, l.TargetHash}
		q.mu.Lock()
		_, failed := q.failedLinks[key]
		q.mu.Unlock()
		if failed {
			continue
		}
		in, ok, err := q.w.inferInput(ctx, l)
		if err != nil {
			q.log.Error("gather link", "item", l.ID, "err", err)
			return false
		}
		if !ok {
			continue
		}
		inf, err := q.cfg.NewInferrer(ctx)
		if err != nil {
			q.pause(err)
			return false
		}
		inf.LLM = q.w.recordingLLM(inf.LLM)
		inf.Language = q.w.appLang(ctx)
		x, err := inf.Infer(ctx, in)
		switch {
		case err == nil:
			if _, err := record(ctx, q.w, links.InferredKind, x); err != nil {
				q.log.Error("record relation", "item", l.ID, "err", err)
				return false
			}
			return true
		case ctx.Err() != nil:
			return false
		case pausesQueue(err):
			q.pause(err)
			return false
		default:
			q.log.Warn("infer relation", "item", l.ID, "err", err)
			q.mu.Lock()
			q.failedLinks[key] = err
			q.mu.Unlock()
			return true
		}
	}
	return false
}

// linkOf returns the Link item with that id, or nil when it is no longer
// active (Retired, or a Note is gone).
func linkOf(ctx context.Context, q projection.Querier, id string) (*projection.LinkItem, error) {
	l, ok, err := projection.LinkByID(ctx, q, id)
	if err != nil || !ok {
		return nil, err
	}
	return &l, nil
}

// linkPlanInput is the Link side of today's Daily Review.
type linkPlanInput struct {
	cards      []review.InReview
	rechecks   []string
	queue      []string
	introduced int
}

func (w *Workspace) linkPlan(ctx context.Context, today review.Day) (linkPlanInput, error) {
	db := w.cache.DB()
	var (
		in  linkPlanInput
		err error
	)
	if in.cards, err = projection.LinkCards(ctx, db); err != nil {
		return in, err
	}
	rs, err := projection.OpenLinkRechecks(ctx, db)
	if err != nil {
		return in, err
	}
	for _, r := range rs {
		in.rechecks = append(in.rechecks, r.ClaimID)
	}
	if in.queue, err = projection.LinkQueue(ctx, db); err != nil {
		return in, err
	}
	in.introduced, err = projection.LinksIntroducedOn(ctx, db, today)
	return in, err
}

// linkTotals counts the Link items in review and the Mature ones.
func (w *Workspace) linkTotals(ctx context.Context, t *ReviewToday) error {
	cards, err := projection.LinkCards(ctx, w.cache.DB())
	if err != nil {
		return err
	}
	t.LinksInReview = len(cards)
	for _, c := range cards {
		if review.Mature(c.Card) {
			t.LinksMature++
		}
	}
	return nil
}

// ErrNoClaimToCorrect is returned when "A nota está errada" is asked of an
// answer about a Link, which rests on no single passage of a Note.
var ErrNoClaimToCorrect = errors.New("workspace: the answer is about a Link, not a Claim")

// seenLinksOf returns the Link items of a Topic answered in the Daily
// Review: what a Connection Challenge draws from.
func (w *Workspace) seenLinksOf(ctx context.Context, topic string) ([]string, error) {
	topics, err := projection.ConnectionTopics(ctx, w.cache.DB())
	if err != nil {
		return nil, err
	}
	for _, t := range topics {
		if t.Topic == topic {
			return t.Seen(), nil
		}
	}
	return nil, nil
}

// PendingRelations returns the untyped knowledge items whose relation is
// still to be inferred from the current versions of their Notes.
func (w *Workspace) PendingRelations(ctx context.Context) ([]projection.LinkItem, error) {
	return projection.PendingRelations(ctx, w.cache.DB())
}

// alsoTrue are the Notes that would also complete the sentence of l
// truly: those the source Note links to with the same relation, or with a
// relation not known yet; and, for a "related" Link, every Note linked
// with the source either way.
func alsoTrue(ctx context.Context, db projection.Querier, l projection.LinkItem) (map[string]bool, error) {
	items, err := projection.NoteLinks(ctx, db, l.Source)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, o := range items {
		if o.ID == l.ID {
			continue
		}
		outgoing := o.Source == l.Source
		other := o.Target
		if !outgoing {
			other = o.Source
		}
		vague := o.Relation == "" || o.Relation == links.RelationRelated
		if l.Relation == links.RelationRelated || (outgoing && (vague || o.Relation == l.Relation)) {
			out[other] = true
		}
	}
	return out, nil
}
