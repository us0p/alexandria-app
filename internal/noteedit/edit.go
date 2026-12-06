package noteedit

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"time"

	"github.com/us0p/alexandria-app/internal/eventlog"
)

// Kind is what a Note Edit does.
type Kind string

// The kinds of Note Edit.
const (
	// KindAddID adds a missing id to a Note's frontmatter.
	KindAddID Kind = "add-id"
	// KindUpdateLinks rewrites Links after a Note was renamed.
	KindUpdateLinks Kind = "update-links"
	// KindCorrection corrects content the user flagged as wrong.
	KindCorrection Kind = "correction"
	// KindChat changes a Note as the user and the model concluded in a
	// conversation about it ("Pedir mudança na nota"). It is not a
	// correction: it rests on no Claim, so it never counts as one.
	KindChat Kind = "chat"
	// KindRevert undoes an applied Note Edit. It is the user's own action,
	// so it never goes through a Change Review.
	KindRevert Kind = "revert"
)

// Source is what triggered a Note Edit, when its kind does not say it.
type Source string

// SourceContradiction marks a correction proposed for a judged
// Contradiction between two Claims, rather than flagged by the user.
const SourceContradiction Source = "contradiction"

// Edit is one Note Edit: a change the app wants to make to one file of the
// Library, as a patch from the version it was computed against.
type Edit struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	Kind Kind   `json:"kind"`
	// Reason explains the change to the user, in Portuguese.
	Reason string `json:"reason"`
	// Patch goes from the file as it was read (Patch.From) to the file
	// with the change (Patch.To).
	Patch Patch `json:"patch"`
	// ClaimID and Comment are set on a correction: the Claim the user
	// flagged and what they said about it.
	ClaimID string `json:"claimId,omitempty"`
	Comment string `json:"comment,omitempty"`
	// Chat is set on a KindChat edit: the Ref of the conversation it was
	// proposed from, and Comment is what the user asked for.
	Chat string `json:"chat,omitempty"`
	// RevertOf is set on a revert: the id of the Edit it undoes.
	RevertOf string `json:"revertOf,omitempty"`
	// Source says what triggered the Edit, when its kind does not: a
	// correction for a Contradiction carries SourceContradiction.
	Source Source `json:"source,omitempty"`
}

// Applied records that a Note Edit was written into the Library: an entry
// of Note History. Patch is the change actually written, from the file as
// it was just before (Patch.From) to what was written (Patch.To); it can
// differ from the Edit's patch when an Edit Conflict was resolved or other
// edits of the same file were written first.
type Applied struct {
	EditID   string `json:"editId"`
	Path     string `json:"path"`
	Kind     Kind   `json:"kind"`
	Reason   string `json:"reason"`
	Patch    Patch  `json:"patch"`
	RevertOf string `json:"revertOf,omitempty"`
	// Resolved is true when the user resolved an Edit Conflict to write it.
	Resolved bool `json:"resolved,omitempty"`
	// Source is the Edit's Source.
	Source Source `json:"source,omitempty"`
}

// Conflicted records that an approved Note Edit (or a revert) met a file
// the user had changed since: it is an Edit Conflict and stays pending
// until the user resolves it.
type Conflicted struct {
	EditID string `json:"editId"`
	Path   string `json:"path"`
	// FileHash is the hash of the file the edit met.
	FileHash string `json:"fileHash"`
}

// Dismissed records that a Note Edit will not be written: it was replaced
// by a newer proposal, or the user gave up on an Edit Conflict.
type Dismissed struct {
	EditID string `json:"editId"`
	Reason string `json:"reason"`
	// Comment is what the user said when rejecting the Edit
	// (DismissRejected); empty when they gave no reason.
	Comment string `json:"comment,omitempty"`
}

// Why an Edit was dismissed.
const (
	DismissSuperseded = "superseded"
	DismissByUser     = "user"
	// DismissRejected: the user rejected the Edit in Change Review
	// ("Recusar…"), with an optional Comment.
	DismissRejected = "rejected"
)

// The Note Edit events.
var (
	ProposedKind   = eventlog.NewKind[Edit]("noteedit.proposed", 1)
	AppliedKind    = eventlog.NewKind[Applied]("noteedit.applied", 1)
	ConflictedKind = eventlog.NewKind[Conflicted]("noteedit.conflicted", 1)
	DismissedKind  = eventlog.NewKind[Dismissed]("noteedit.dismissed", 1)
)

