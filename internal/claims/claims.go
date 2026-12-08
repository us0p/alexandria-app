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

	"github.com/us0p/alexandria-app/internal/applang"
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
	// Text is the self-contained statement, in the App Language it was
	// written in (Language).
	Text string `json:"text"`
	// Language is the App Language Text was written in. It is empty for
	// Claims extracted before the App Language existed: their language is
	// unknown, so it matches no App Language until a Translation exists
	// (ADR 0007).
	Language applang.Language `json:"language,omitempty"`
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
	// ReasonNoteChanged: the Note was edited and its Claims retired with
	// the old version. It was the temporary rule before Revalidation (M7)
	// and is only found in older logs.
	ReasonNoteChanged = "note-changed"
	// ReasonNoteRemoved: the Note is no longer in the Library.
	ReasonNoteRemoved = "note-removed"
	// ReasonFailedRevalidation: the Note changed and its new text no
	// longer supports the Claim.
	ReasonFailedRevalidation = "failed-revalidation"
	// ReasonExcluded: an Exclusion Rule excludes the Note (ADR 0010). The stored
	// value keeps its first name, "ignored-folder", so old logs replay.
	// Unlike the others, it is undone when no rule excludes the Note any more:
	// see Restored.
	ReasonExcluded = "ignored-folder"
)

// Restored records that Claims retired with ReasonExcluded take part
// in sessions again, with their history, because no rule excludes their Note
// any more. Claims retired for any other reason are not touched.
type Restored struct {
	ClaimIDs []string `json:"claimIds"`
}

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
	// Kept are the Claims of earlier versions of the Note that this
	// version still supports (Revalidation): they keep their identity and
	// history and move to their new lines. Retired are the ones it no
	// longer supports, retired with ReasonFailedRevalidation. Both apply
	// only when this record is the version's extraction (see
	// projection.Claims), so every device agrees. Version 1 records have
	// neither.
	Kept    []Kept    `json:"kept,omitempty"`
	Retired []Retired `json:"retired,omitempty"`
	// Revalidation is the LLM usage of revalidating, apart from Usage.
	RevalidationUsage llm.Usage `json:"revalidationUsage"`
}

// The claim events.
var (
	ExtractedKind = eventlog.NewKind[Claim]("claim.extracted", 1)
	RetiredKind   = eventlog.NewKind[Retired]("claim.retired", 1)
	RestoredKind  = eventlog.NewKind[Restored]("claim.restored", 1)
	// NoteExtractedKind v2 adds Kept and Retired (Revalidation).
	NoteExtractedKind = eventlog.NewKind[NoteExtracted]("claim.note_extracted", 2)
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

// Removals returns the active Claims whose Note is no longer among the
// current Notes. A renamed Note keeps its Claims: they follow it to the new
// path when the Scan is projected. A changed Note keeps them too, until its
// new version goes through Revalidation.
func Removals(current []library.NoteFacts, active []Active) []Active {
	present := make(map[string]bool, len(current))
	for _, n := range current {
		present[n.Path] = true
	}
	var out []Active
	for _, c := range active {
		if !present[c.NotePath] {
			out = append(out, c)
		}
	}
	return out
}
