package workspace

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"sync"
	"time"

	"github.com/us0p/alexandria-app/internal/challenge"
	"github.com/us0p/alexandria-app/internal/links"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/reread"
	"github.com/us0p/alexandria-app/internal/review"
)

// ChallengeConfig sets up Challenges. Its zero value draws with a random
// seed.
type ChallengeConfig struct {
	// Seed returns the seed of a draw; nil reads crypto/rand.
	Seed func() uint64
}

// challenger is the Challenge side of a Workspace.
type challenger struct {
	seed func() uint64
	// mu serializes the Challenge operations, so two clicks cannot start
	// two runs or answer one Question twice.
	mu sync.Mutex
	// live holds the runs this app instance started. A run in progress
	// that is not live was left open when the app closed: it ends as an
	// abandoned timeout the next time it is looked at.
	live map[string]bool
}

func newChallenger(cfg ChallengeConfig) *challenger {
	c := &challenger{seed: cfg.Seed, live: map[string]bool{}}
	if c.seed == nil {
		c.seed = func() uint64 {
			var b [8]byte
			_, _ = rand.Read(b[:])
			return binary.LittleEndian.Uint64(b[:])
		}
	}
	return c
}

// RecheckSourceChallenge names a Recheck raised by a wrong answer in a
// Challenge.
const RecheckSourceChallenge = "challenge"

// Errors of the Challenge operations.
var (
	// ErrUnknownRun is returned for a run that does not exist.
	ErrUnknownRun = errors.New("workspace: no such challenge run")
	// ErrNotPrepared is returned when too few Questions could be made for
	// a run.
	ErrNotPrepared = errors.New("workspace: could not prepare the challenge's questions")
)

// BlockedError is returned when a level cannot start because the Topic has
// too few seen Claims.
type BlockedError struct {
	// Missing is how many more seen Claims the level needs.
	Missing int
}

func (e *BlockedError) Error() string { return challenge.Draw{Missing: e.Missing}.BlockedReason() }

// ChallengeLevel is where one level of a Topic stands.
type ChallengeLevel struct {
	challenge.LevelSpec
	// Unlocked is false until the level below is completed.
	Unlocked bool
	// Missing counts the seen Claims the level still needs; Blocked says
	// it in words ("faltam N perguntas vistas"), or is "".
	Missing int
	Blocked string
	// Completions counts the flawless runs (M12: the runs that completed
	// the level) and Record is the Personal Record so far.
	Completions int
	Record      *challenge.Record
	// BestCorrect of BestQuestions is the best score at the level
	// ("Melhor: 8/10"); BestQuestions is 0 until a run scored.
	BestCorrect   int
	BestQuestions int
}

// Completed reports whether the level was completed at least once.
func (l ChallengeLevel) Completed() bool { return l.Completions > 0 }

// Playable reports whether a run of the level can start.
func (l ChallengeLevel) Playable() bool { return l.Unlocked && l.Missing == 0 }

// TopicChallenge is the Timed Challenge of one Topic.
type TopicChallenge struct {
	Topic string
	// Claims counts the Topic's active Claims and Seen those answered at
	// least once in the Daily Review: only those are asked in a Challenge.
	Claims int
	Seen   int
	Levels [3]ChallengeLevel
	// Links counts the Topic's Link items (both Notes share the Topic and
	// have Claims, and the relation is known) and LinksSeen those answered
	// in the Daily Review. Connection holds the levels of the Topic's
	// Connection Challenge, whose Progress is its own (M8).
	Links      int
	LinksSeen  int
	Connection [3]ChallengeLevel
}

// ChallengeRun is a run with its Questions, as the session shows it.
type ChallengeRun struct {
	projection.ChallengeRun
	// Questions is aligned with Items.
	Questions []questions.Stored
	// Remaining is the time left to answer, for a run in progress.
	Remaining time.Duration
	// Combo is the current run of correct answers.
	Combo int
	// Levels is where the Topic's levels stand now, for a run that has
	// ended: what can be played next.
	Levels [3]ChallengeLevel
}