// NewEdit builds an Edit of kind for the file at path, from the text it
// was computed against to the changed text. Its id is derived from the
// change and the time it is proposed, so the same change proposed again
// later is a new Edit.
func NewEdit(kind Kind, path, reason string, before, after []byte, at time.Time) Edit {
	p := MakePatch(string(before), string(after))
	return Edit{ID: editID(kind, path, p.From, p.To, at), Path: path, Kind: kind, Reason: reason, Patch: p}
}

func editID(kind Kind, path, from, to string, at time.Time) string {
	h := sha256.New()
	for _, part := range []string{string(kind), path, from, to, strconv.FormatInt(at.UnixNano(), 10)} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// Revert builds the Edit that undoes an applied one: the reverse of the
// change written. Its reason is the undone edit's: the screens show it
// after the "Desfazer" label of its kind.
func Revert(a Applied, at time.Time) Edit {
	p := a.Patch.Reverse()
	return Edit{
		ID: editID(KindRevert, a.Path, p.From, p.To, at), Path: a.Path, Kind: KindRevert,
		Reason: a.Reason, Patch: p, RevertOf: a.EditID,
	}
}

// Outcome is what approving a file's edits gives.
type Outcome struct {
	// Text is the file to write; it equals the current file when no edit
	// applied.
	Text []byte
	// Applied are the edits written, in order, each with the change it
	// made on top of the previous one.
	Applied []Applied
	// Conflicts are the edits that met a change the user made to the file
	// since they were proposed: Edit Conflicts.
	Conflicts []Edit
}

// Changed reports whether the file must be written.
func (o Outcome) Changed() bool { return len(o.Applied) > 0 }

// ApplyEdits applies approved edits of one file, in order, to its current
// text. An edit whose base is the current text applies as is. Otherwise
// the file changed since the edit was proposed (the user edited it, or
// edits applied just before it in the same approval did): its patch is
// three-way merged into the current text, as a revert is, and applies when
// no hunk conflicts. Only an edit that overlaps a change made since is an
// Edit Conflict.
func ApplyEdits(current []byte, edits []Edit) Outcome {
	out := Outcome{Text: current}
	for _, e := range edits {
		var next []byte
		if Hash(out.Text) == e.Patch.From {
			applied, err := e.Patch.Apply(out.Text)
			if err != nil {
				out.Conflicts = append(out.Conflicts, e)
				continue
			}
			next = applied
		} else {
			text, err := MergePatch(e.Patch, out.Text).Text()
			if err != nil {
				out.Conflicts = append(out.Conflicts, e)
				continue
			}
			next = []byte(text)
		}
		out.Applied = append(out.Applied, e.applied(out.Text, next, false))
		out.Text = next
	}
	return out
}

// Applied returns the Note History entry of e written over before as after.
func (e Edit) applied(before, after []byte, resolved bool) Applied {
	return Applied{
		EditID: e.ID, Path: e.Path, Kind: e.Kind, Reason: e.Reason,
		Patch: MakePatch(string(before), string(after)), RevertOf: e.RevertOf, Resolved: resolved, Source: e.Source,
	}
}

// Resolved returns the Note History entry of e written as after over the
// file before, once the user resolved its Edit Conflict.
func (e Edit) Resolved(before, after []byte) Applied { return e.applied(before, after, true) }

// Merge merges e into the current file: see MergePatch.
func (e Edit) Merge(current []byte) Merge {
	return MergePatch(e.Patch, current)
}

// ApplyRevert applies a revert to the current file. Unlike a proposed edit,
// a revert is the user's own action, so a file changed since merges: only
// when the user changed the same lines is it an Edit Conflict.
func ApplyRevert(current []byte, e Edit) Outcome {
	out := Outcome{Text: current}
	next, err := e.Patch.Apply(current)
	if err != nil {
		text, merr := MergePatch(e.Patch, current).Text()
		if merr != nil {
			out.Conflicts = []Edit{e}
			return out
		}
		next = []byte(text)
	}
	out.Applied = []Applied{e.applied(current, next, false)}
	out.Text = next
	return out
}
