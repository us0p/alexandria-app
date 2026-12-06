package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/embed"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/noteedit"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/review"
)

// ContinuityConfig sets up Claim continuity (M7): embeddings, matching new
// Claims to older ones and Contradiction detection. Its zero value leaves
// it off (NewEmbedder nil); without the model it degrades to no matching and no
// Contradictions, with ErrModelMissing as the reason.
type ContinuityConfig struct {
	// NewEmbedder loads the embedding model. It is called in the
	// background, and again after ReloadModel; an error (the model is not
	// downloaded) turns matching off until then. When the Embedder is an
	// io.Closer it is closed with the workspace.
	NewEmbedder func() (embed.Embedder, error)
	// Model names the embedding model in the vector cache and in events;
	// it defaults to embed.ModelID.
	Model string
	// StorePath is the vector cache file; it defaults to
	// embed.StorePath(CacheDir).
	StorePath string
	// NewJudge builds the Contradiction judge from the current settings.
	// Nil turns Contradiction detection off.
	NewJudge func(ctx context.Context) (claims.Judge, error)
	// ContradictionsPerDay caps the pairs judged per day; it defaults to
	// DefaultContradictionsPerDay.
	ContradictionsPerDay int
	// Recheck is how long the worker waits before looking for work again
	// when nothing woke it. Defaults to a minute.
	Recheck time.Duration
	// Log reports failures; nil discards them.
	Log *slog.Logger
}

// DefaultContradictionsPerDay is how many pairs of Claims the LLM judges
// per day at most.
const DefaultContradictionsPerDay = 10

// ErrModelMissing explains why matching is off: the similarity model is not
// on this machine.
var ErrModelMissing = errors.New("workspace: o modelo de similaridade não está instalado")

// continuity embeds Claims one at a time in the background, matches new
// Claims to older ones and judges candidate Contradictions.
type continuity struct {
	w     *Workspace
	cfg   ContinuityConfig
	log   *slog.Logger
	store *embed.Store

	mu       sync.Mutex
	emb      embed.Embedder
	modelErr error // why emb is nil
	working  string
	judgeErr error
	// vecs caches the vectors of this session by text hash.
	vecs map[string][]float32

	wake   chan struct{}
	cancel context.CancelFunc
	done   chan struct{}
}

func newContinuity(w *Workspace, cfg ContinuityConfig, cacheDir string) (*continuity, error) {
	if cfg.Model == "" {
		cfg.Model = embed.ModelID
	}
	if cfg.StorePath == "" {
		cfg.StorePath = embed.StorePath(cacheDir)
	}
	if cfg.ContradictionsPerDay <= 0 {
		cfg.ContradictionsPerDay = DefaultContradictionsPerDay
	}
	if cfg.Recheck <= 0 {
		cfg.Recheck = time.Minute
	}
	log := cfg.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	store, err := embed.OpenStore(context.Background(), cfg.StorePath)
	if err != nil {
		return nil, err
	}
	return &continuity{w: w, cfg: cfg, log: log, store: store, vecs: map[string][]float32{}, wake: make(chan struct{}, 1), modelErr: ErrModelMissing}, nil
}

func (c *continuity) start() {
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel, c.done = cancel, make(chan struct{})
	go c.run(ctx)
}

func (c *continuity) stop() error {
	if c.cancel != nil {
		c.cancel()
		<-c.done
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var err error
	if cl, ok := c.emb.(io.Closer); ok {
		err = cl.Close()
	}
	c.emb = nil
	return errors.Join(err, c.store.Close())
}

func (c *continuity) Wake() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *continuity) run(ctx context.Context) {
	defer close(c.done)
	c.loadModel()
	for {
		worked, err := c.step(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			c.log.Warn("claim continuity", "err", err)
		}
		if worked {
			continue
		}
		t := time.NewTimer(c.cfg.Recheck)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-c.wake:
		case <-t.C:
		}
		t.Stop()
	}
}