// Next returns the position of the next Question to answer, or -1 when the
// run has ended.
func (r ChallengeRun) Next() int {
	if r.Finished() || len(r.Answers) >= len(r.Items) {
		return -1
	}
	return len(r.Answers)
}

// seenClaims maps a Topic's seen Claims to the shape the Challenge rules
// draw from. Each seen Claim gets one auto-checked Question when the run is
// prepared, so the draw is over Claims and no Question repeats in a run.
func seenClaims(ids []string) []challenge.Question {
	return seenItems(challenge.KindTimed, ids)
}

// seenItems maps a Topic's seen Claims (Timed) or Link items (Connection)
// to the shape the Challenge rules draw from.
func seenItems(k challenge.Kind, ids []string) []challenge.Question {
	out := make([]challenge.Question, len(ids))
	for i, id := range ids {
		out[i] = challenge.Question{ID: id, Source: k.Source(), Format: challenge.FormatMultipleChoice, Seen: true}
	}
	return out
}

// levelsOf is where the three levels of a Topic stand for a Kind.
func levelsOf(p challenge.Progress, eligible int) [3]ChallengeLevel {
	var out [3]ChallengeLevel
	for i, spec := range challenge.Levels {
		lp := p.Level(spec.Level)
		missing := challenge.Missing(eligible, spec.Level)
		out[i] = ChallengeLevel{
			LevelSpec: spec, Unlocked: p.Unlocked(spec.Level), Missing: missing,
			Blocked:     challenge.Draw{Missing: missing}.BlockedReason(),
			Completions: lp.Completions, Record: lp.Record,
			BestCorrect: lp.BestCorrect, BestQuestions: lp.BestQuestions,
		}
	}
	return out
}

// ChallengeTopics lists every Topic with the state of its three levels. It
// first ends the runs that are over (see OpenChallenge).
func (w *Workspace) ChallengeTopics(ctx context.Context) ([]TopicChallenge, error) {
	w.ch.mu.Lock()
	defer w.ch.mu.Unlock()
	if err := w.settleRuns(ctx); err != nil {
		return nil, err
	}
	return w.topicChallenges(ctx)
}

