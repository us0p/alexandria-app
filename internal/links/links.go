// Package links turns Links between Notes into knowledge items (M8).
//
// A Link from one existing Note to another is a knowledge item when both
// Notes have at least one active Claim. A Knowledge Gap (a Link to a Note
// that does not exist) and a reference to an attachment are never one.
// The item's identity is the pair (source Note, target Note): it follows
// renames, and a Link removed from its source Note is Retired with its
// history kept.
//
// A typed Link carries its relation. An untyped one gets it inferred by the
// LLM from the lines around the Link and the Claims of both Notes (Inferrer),
// again whenever either Note version changes.
//
// Each item has its own FSRS card. Its Questions are derived here without
// the LLM: an open Question for the Daily Review, and three auto-checked
// formats for the Connection Challenge.
//
// The package is pure: the LLM comes in as an llm.Provider, and the facts it
// produces are returned as event payloads for the caller to record.
package links

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/llm"
)

// IDPrefix starts the id of every Link item. Link items share the Question
// Pools, answers, cards and Recheck flags of Claims, keyed by the same
// column, and the prefix tells them apart from Claim ids (UUIDs).
const IDPrefix = "link:"

// IsItemID reports whether id names a Link item rather than a Claim.
func IsItemID(id string) bool { return strings.HasPrefix(id, IDPrefix) }

// NewItemID derives the id of the Link item from source to target. Each
// Note is keyed by its id when it has one, by its path otherwise, so two
// devices that observe the same Link give it the same id.
func NewItemID(sourcePath, sourceID, targetPath, targetID string) string {
	key := func(path, id string) string {
		if id != "" {
			return "id:" + id
		}
		return "path:" + path
	}
	h := sha256.New()
	for _, part := range []string{key(sourcePath, sourceID), key(targetPath, targetID)} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return IDPrefix + hex.EncodeToString(h.Sum(nil)[:16])
}

// Relation is how the source Note of a Link relates to its target.
type Relation string

// The relations: the four Link types, and "related" when none fits.
const (
	RelationDependsOn Relation = "depends-on"
	RelationContrasts Relation = "contrasts"
	RelationExpands   Relation = "expands"
	RelationExampleOf Relation = "example-of"
	RelationRelated   Relation = "related"
)

// Specific lists the relations a typed Link may declare, in a fixed order.
var Specific = [...]Relation{RelationDependsOn, RelationContrasts, RelationExpands, RelationExampleOf}

// Valid reports whether r is a known relation.
func (r Relation) Valid() bool {
	switch r {
	case RelationDependsOn, RelationContrasts, RelationExpands, RelationExampleOf, RelationRelated:
		return true
	}
	return false
}

// RelationOf returns the relation a typed Link declares, or "" for an
// untyped one.
func RelationOf(t library.LinkType) Relation {
	if t == library.LinkUntyped {
		return ""
	}
	return Relation(t)
}

// Verb is the Portuguese phrase that joins the two Notes: "Recursão
// depende de Stack".
func (r Relation) Verb() string {
	switch r {
	case RelationDependsOn:
		return "depende de"
	case RelationContrasts:
		return "contrasta com"
	case RelationExpands:
		return "expande"
	case RelationExampleOf:
		return "é exemplo de"
	default:
		return "se relaciona com"
	}
}

// Sentence states the relation between two Notes by title.
func (r Relation) Sentence(source, target string) string {
	return source + " " + r.Verb() + " " + target
}

// Recorded records a Link item: when it is first observed, when its type or
// the ids of its Notes change, and when a Link that was Retired comes back.
// Its paths are the Notes' paths at that time; the projection follows later
// renames.
type Recorded struct {
	ItemID   string           `json:"itemId"`
	Source   string           `json:"source"`
	SourceID string           `json:"sourceId,omitempty"`
	Target   string           `json:"target"`
	TargetID string           `json:"targetId,omitempty"`
	Type     library.LinkType `json:"type,omitempty"`
}

// Retired records that a Link item no longer takes part in sessions. Its
// card, answers and Questions are kept.
type Retired struct {
	ItemID string `json:"itemId"`
	Reason string `json:"reason"`
}

// Retirement reasons.
const (
	// ReasonLinkRemoved: the source Note no longer links to the target.
	ReasonLinkRemoved = "link-removed"
	// ReasonNoteRemoved: the source or the target Note is gone.
	ReasonNoteRemoved = "note-removed"
)

// Inferred records the relation the LLM inferred for an untyped Link from
// one version of each Note. Only the first inference of a pair of versions
// counts.
type Inferred struct {
	ItemID     string   `json:"itemId"`
	SourceHash string   `json:"sourceHash"`
	TargetHash string   `json:"targetHash"`
	Relation   Relation `json:"relation"`
	// Rationale is one sentence, in Brazilian Portuguese, grounded in the
	// lines around the Link.
	Rationale     string    `json:"rationale"`
	PromptVersion int       `json:"promptVersion"`
	Model         string    `json:"model,omitempty"`
	Usage         llm.Usage `json:"usage"`
}

// The Link item events.
var (
	RecordedKind = eventlog.NewKind[Recorded]("link.recorded", 1)
	RetiredKind  = eventlog.NewKind[Retired]("link.retired", 1)
	InferredKind = eventlog.NewKind[Inferred]("link.relation_inferred", 1)
)