// loadModel loads the embedder if it is not loaded yet.
func (c *continuity) loadModel() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.emb != nil {
		return
	}
	if c.cfg.NewEmbedder == nil {
		c.modelErr = ErrModelMissing
		return
	}
	emb, err := c.cfg.NewEmbedder()
	if err != nil {
		c.modelErr = fmt.Errorf("%w: %w", ErrModelMissing, err)
		return
	}
	c.emb, c.modelErr = emb, nil
}

func (c *continuity) embedder() embed.Embedder {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.emb
}

func (c *continuity) setWorking(what string) {
	c.mu.Lock()
	c.working = what
	c.mu.Unlock()
}

// vector returns the embedding of text, from this session's memory, the
// vector cache or the model, in that order. ok is false without a model.
func (c *continuity) vector(ctx context.Context, text string) ([]float32, bool, error) {
	key := embed.TextHash(text)
	c.mu.Lock()
	v, ok := c.vecs[key]
	emb := c.emb
	c.mu.Unlock()
	if ok {
		return v, true, nil
	}
	if emb == nil {
		return nil, false, nil
	}
	v, ok, err := c.store.Get(ctx, c.cfg.Model, text)
	if err != nil {
		return nil, false, err
	}
	if !ok {
		// One text per call: int8 batching changes the vectors.
		out, err := emb.Embed(ctx, []string{text})
		if err != nil {
			return nil, false, err
		}
		v = out[0]
		if err := c.store.Put(ctx, c.cfg.Model, text, v); err != nil {
			return nil, false, err
		}
	}
	c.mu.Lock()
	c.vecs[key] = v
	c.mu.Unlock()
	return v, true, nil
}

// step does one round of work: embed what is missing, match the Claims
// that were not matched yet, then judge candidate Contradictions. It
// reports whether it recorded anything.
func (c *continuity) step(ctx context.Context) (bool, error) {
	c.loadModel()
	if c.embedder() == nil {
		return false, nil
	}
	defer c.setWorking("")
	live, err := projection.LiveClaims(ctx, c.w.cache.DB())
	if err != nil {
		return false, err
	}
	c.setWorking("embedding")
	vecs := make(map[string][]float32, len(live))
	for _, cl := range live {
		v, ok, err := c.vector(ctx, cl.Text)
		if err != nil || !ok {
			return false, err
		}
		vecs[cl.ID] = v
	}
	c.setWorking("matching")
	matched, err := c.match(ctx, live, vecs)
	if err != nil || matched {
		return matched, err
	}
	c.setWorking("contradictions")
	return c.contradictions(ctx, live, vecs)
}

// Matchings decides, in extraction order, the tier of every active Claim
// that has not gone through matching, against the Claims extracted before
// it (active and Retired) except its own Note version's. A Claim merged
// into an older one leaves the candidates, and a Retired Claim it restores
// takes its text and source, as the projection will do. An old Claim that
// a new Claim already inherited (projection.ClaimState Inherited), here
// or in the log, is no longer a candidate: continuity is one-to-one.
func Matchings(live []projection.ClaimState, vecs map[string][]float32, model string) []claims.Matching {
	var out []claims.Matching
	gone := map[string]bool{}
	state := slices.Clone(live)
	index := map[string]int{}
	for i, cl := range state {
		index[cl.ID] = i
	}
	for _, cl := range state {
		if cl.Matched || cl.Retired || gone[cl.ID] {
			continue
		}
		var cands []claims.Candidate
		for _, o := range state {
			if o.Seq >= cl.Seq || gone[o.ID] || o.Inherited || (o.NotePath == cl.NotePath && o.OriginHash == cl.OriginHash) {
				continue
			}
			cands = append(cands, claims.Candidate{ID: o.ID, Vec: vecs[o.ID]})
		}
		m := claims.Matching{ClaimID: cl.ID, Tier: claims.TierNew, Model: model}
		if best, sim, ok := claims.Nearest(vecs[cl.ID], cands, embed.Cosine); ok {
			m.OldClaimID, m.Similarity, m.Tier = best.ID, sim, claims.TierOf(sim)
			old := state[index[best.ID]]
			// The LLM just said this Note no longer supports the old
			// Claim: embeddings cannot overrule it.
			if m.Tier == claims.TierSame && old.Retired && old.RetireReason == claims.ReasonFailedRevalidation &&
				old.NotePath == cl.NotePath && old.RetiredHash == cl.NoteHash {
				m.Tier, m.Downgraded = claims.TierConfirm, true
			}
			if m.Tier == claims.TierSame {
				gone[cl.ID] = true
				inherited := &state[index[best.ID]]
				inherited.Inherited = true
				if old.Retired {
					inherited.Retired, inherited.Claim = false, withID(cl.Claim, old.ID)
					vecs[old.ID] = vecs[cl.ID]
				}
			}
		}
		out = append(out, m)
	}
	return out
}