// topicChallenges is ChallengeTopics without ending any run.
func (w *Workspace) topicChallenges(ctx context.Context) ([]TopicChallenge, error) {
	db := w.cache.DB()
	topics, err := projection.ChallengeTopics(ctx, db)
	if err != nil {
		return nil, err
	}
	progressOf, err := projection.AllChallengeProgress(ctx, db, challenge.KindTimed)
	if err != nil {
		return nil, err
	}
	out := make([]TopicChallenge, 0, len(topics))
	for _, tc := range topics {
		p, ok := progressOf[tc.Topic]
		if !ok {
			p = challenge.NewProgress(challenge.KindTimed, tc.Topic)
		}
		eligible := len(challenge.Eligible(challenge.KindTimed, seenClaims(tc.Seen)))
		t := TopicChallenge{Topic: tc.Topic, Claims: tc.Claims, Seen: len(tc.Seen)}
		for i, spec := range challenge.Levels {
			lp := p.Level(spec.Level)
			missing := challenge.Missing(eligible, spec.Level)
			t.Levels[i] = ChallengeLevel{
				LevelSpec: spec, Unlocked: p.Unlocked(spec.Level), Missing: missing,
				Blocked:     challenge.Draw{Missing: missing}.BlockedReason(),
				Completions: lp.Completions, Record: lp.Record,
				BestCorrect: lp.BestCorrect, BestQuestions: lp.BestQuestions,
			}
		}
		out = append(out, t)
	}
	if err := w.connectionLevels(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

// connectionLevels fills in the Connection Challenge of every Topic.
func (w *Workspace) connectionLevels(ctx context.Context, topics []TopicChallenge) error {
	db := w.cache.DB()
	conns, err := projection.ConnectionTopics(ctx, db)
	if err != nil {
		return err
	}
	byTopic := map[string]projection.TopicLinks{}
	for _, c := range conns {
		byTopic[c.Topic] = c
	}
	progressOf, err := projection.AllChallengeProgress(ctx, db, challenge.KindConnection)
	if err != nil {
		return err
	}
	for i := range topics {
		t := &topics[i]
		c := byTopic[t.Topic]
		p, ok := progressOf[t.Topic]
		if !ok {
			p = challenge.NewProgress(challenge.KindConnection, t.Topic)
		}
		seen := c.Seen()
		t.Links, t.LinksSeen = len(c.Links), len(seen)
		t.Connection = levelsOf(p, len(challenge.Eligible(challenge.KindConnection, seenItems(challenge.KindConnection, seen))))
	}
	return nil
}

// OpenChallenge returns the run in progress, if any. Looking ends the runs
// that are over: a run past its time budget ends as a timeout, and a run
// left open when the app closed ends as an abandoned timeout, never as a
// completion.
func (w *Workspace) OpenChallenge(ctx context.Context) (ChallengeRun, bool, error) {
	w.ch.mu.Lock()
	defer w.ch.mu.Unlock()
	if err := w.settleRuns(ctx); err != nil {
		return ChallengeRun{}, false, err
	}
	open, err := projection.OpenChallengeRuns(ctx, w.cache.DB())
	if err != nil || len(open) == 0 {
		return ChallengeRun{}, false, err
	}
	r, err := w.challengeRun(ctx, open[0])
	return r, err == nil, err
}

// StartChallenge prepares and starts a run of a Topic's level. Preparation
// draws the seen Claims and takes an auto-checked Question for each from
// its Question Pool, generating the missing ones in a batch, before the
// clock starts: the challenge.started event is recorded only once every
// Question is ready. A run of the same Challenge in progress is resumed;
// one of another Challenge is abandoned.
func (w *Workspace) StartChallenge(ctx context.Context, topic string, level challenge.Level) (ChallengeRun, error) {
	return w.startChallenge(ctx, challenge.Challenge{Kind: challenge.KindTimed, Topic: topic, Level: level})
}

// StartConnectionChallenge prepares and starts a run of a Topic's
// Connection Challenge (M8): the same rules as StartChallenge, drawn from
// the Topic's Link items seen in the Daily Review, with Progress of its
// own.
func (w *Workspace) StartConnectionChallenge(ctx context.Context, topic string, level challenge.Level) (ChallengeRun, error) {
	return w.startChallenge(ctx, challenge.Challenge{Kind: challenge.KindConnection, Topic: topic, Level: level})
}

func (w *Workspace) startChallenge(ctx context.Context, ch challenge.Challenge) (ChallengeRun, error) {
	topic, level := ch.Topic, ch.Level
	if err := ch.Validate(); err != nil {
		return ChallengeRun{}, err
	}
	w.ch.mu.Lock()
	defer w.ch.mu.Unlock()
	if err := w.settleRuns(ctx); err != nil {
		return ChallengeRun{}, err
	}
	db := w.cache.DB()
	open, err := projection.OpenChallengeRuns(ctx, db)
	if err != nil {
		return ChallengeRun{}, err
	}
	for _, id := range open {
		r, err := w.loadRun(ctx, id)
		if err != nil {
			return ChallengeRun{}, err
		}
		if r.Challenge == ch {
			return w.challengeRun(ctx, id)
		}
		if err := w.endRun(ctx, r, true); err != nil {
			return ChallengeRun{}, err
		}
	}
	p, err := projection.ChallengeProgress(ctx, db, ch.Kind, topic)
	if err != nil {
		return ChallengeRun{}, err
	}
	if !p.Unlocked(level) {
		return ChallengeRun{}, fmt.Errorf("%w: %s level %d", challenge.ErrLevelLocked, topic, level)
	}
	seen, err := w.seenOf(ctx, topic)
	if ch.Kind == challenge.KindConnection {
		seen, err = w.seenLinksOf(ctx, topic)
	}
	if err != nil {
		return ChallengeRun{}, err
	}
	seed := w.ch.seed()
	items, drawn, err := w.prepare(ctx, ch, seen, mrand.New(mrand.NewPCG(seed, seed^0x9e3779b97f4a7c15))) //nolint:gosec // a shuffle, not a secret
	if err != nil {
		return ChallengeRun{}, err
	}
	run, err := challenge.NewRun(ch, drawn)
	if err != nil {
		return ChallengeRun{}, err
	}
	e, err := record(ctx, w, challenge.StartedKind, challenge.Started{
		Challenge: ch, Items: items, Budget: run.Budget, StartedAt: w.rv.now(), Seed: seed,
	})
	if err != nil {
		return ChallengeRun{}, err
	}
	w.ch.live[e.ID] = true
	return w.challengeRun(ctx, e.ID)
}

func (w *Workspace) seenOf(ctx context.Context, topic string) ([]string, error) {
	topics, err := projection.ChallengeTopics(ctx, w.cache.DB())
	if err != nil {
		return nil, err
	}
	for _, tc := range topics {
		if tc.Topic == topic {
			return tc.Seen, nil
		}
	}
	return nil, nil
}

// prepareAttempts bounds the redraws when some drawn Claims get no usable
// Question.
const prepareAttempts = 3

// prepare draws the run's Claims and makes their Questions. A Claim that
// gets no usable Question is left out and the draw is made again.
func (w *Workspace) prepare(ctx context.Context, ch challenge.Challenge, seen []string, rng challenge.RNG) ([]challenge.Item, []challenge.Question, error) {
	excluded := map[string]bool{}
	var lastErr error
	for attempt := range prepareAttempts {
		pool := make([]string, 0, len(seen))
		for _, id := range seen {
			if !excluded[id] {
				pool = append(pool, id)
			}
		}
		draw, err := challenge.DrawQuestions(ch, seenItems(ch.Kind, pool), rng)
		if err != nil {
			return nil, nil, err
		}
		if draw.Blocked() {
			if attempt == 0 {
				return nil, nil, &BlockedError{Missing: draw.Missing}
			}
			break
		}
		claimIDs := make([]string, len(draw.Questions))
		for i, q := range draw.Questions {
			claimIDs[i] = q.ID
		}
		qs, err := w.topicQuestions(ctx, ch.Topic, claimIDs)
		if err != nil {
			lastErr = err
		}
		// The Questions drawn come from the pool, in whatever language they
		// were written; a Challenge is timed, so they are translated to the
		// App Language before the run starts (or shown as written when no
		// Translation can be made).
		lang := w.appLang(ctx)
		var qids []string
		for _, q := range qs {
			if q != nil {
				qids = append(qids, q.ID)
			}
		}
		_ = w.translateBest(ctx, nil, qids)
		if err := w.showQuestions(ctx, lang, qs); err != nil {
			return nil, nil, err
		}
		if err := w.prepareClozeChoices(ctx, ch, lang, qs); err != nil {
			return nil, nil, err
		}
		items := make([]challenge.Item, 0, len(qs))
		drawn := make([]challenge.Question, 0, len(qs))
		for i, q := range qs {
			if q == nil {
				excluded[claimIDs[i]] = true
				continue
			}
			items = append(items, challenge.Item{ClaimID: q.ClaimID, QuestionID: q.ID})
			drawn = append(drawn, challenge.Question{
				ID: q.ID, Source: ch.Kind.Source(), Format: challengeFormat(q.Format), Seen: true, Text: q.Prompt, Options: q.Options,
			})
		}
		if len(drawn) == len(claimIDs) {
			return items, drawn, nil
		}
	}
	if lastErr != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrNotPrepared, lastErr)
	}
	return nil, nil, ErrNotPrepared
}

