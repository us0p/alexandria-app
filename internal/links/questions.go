package links

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"slices"
	"strings"

	"github.com/us0p/alexandria-app/internal/questions"
)

// Subject is what the Questions about one Link item are about: the two
// Notes by title and how they relate.
type Subject struct {
	ItemID string
	Source string
	Target string
	// Relation is the typed or inferred relation; Rationale, for an
	// inferred one, says why it holds.
	Relation  Relation
	Rationale string
}

// Statement is the relation in words, with its rationale: the expected
// answer of the open Question and what a Correction checks against.
func (s Subject) Statement() string {
	out := s.Relation.Sentence(s.Source, s.Target) + "."
	if s.Rationale != "" {
		out += " " + s.Rationale
	}
	return out
}

// Open is the Question asked about a Link item in the Daily Review: how the
// two Notes relate, answered in the user's own words and corrected by the
// LLM. It is derived without the LLM; its wording follows the tier.
func Open(s Subject, tier questions.Tier) questions.Question {
	var prompt string
	switch tier {
	case questions.TierMechanism:
		prompt = "Qual é a relação entre " + s.Source + " e " + s.Target + ", e por que ela vale?"
	case questions.TierApplication:
		prompt = "Explique como " + s.Source + " se relaciona com " + s.Target + " e o que se perde ao estudar uma sem a outra."
	default:
		prompt = "Como " + s.Source + " se relaciona com " + s.Target + "?"
	}
	return questions.Stamp(questions.Question{ClaimID: s.ItemID, Format: questions.FormatOpen, Tier: tier, Prompt: prompt, Answer: s.Statement()})
}

// RelationChoice is a multiple-choice Question on the relation type, its
// options the four Link types. ok is false for a "related" Link: any type
// would then be arguable.
func RelationChoice(s Subject, tier questions.Tier) (questions.Question, bool) {
	if s.Relation == RelationRelated || !s.Relation.Valid() {
		return questions.Question{}, false
	}
	q := questions.Question{ClaimID: s.ItemID, Format: questions.FormatMultipleChoice, Tier: tier}
	if tier == questions.TierDefinition {
		q.Prompt = "Qual é a relação de " + s.Source + " com " + s.Target + "?"
	} else {
		q.Prompt = "Complete com a relação mais precisa: " + s.Source + " _____ " + s.Target + "."
	}
	for i, r := range Specific {
		q.Options = append(q.Options, r.Verb())
		if r == s.Relation {
			q.Correct = i
		}
	}
	q.Answer = q.Options[q.Correct]
	return questions.Stamp(q), true
}

// Candidate is another Note of the Topic, offered as a wrong option of a
// "which Note completes this sentence?" Question.
type Candidate struct {
	Title string
	// Near is true when the Note is linked to either Note of the item: a
	// closer distractor.
	Near bool
}

// noteOptions is how many options a "which Note" Question shows.
const noteOptions = 4

// NoteChoice is a multiple-choice Question "which Note completes this
// sentence?", the wrong options taken from the other Notes of the Topic.
// At the definition tier they are Notes not linked to either Note; above
// it, Notes linked to them come first, the closer distractors. ok is false
// when the Topic has fewer than three other Notes.
func NoteChoice(s Subject, tier questions.Tier, others []Candidate) (questions.Question, bool) {
	pool := slices.Clone(others)
	pool = slices.DeleteFunc(pool, func(c Candidate) bool {
		t := strings.TrimSpace(c.Title)
		return t == "" || strings.EqualFold(t, s.Target) || strings.EqualFold(t, s.Source)
	})
	slices.SortFunc(pool, func(a, b Candidate) int { return cmp.Compare(a.Title, b.Title) })
	pool = slices.CompactFunc(pool, func(a, b Candidate) bool { return strings.EqualFold(a.Title, b.Title) })
	if len(pool) < noteOptions-1 {
		return questions.Question{}, false
	}
	wantNear := tier != questions.TierDefinition
	slices.SortStableFunc(pool, func(a, b Candidate) int {
		ra, rb := 0, 0
		if a.Near != wantNear {
			ra = 1
		}
		if b.Near != wantNear {
			rb = 1
		}
		return cmp.Or(cmp.Compare(ra, rb), cmp.Compare(spread(s.ItemID, a.Title), spread(s.ItemID, b.Title)))
	})
	options := []string{}
	for _, c := range pool[:noteOptions-1] {
		options = append(options, c.Title)
	}
	slices.Sort(options)
	at := int(spread(s.ItemID, "correct") % noteOptions)
	options = slices.Insert(options, at, s.Target)
	q := questions.Question{
		ClaimID: s.ItemID, Format: questions.FormatMultipleChoice, Tier: tier,
		Prompt:  "Qual nota completa a frase? " + s.Relation.Sentence(s.Source, "_____") + ".",
		Options: options, Correct: at, Answer: s.Target,
	}
	return questions.Stamp(q), true
}

// TrueFalse is a true/false Question on the relation: the true sentence,
// or the same sentence with another relation. The false one swaps in the
// relation most easily confused with the right one above the definition
// tier, and a clearly different one at it. ok is false for a false
// statement about a "related" Link, which no other type plainly
// contradicts.
func TrueFalse(s Subject, tier questions.Tier, truth bool) (questions.Question, bool) {
	if !s.Relation.Valid() {
		return questions.Question{}, false
	}
	stated := s.Relation
	if !truth {
		if s.Relation == RelationRelated {
			return questions.Question{}, false
		}
		stated = swap(s.Relation, tier != questions.TierDefinition)
	}
	t := truth
	q := questions.Question{
		ClaimID: s.ItemID, Format: questions.FormatTrueFalse, Tier: tier,
		Prompt: stated.Sentence(s.Source, s.Target) + ".", Answer: s.Relation.Sentence(s.Source, s.Target) + ".", Truth: &t,
	}
	return questions.Stamp(q), true
}

// swap returns the relation a false statement uses instead of r: the one
// most easily confused with it when close, a clearly different one
// otherwise.
func swap(r Relation, closeOne bool) Relation {
	near := map[Relation]Relation{
		RelationDependsOn: RelationExpands,
		RelationExpands:   RelationDependsOn,
		RelationExampleOf: RelationExpands,
		RelationContrasts: RelationExpands,
	}
	far := map[Relation]Relation{
		RelationDependsOn: RelationContrasts,
		RelationExpands:   RelationContrasts,
		RelationExampleOf: RelationContrasts,
		RelationContrasts: RelationExampleOf,
	}
	if closeOne {
		return near[r]
	}
	return far[r]
}

// spread is a stable pseudo-random number from an item and a key, so the
// same item always gets the same options in the same order.
func spread(itemID, key string) uint64 {
	h := sha256.Sum256([]byte(itemID + "\x00" + key))
	return binary.BigEndian.Uint64(h[:8])
}