func withID(c claims.Claim, id string) claims.Claim {
	c.ID = id
	return c
}

// matchBatch is how many matchings are recorded per projection.
const matchBatch = 100

func (c *continuity) match(ctx context.Context, live []projection.ClaimState, vecs map[string][]float32) (bool, error) {
	ms := Matchings(live, vecs, c.cfg.Model)
	if len(ms) == 0 {
		return false, nil
	}
	c.w.writeMu.Lock()
	defer c.w.writeMu.Unlock()
	for start := 0; start < len(ms); start += matchBatch {
		var drafts []eventlog.Draft
		for _, m := range ms[start:min(start+matchBatch, len(ms))] {
			if err := draft(claims.MatchingKind, m, &drafts); err != nil {
				return false, err
			}
		}
		if err := c.w.record(ctx, drafts...); err != nil {
			return false, err
		}
	}
	return true, nil
}

// ContradictionPair is a candidate pair: two active Claims from different
// Notes, close enough to be worth judging.
type ContradictionPair struct {
	A, B       projection.ClaimState
	Similarity float64
}

// ContradictionCandidates returns the pairs of active Claims from different
// Notes whose similarity reaches claims.ContradictionCandidate and whose
// current version (claims.PairKey) was not judged yet, the most similar
// first.
func ContradictionCandidates(live []projection.ClaimState, vecs map[string][]float32, judged map[string]bool) []ContradictionPair {
	var active []projection.ClaimState
	for _, cl := range live {
		if !cl.Retired {
			active = append(active, cl)
		}
	}
	var out []ContradictionPair
	for i, a := range active {
		for _, b := range active[i+1:] {
			if a.NotePath == b.NotePath {
				continue
			}
			sim := float64(embed.Cosine(vecs[a.ID], vecs[b.ID]))
			if sim < claims.ContradictionCandidate || judged[claims.PairKey(a.Claim, b.Claim)] {
				continue
			}
			out = append(out, ContradictionPair{A: a, B: b, Similarity: sim})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Similarity > out[j].Similarity })
	return out
}