// autoFormats are the Question formats a Challenge asks, which are checked
// without the LLM.
var autoFormats = [...]questions.Format{questions.FormatMultipleChoice, questions.FormatCloze, questions.FormatTrueFalse}

func challengeFormat(f questions.Format) challenge.Format {
	switch f {
	case questions.FormatMultipleChoice:
		return challenge.FormatMultipleChoice
	case questions.FormatCloze:
		return challenge.FormatCloze
	case questions.FormatTrueFalse:
		return challenge.FormatTrueFalse
	}
	return challenge.FormatOpen
}

// topicQuestions returns an auto-checked Question for each Claim or Link
// item of a run of topic, at the tier its Knowledge Level calls for, as the
// Daily Review does. A
// usable Question of any auto-checked format already in the pool comes
// first. The rest are made in batches: first in a preferred format that
// rotates over the run (so a run mixes formats), then as a cloze and then
// as a true statement, both derived without the LLM, so a failing LLM still
// leaves a playable run. A nil entry means no Question could be made.
//
// A Link item's Questions (M8) are derived (linkQuestion), so the pool is
// not searched first:
// the derived Question is the one in the pool when the relation is
// unchanged, and a pool Question about an older relation is never asked.
// The cloze round asks a Link item "which Note completes this sentence?",
// with the Topic's other Notes as options.
func (w *Workspace) topicQuestions(ctx context.Context, topic string, claimIDs []string) ([]*questions.Question, error) {
	w.rv.mu.Lock()
	defer w.rv.mu.Unlock()
	db := w.cache.DB()
	out := make([]*questions.Question, len(claimIDs))
	preferred := func(i int) questions.Format { return autoFormats[i%len(autoFormats)] }
	for i, id := range claimIDs {
		if links.IsItemID(id) {
			continue
		}
		card, err := projection.CardOf(ctx, db, id)
		if err != nil {
			return nil, err
		}
		pool, err := projection.QuestionPool(ctx, db, id)
		if err != nil {
			return nil, err
		}
		tier := questions.TierFor(review.LevelOf(card))
		for k := range autoFormats {
			f := autoFormats[(i+k)%len(autoFormats)]
			if q, ok := questions.Select(pool, questions.Want{Format: f, Tier: tier}); ok {
				out[i] = &q
				break
			}
		}
	}
	var lastErr error
	for _, round := range []func(int) questions.Format{
		preferred,
		func(int) questions.Format { return questions.FormatCloze },
		func(int) questions.Format { return questions.FormatTrueFalse },
	} {
		var (
			reqs []QuestionRequest
			idx  []int
		)
		for i, q := range out {
			if q == nil {
				reqs, idx = append(reqs, QuestionRequest{ClaimID: claimIDs[i], Format: round(i), Topic: topic}), append(idx, i)
			}
		}
		if len(reqs) == 0 {
			return out, nil
		}
		qs, err := w.questionsFor(ctx, reqs)
		if err != nil {
			// Generation failed; the derived formats come next.
			lastErr = err
			continue
		}
		for j, q := range qs {
			if q != nil && challengeFormat(q.Format).AutoChecked() {
				out[idx[j]] = q
			}
		}
	}
	return out, lastErr
}

