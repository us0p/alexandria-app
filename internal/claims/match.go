package claims

import (
	"github.com/us0p/alexandria-app/internal/eventlog"
)

// Matching thresholds on the cosine similarity of two Claims' embeddings
// (embed.ModelID). They were calibrated on real Claims of the author's
// Library: see docs/research/claim-matching-calibration.md.
const (
	// MatchSame and above: the new Claim states the same fact as the old
	// one and inherits its identity automatically. The plan started at
	// 0.80, but real Claims stating different facts in the same shape
	// ("A Kilobyte is 1024 Bytes" / "A Megabyte is 1024 Kilobytes") score
	// up to 0.90, so anything below goes to the user.
	MatchSame = 0.90
	// MatchConfirm up to MatchSame: probably the same fact, but embeddings
	// cannot tell a fact from its contradiction, and rewordings (0.84 and
	// up) overlap sibling facts of one Note (0.90), so the user confirms.
	// Below it the Claim is new: different facts sit there (0.58 for
	// "A Byte is 8 bits" / "The binary system uses Bits").
	MatchConfirm = 0.80
	// ContradictionCandidate and above: two active Claims from different
	// Notes are close enough to be worth asking the LLM whether they
	// contradict each other.
	ContradictionCandidate = 0.60
)

// MatchTier is how close a new Claim is to its nearest older Claim.
type MatchTier string

// The match tiers.
const (
	// TierSame: the new Claim inherits the old Claim's identity.
	TierSame MatchTier = "same"
	// TierConfirm: the user decides whether they are the same.
	TierConfirm MatchTier = "confirm"
	// TierNew: a new Claim.
	TierNew MatchTier = "new"
)

// TierOf returns the tier of a similarity.
func TierOf(similarity float64) MatchTier {
	switch {
	case similarity >= MatchSame:
		return TierSame
	case similarity >= MatchConfirm:
		return TierConfirm
	}
	return TierNew
}

// Matching records the outcome of comparing a new Claim with every older
// Claim, active and Retired. With TierSame the new Claim (ClaimID) becomes
// the old one (OldClaimID): the projection makes them one knowledge item,
// so the old card, answers and Question Pool continue, and a Retired old
// Claim is restored at the new Claim's source. With TierConfirm the pair
// waits for MatchResolved. With TierNew OldClaimID is the nearest Claim, or
// "" when there was none.
type Matching struct {
	ClaimID    string    `json:"claimId"`
	OldClaimID string    `json:"oldClaimId,omitempty"`
	Similarity float64   `json:"similarity"`
	Tier       MatchTier `json:"tier"`
	// Model is the embedding model (embed.ModelID).
	Model string `json:"model"`
	// Downgraded is true when the similarity was TierSame but the old
	// Claim had just failed Revalidation against the new Claim's Note: the
	// LLM said the text no longer supports it, so the user decides.
	Downgraded bool `json:"downgraded,omitempty"`
}

// MatchResolved records the user's decision on a TierConfirm Matching.
type MatchResolved struct {
	ClaimID    string `json:"claimId"`
	OldClaimID string `json:"oldClaimId"`
	Accept     bool   `json:"accept"`
}

// Purged records that the user permanently deleted Retired Claims and
// their Questions.
type Purged struct {
	ClaimIDs []string `json:"claimIds"`
}

// The continuity events.
var (
	MatchingKind      = eventlog.NewKind[Matching]("claim.matching", 1)
	MatchResolvedKind = eventlog.NewKind[MatchResolved]("claim.match_resolved", 1)
	PurgedKind        = eventlog.NewKind[Purged]("claim.purged", 1)
)

// Candidate is an older Claim a new one may match.
type Candidate struct {
	ID  string
	Vec []float32
}

// Nearest returns the candidate most similar to v under sim, and the
// similarity. ok is false when there is no candidate. Ties go to the
// earlier candidate.
func Nearest(v []float32, cands []Candidate, sim func(a, b []float32) float32) (best Candidate, similarity float64, ok bool) {
	for _, c := range cands {
		s := float64(sim(v, c.Vec))
		if !ok || s > similarity {
			best, similarity, ok = c, s, true
		}
	}
	return best, similarity, ok
}