func (c *continuity) contradictions(ctx context.Context, live []projection.ClaimState, vecs map[string][]float32) (bool, error) {
	if c.cfg.NewJudge == nil {
		return false, nil
	}
	db := c.w.cache.DB()
	judgedRows, err := projection.Contradictions(ctx, db)
	if err != nil {
		return false, err
	}
	now := c.w.now().Now()
	loc := c.w.rv.cfg.Location
	dayStart := review.DayOf(now, loc).Start(loc)
	judged, today := map[string]bool{}, 0
	for _, j := range judgedRows {
		judged[j.Key] = true
		if !j.At.Before(dayStart) {
			today++
		}
	}
	left := c.cfg.ContradictionsPerDay - today
	if left <= 0 {
		return false, nil
	}
	pairs := ContradictionCandidates(live, vecs, judged)
	if len(pairs) == 0 {
		return false, nil
	}
	judge, err := c.cfg.NewJudge(ctx)
	if err != nil {
		c.setJudgeErr(err)
		return false, nil
	}
	judge.LLM = c.w.recordingLLM(judge.LLM)
	judge.Language = c.w.appLang(ctx)
	worked := false
	for _, p := range pairs[:min(left, len(pairs))] {
		j, err := judge.Judge(ctx, p.A.Claim, p.B.Claim, c.title(p.A.NotePath), c.title(p.B.NotePath), p.Similarity)
		if err != nil {
			c.setJudgeErr(err)
			return worked, nil
		}
		c.setJudgeErr(nil)
		c.w.writeMu.Lock()
		err = c.w.record(ctx, mustDraft(claims.ContradictionJudgedKind, j)...)
		c.w.writeMu.Unlock()
		if err != nil {
			return worked, err
		}
		worked = true
		if j.Contradicts {
			c.proposeFix(ctx, p, j)
		}
	}
	return worked, nil
}

func (c *continuity) setJudgeErr(err error) {
	c.mu.Lock()
	c.judgeErr = err
	c.mu.Unlock()
}

func mustDraft[T any](k eventlog.Kind[T], payload T) []eventlog.Draft {
	var out []eventlog.Draft
	if err := draft(k, payload, &out); err != nil {
		return nil
	}
	return out
}

func (c *continuity) title(path string) string {
	snap, _ := c.w.Applied()
	for _, n := range snap.Notes {
		if n.Path == path {
			return n.DisplayTitle()
		}
	}
	return path
}

// proposeFix proposes a correcting Note Edit for a confirmed Contradiction:
// on the Claim the judge said is wrong, or else the more recent one.
func (c *continuity) proposeFix(ctx context.Context, p ContradictionPair, j claims.ContradictionJudged) {
	wrong, other := p.A, p.B
	if p.A.ID != j.ClaimA {
		wrong, other = p.B, p.A
	}
	switch {
	case j.Wrong == "b":
		wrong, other = other, wrong
	case j.Wrong == "" && wrong.Seq < other.Seq:
		wrong, other = other, wrong
	}
	comment := fmt.Sprintf("Contradição com «%s» (%s): %s", other.Text, other.NotePath, j.Explanation)
	if _, err := c.w.proposeCorrection(ctx, wrong.Claim, comment, contradictionPrefix, noteedit.SourceContradiction, nil); err != nil {
		c.log.Warn("propose correction for a contradiction", "claim", wrong.ID, "err", err)
	}
}

// dropKnown drops new statements that match, by embedding, a Claim the Note
// already keeps. Without the model it does nothing: ExtractNew already
// dropped exact repeats.
func (w *Workspace) dropKnown(ctx context.Context, res *claims.Result, known []string) {
	if w.cont == nil || w.cont.embedder() == nil {
		return
	}
	var kv [][]float32
	for _, k := range known {
		v, ok, err := w.cont.vector(ctx, k)
		if err != nil || !ok {
			return
		}
		kv = append(kv, v)
	}
	res.DropWhere(claims.DropKnown, func(cl claims.Claim) bool {
		v, ok, err := w.cont.vector(ctx, cl.Text)
		if err != nil || !ok {
			return false
		}
		for _, k := range kv {
			if float64(embed.Cosine(v, k)) >= claims.MatchSame {
				return true
			}
		}
		return false
	})
}

func (w *Workspace) wakeContinuity() {
	if w.cont != nil {
		w.cont.Wake()
	}
}

// ContinuityStatus is what the Continuidade screen says about matching.
type ContinuityStatus struct {
	// Enabled is false when the workspace runs without continuity.
	Enabled bool
	// ModelReady is true when the similarity model is loaded; otherwise
	// ModelErr says why matching and Contradictions are off.
	ModelReady bool
	ModelErr   error
	// Working is "embedding", "matching", "contradictions" or "".
	Working string
	// JudgeErr is why judging Contradictions is paused, or nil.
	JudgeErr error
	// Pending counts the matches waiting for the user.
	Pending int
}