// AnswerChallenge answers the Question at position pos of a run. The
// server times the answer from the run's start: an answer after the time
// budget is not recorded and ends the run as a timeout. The last answer in
// time completes the run. An answer to a position already answered, or to
// a run that has ended, changes nothing.
func (w *Workspace) AnswerChallenge(ctx context.Context, runID string, pos int, resp questions.Response) (ChallengeRun, error) {
	w.ch.mu.Lock()
	defer w.ch.mu.Unlock()
	r, err := w.loadRun(ctx, runID)
	if err != nil {
		return ChallengeRun{}, err
	}
	if r.Finished() {
		return w.challengeRun(ctx, runID)
	}
	if !w.ch.live[runID] {
		if err := w.endRun(ctx, r, true); err != nil {
			return ChallengeRun{}, err
		}
		return w.challengeRun(ctx, runID)
	}
	live, err := r.Run()
	if err != nil {
		return ChallengeRun{}, err
	}
	if pos != len(r.Answers) || pos >= len(r.Items) {
		return w.challengeRun(ctx, runID)
	}
	at := w.rv.now().Sub(r.StartedAt)
	if n := len(r.Answers); n > 0 {
		// The clock went backwards; never time an answer before the last.
		at = max(at, r.Answers[n-1].At)
	}
	item := r.Items[pos]
	// The answer is checked against the options in the order the run
	// showed them.
	q, err := w.shownQuestion(ctx, r.Seed, item.QuestionID)
	if err != nil {
		return ChallengeRun{}, err
	}
	correct := q.ID != "" && questions.Check(q.Question, resp)
	switch err := live.Answer(correct, at); {
	case errors.Is(err, challenge.ErrTimeUp):
		if err := w.finish(ctx, r, live, false); err != nil {
			return ChallengeRun{}, err
		}
		return w.challengeRun(ctx, runID)
	case err != nil:
		return ChallengeRun{}, err
	}
	if _, err := record(ctx, w, challenge.AnsweredKind, challenge.Answered{
		RunID: runID, Position: pos, ClaimID: item.ClaimID, QuestionID: item.QuestionID,
		Response: describeResponse(q.Question, resp), Correct: correct, At: at,
	}); err != nil {
		return ChallengeRun{}, err
	}
	verdict := review.Wrong
	if correct {
		verdict = review.Correct
	}
	src := reread.Source{Kind: reread.SourceChallenge, Topic: r.Challenge.Topic, Level: int(r.Challenge.Level)}
	if err := w.answeredReread(ctx, src, item.ClaimID, item.QuestionID, describeResponse(q.Question, resp), "", verdict); err != nil {
		return ChallengeRun{}, err
	}
	if live.Status == challenge.StatusCompleted {
		if err := w.finish(ctx, r, live, false); err != nil {
			return ChallengeRun{}, err
		}
	}
	return w.challengeRun(ctx, runID)
}

