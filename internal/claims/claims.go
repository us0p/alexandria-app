// Package claims extracts Claims from Notes and decides when they retire.
//
// A Claim is an atomic statement of fact from one Note version, traceable to
// the exact passage it came from (ADR 0002). Extraction sends the Note with
// numbered lines and asks the LLM for statements and the line range each
// rests on. The app takes the quote from those lines itself, so it is always
// exact, and keeps only the Claims whose range is valid and whose lines
// lexically support the statement (the grounding check).
//
// The package is pure: the LLM comes in as an llm.Provider, and the facts it
// produces are returned as event payloads for the caller to record.
package claims

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"

	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/llm"
)

// Claim is one atomic statement of fact extracted from a Note version.
type Claim struct {
	ID string `json:"id"`
	// NotePath, NoteID and NoteHash identify the Note version: the Note by
	// path and id, the version by content hash.
	NotePath string `json:"notePath"`
	NoteID   string `json:"noteId,omitempty"`
	NoteHash string `json:"noteHash"`
	// Text is the self-contained statement, in the Note's language.
	Text string `json:"text"`
	// Quote is the exact passage of the Note body the statement rests on:
	// lines StartLine to EndLine of the body, counting from 1.
	Quote     string `json:"quote"`
	StartLine int    `json:"startLine,omitempty"`
	EndLine   int    `json:"endLine,omitempty"`
	// Section is the heading of the section the quote is in.
	Section string `json:"section,omitempty"`
	// PromptVersion and Model say how the Claim was extracted.
	PromptVersion int    `json:"promptVersion"`
	Model         string `json:"model,omitempty"`
}

// Retired records that a Claim no longer takes part in sessions.
type Retired struct {
	ClaimID string `json:"claimId"`
	Reason  string `json:"reason"`
}

// Retirement reasons.
const (
	// ReasonNoteChanged: the Note was edited, so its Claims for the old
	// version retire and the new version is extracted again. This is the
	// temporary rule until Revalidation (M7).
	ReasonNoteChanged = "note-changed"
	// ReasonNoteRemoved: the Note is no longer in the Library.
	ReasonNoteRemoved = "note-removed"
)

// SupersededDuplicate says why a Claim never became active: two devices
// extracted the same Note version before their logs synced, and the other
// extraction sorts first in event order (eventlog.Compare), so its Claims
// are the ones kept.
const SupersededDuplicate = "duplicate-extraction"

// NoteExtracted records that one Note version went through extraction, so
// it is not extracted again, even when it yielded no Claim.
type NoteExtracted struct {
	NotePath string `json:"notePath"`
	NoteID   string `json:"noteId,omitempty"`
	NoteHash string `json:"noteHash"`
	// Claims counts the Claims kept; Dropped counts the statements that
	// failed the grounding check, and Drops breaks it down by reason.
	Claims  int            `json:"claims"`
	Dropped int            `json:"dropped"`
	Drops   map[string]int `json:"drops,omitempty"`
	// ClaimIDs lists the Claims this extraction kept. When two devices
	// extract the same version, the projection keeps these and supersedes
	// the other Claims of the version. It is nil in records written before
	// the field existed.
	ClaimIDs      []string  `json:"claimIds"`
	PromptVersion int       `json:"promptVersion"`
	Model         string    `json:"model,omitempty"`
	Usage         llm.Usage `json:"usage"`
}

// The claim events.
var (
	ExtractedKind     = eventlog.NewKind[Claim]("claim.extracted", 1)
	RetiredKind       = eventlog.NewKind[Retired]("claim.retired", 1)
	NoteExtractedKind = eventlog.NewKind[NoteExtracted]("claim.note_extracted", 1)
)

// claimID derives a stable id from the Note version and the Claim, so the
// same extraction always yields the same ids.
func claimID(notePath, noteHash, text, quote string) string {
	h := sha256.New()
	for _, part := range []string{notePath, noteHash, strconv.Itoa(PromptVersion), text, quote} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// Active is a Claim that has not retired, as far as retirement cares.
type Active struct {
	ID       string
	NotePath string
	NoteHash string
}

// Retirements applies the temporary rule (until Revalidation in M7) to the
// current Note versions: the active Claims of a Note that changed retire
// with ReasonNoteChanged, and those of a Note that is gone retire with
// ReasonNoteRemoved. A renamed Note keeps its Claims: they follow it to the
// new path when the Scan is projected.
func Retirements(current []library.NoteFacts, active []Active) []Retired {
	hashOf := make(map[string]string, len(current))
	for _, n := range current {
		hashOf[n.Path] = n.Hash
	}
	var out []Retired
	for _, c := range active {
		hash, ok := hashOf[c.NotePath]
		switch {
		case !ok:
			out = append(out, Retired{ClaimID: c.ID, Reason: ReasonNoteRemoved})
		case hash != c.NoteHash:
			out = append(out, Retired{ClaimID: c.ID, Reason: ReasonNoteChanged})
		}
	}
	return out
}