// Continuity returns the state of matching.
func (w *Workspace) Continuity(ctx context.Context) (ContinuityStatus, error) {
	if w.cont == nil {
		return ContinuityStatus{ModelErr: ErrModelMissing}, nil
	}
	c := w.cont
	c.mu.Lock()
	st := ContinuityStatus{Enabled: true, ModelReady: c.emb != nil, ModelErr: c.modelErr, Working: c.working, JudgeErr: c.judgeErr}
	c.mu.Unlock()
	ps, err := projection.PendingMatches(ctx, w.cache.DB())
	st.Pending = len(ps)
	return st, err
}

// ReloadModel tries to load the similarity model again, after it was
// downloaded.
func (w *Workspace) ReloadModel() {
	if w.cont != nil {
		w.cont.Wake()
	}
}

// MatchProposals returns the matches waiting for the user to confirm.
func (w *Workspace) MatchProposals(ctx context.Context) ([]projection.MatchProposal, error) {
	return projection.PendingMatches(ctx, w.cache.DB())
}

// MatchDecision is the user's answer to one proposed match.
type MatchDecision struct {
	ClaimID string
	Accept  bool
}

// ResolveMatches records the user's decisions on proposed matches. Accepted
// ones make the new Claim continue as the old one, restoring it when it was
// Retired. Decisions on Claims with no pending proposal are ignored. It
// returns how many it recorded.
func (w *Workspace) ResolveMatches(ctx context.Context, ds []MatchDecision) (int, error) {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	pending, err := projection.PendingMatches(ctx, w.cache.DB())
	if err != nil {
		return 0, err
	}
	old := map[string]string{}
	for _, p := range pending {
		old[p.New.ID] = p.Old.ID
	}
	var drafts []eventlog.Draft
	for _, d := range ds {
		o, ok := old[d.ClaimID]
		if !ok {
			continue
		}
		delete(old, d.ClaimID)
		if err := draft(claims.MatchResolvedKind, claims.MatchResolved{ClaimID: d.ClaimID, OldClaimID: o, Accept: d.Accept}, &drafts); err != nil {
			return 0, err
		}
	}
	return len(drafts), w.record(ctx, drafts...)
}

// RetiredClaims returns the Retired Claims and their Questions, the most
// recently retired first.
func (w *Workspace) RetiredClaims(ctx context.Context) ([]projection.RetiredClaim, error) {
	return projection.RetiredClaims(ctx, w.cache.DB())
}

// NoTopic groups the Retired Claims of Notes without Topics.
const NoTopic = ""

// Purge permanently deletes Retired Claims and their Questions: the ones
// with these ids, and every one of the topics given (NoTopic for Notes
// without Topics). Ids of Claims that are not Retired are ignored. It
// returns how many Claims it purged.
func (w *Workspace) Purge(ctx context.Context, ids, topics []string) (int, error) {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	retired, err := projection.RetiredClaims(ctx, w.cache.DB())
	if err != nil {
		return 0, err
	}
	var purge []string
	for _, r := range retired {
		match := slices.Contains(ids, r.ID)
		for _, t := range topics {
			if (t == NoTopic && len(r.Note.Topics) == 0) || slices.Contains(r.Note.Topics, t) {
				match = true
			}
		}
		if match {
			purge = append(purge, r.ID)
		}
	}
	if len(purge) == 0 {
		return 0, nil
	}
	var drafts []eventlog.Draft
	if err := draft(claims.PurgedKind, claims.Purged{ClaimIDs: purge}, &drafts); err != nil {
		return 0, err
	}
	return len(purge), w.record(ctx, drafts...)
}