// describeResponse says what the user answered, for the outcome screen.
func describeResponse(q questions.Question, r questions.Response) string {
	switch {
	case q.Format == questions.FormatMultipleChoice || (q.Format == questions.FormatCloze && len(q.Options) > 0):
		if r.Choice >= 0 && r.Choice < len(q.Options) {
			return q.Options[r.Choice]
		}
		return ""
	case q.Format == questions.FormatTrueFalse:
		if r.True {
			return "Verdadeiro"
		}
		return "Falso"
	}
	return r.Text
}

// ChallengeRun returns a run. Looking at a run in progress ends it when it
// is over (see OpenChallenge).
func (w *Workspace) ChallengeRun(ctx context.Context, runID string) (ChallengeRun, error) {
	w.ch.mu.Lock()
	defer w.ch.mu.Unlock()
	r, err := w.loadRun(ctx, runID)
	if err != nil {
		return ChallengeRun{}, err
	}
	if err := w.settle(ctx, r); err != nil {
		return ChallengeRun{}, err
	}
	return w.challengeRun(ctx, runID)
}

// AbandonChallenge ends a run the user left as a timeout. A run that has
// already ended is returned as it is.
func (w *Workspace) AbandonChallenge(ctx context.Context, runID string) (ChallengeRun, error) {
	w.ch.mu.Lock()
	defer w.ch.mu.Unlock()
	r, err := w.loadRun(ctx, runID)
	if err != nil {
		return ChallengeRun{}, err
	}
	if !r.Finished() {
		if err := w.endRun(ctx, r, true); err != nil {
			return ChallengeRun{}, err
		}
	}
	return w.challengeRun(ctx, runID)
}

// CoinBalance returns the Coins the user holds.
func (w *Workspace) CoinBalance(ctx context.Context) (int, error) {
	return projection.CoinBalance(ctx, w.cache.DB())
}

func (w *Workspace) loadRun(ctx context.Context, id string) (projection.ChallengeRun, error) {
	r, ok, err := projection.ChallengeRunByID(ctx, w.cache.DB(), id)
	if err != nil {
		return r, err
	}
	if !ok {
		return r, fmt.Errorf("run %s: %w", id, ErrUnknownRun)
	}
	return r, nil
}

func (w *Workspace) challengeRun(ctx context.Context, id string) (ChallengeRun, error) {
	r, err := w.loadRun(ctx, id)
	if err != nil {
		return ChallengeRun{}, err
	}
	out := ChallengeRun{ChallengeRun: r, Questions: make([]questions.Stored, len(r.Items))}
	for i, it := range r.Items {
		if out.Questions[i], err = w.shownQuestion(ctx, r.Seed, it.QuestionID); err != nil {
			return out, err
		}
	}
	if !r.Finished() {
		live, err := r.Run()
		if err != nil {
			return out, err
		}
		out.Remaining, out.Combo = live.Remaining(w.rv.now().Sub(r.StartedAt)), live.Combo()
		return out, nil
	}
	if r.Outcome != nil {
		out.Combo = r.Outcome.Combo
	}
	topics, err := w.topicChallenges(ctx)
	if err != nil {
		return out, err
	}
	for _, tc := range topics {
		if tc.Topic == r.Challenge.Topic {
			out.Levels = tc.Levels
			if r.Challenge.Kind == challenge.KindConnection {
				out.Levels = tc.Connection
			}
		}
	}
	return out, nil
}

// settleRuns ends every run in progress that is over.
func (w *Workspace) settleRuns(ctx context.Context) error {
	open, err := projection.OpenChallengeRuns(ctx, w.cache.DB())
	if err != nil {
		return err
	}
	for _, id := range open {
		r, err := w.loadRun(ctx, id)
		if err != nil {
			return err
		}
		if err := w.settle(ctx, r); err != nil {
			return err
		}
	}
	return nil
}

// settle ends a run in progress that is over: past its time budget, or
// left open by an app instance that closed.
func (w *Workspace) settle(ctx context.Context, r projection.ChallengeRun) error {
	switch {
	case r.Finished():
		return nil
	case !w.ch.live[r.ID]:
		return w.endRun(ctx, r, true)
	case w.rv.now().Sub(r.StartedAt) > r.Budget:
		return w.endRun(ctx, r, false)
	}
	return nil
}

// endRun ends a run in progress as a timeout.
func (w *Workspace) endRun(ctx context.Context, r projection.ChallengeRun, abandoned bool) error {
	live, err := r.Run()
	if err != nil {
		return err
	}
	return w.finish(ctx, r, live, abandoned)
}

// finish records the end of a run: one challenge.finished with its
// Outcome, the "Impecável" condition when it is met, and a Recheck on the
// Claim of each wrong answer. The run's Reward (XP, Coins, record, unlock)
// is not recorded: the projection derives it from the Outcome, so it is
// read back from the run after the append and the outcome screen shows
// what the ledger holds. A run still in progress ends as a timeout. A
// Challenge never changes FSRS schedules: none of these events is a Daily
// Review answer.
func (w *Workspace) finish(ctx context.Context, r projection.ChallengeRun, live challenge.Run, abandoned bool) error {
	if live.Status == challenge.StatusInProgress {
		if err := live.Timeout(); err != nil {
			return err
		}
	}
	o, err := live.Outcome()
	if err != nil {
		return err
	}
	day := string(w.rv.today())
	if _, err := record(ctx, w, challenge.FinishedKind, challenge.Finished{RunID: r.ID, Day: day, Outcome: o, Abandoned: abandoned}); err != nil {
		return err
	}
	delete(w.ch.live, r.ID)
	if challenge.EarnsImpecavel(o) {
		if _, err := record(ctx, w, challenge.ImpecavelMetKind, challenge.ImpecavelMet{RunID: r.ID, Challenge: o.Challenge}); err != nil {
			return err
		}
	}
	claimOf := make(map[string]string, len(r.Items))
	for _, it := range r.Items {
		claimOf[it.QuestionID] = it.ClaimID
	}
	db := w.cache.DB()
	for _, qid := range o.Rechecks {
		// The Recheck goes to the Claim the Question's Claim continues as
		// (it may have been matched during the run). A Question purged
		// with its Claim meanwhile leaves nothing to recheck.
		if _, ok, err := projection.QuestionByID(ctx, db, qid); err != nil || !ok {
			if err != nil {
				return err
			}
			continue
		}
		claimID, err := projection.CanonicalClaim(ctx, db, claimOf[qid])
		if err != nil {
			return err
		}
		if err := w.FlagRecheck(ctx, claimID, qid, RecheckSourceChallenge); err != nil {
			return err
		}
	}
	return nil
}

// ImpecavelRuns returns the runs that met the "Impecável" condition, for
// the Achievements (M9).
func (w *Workspace) ImpecavelRuns(ctx context.Context) ([]string, error) {
	return projection.ImpecavelRuns(ctx, w.cache.DB())
}
