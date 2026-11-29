package web

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/us0p/alexandria-app/internal/challenge"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// Link items (M8) in the reader, the Daily Review and the "Desafios"
// screen.

func init() {
	templateFuncs["levelHref"] = levelHref
}

// LinkWorkspace lists the Link items of a Note. *workspace.Workspace
// satisfies it; without it the reader shows only the typed Links.
type LinkWorkspace interface {
	NoteLinks(ctx context.Context, path string) ([]projection.LinkItem, error)
}

// ConnectionWorkspace starts Connection Challenges. *workspace.Workspace
// satisfies it; without it the "Conexões" levels are not offered.
type ConnectionWorkspace interface {
	StartConnectionChallenge(ctx context.Context, topic string, level challenge.Level) (workspace.ChallengeRun, error)
}

func (s *Server) connectionWorkspace() ConnectionWorkspace {
	cw, _ := s.currentWorkspace().(ConnectionWorkspace)
	return cw
}

// relationView is one Link item of the Note in the reader, under
// "Relações".
type relationView struct {
	// Outgoing is true when the Note writes the Link; otherwise the other
	// Note links to it.
	Outgoing bool
	Other    string
	Href     string
	Verb     string
	// Object is how an incoming Link reads after the other Note's title:
	// "depende desta nota", "expande esta nota".
	Object string
	// Inferred says the relation was inferred by the LLM, and Rationale
	// why; Pending, that it is still to be inferred (or re-inferred after
	// a Note changed).
	Inferred  bool
	Rationale string
	Pending   bool
	// Asked is false while one of the Notes has no Claim: the Link is not
	// asked in the Daily Review yet.
	Asked bool
}

func relationsOf(path string, items []projection.LinkItem) []relationView {
	var out []relationView
	for _, l := range items {
		v := relationView{Outgoing: l.Source == path, Inferred: l.Inferred, Rationale: l.Rationale, Asked: l.Askable(), Pending: l.Knowledge && !l.Current}
		if v.Outgoing {
			v.Other, v.Href = l.TargetTitle, noteHref(l.Target)
		} else {
			v.Other, v.Href = l.SourceTitle, noteHref(l.Source)
		}
		if l.Relation != "" {
			v.Verb = l.Relation.Verb()
		}
		v.Object = "liga para esta nota"
		if v.Verb != "" {
			v.Object = strings.Replace(v.Verb+" esta nota", " de esta nota", " desta nota", 1)
		}
		out = append(out, v)
	}
	return out
}

// relationsFor fills the reader's "Relações" from the open workspace.
func (s *Server) relationsFor(ctx context.Context, r *readerView) {
	lw, ok := s.currentWorkspace().(LinkWorkspace)
	if !ok || r == nil {
		return
	}
	items, err := lw.NoteLinks(ctx, r.Note.Path)
	if err != nil {
		s.log.Error("read note links", "path", r.Note.Path, "err", err)
		return
	}
	r.Relations = relationsOf(r.Note.Path, items)
	if len(r.Relations) == 0 {
		return
	}
	// The typed Links to existing Notes are among the Relations; only
	// those to Knowledge Gaps stay listed apart.
	var gaps []typedLinkView
	for _, t := range r.Typed {
		if !t.Exists {
			gaps = append(gaps, t)
		}
	}
	r.Typed = gaps
}

// linkNotes are the two Notes of a Question about a Link, linked from its
// Correction.
type linkNotes struct {
	Source     string
	SourceHref string
	Target     string
	TargetHref string
	Verb       string
	Rationale  string
}

func linkNotesOf(l *projection.LinkItem) *linkNotes {
	if l == nil {
		return nil
	}
	return &linkNotes{
		Source: l.SourceTitle, SourceHref: noteHref(l.Source), Target: l.TargetTitle, TargetHref: noteHref(l.Target),
		Verb: l.Relation.Verb(), Rationale: l.Rationale,
	}
}

// levelHref prepares a run of a Topic's level of a Challenge Kind.
// Templates pass the Kind as a value or as a string literal, so it is
// read as either.
func levelHref(kind any, topic string, level challenge.Level) string {
	if fmt.Sprint(kind) != string(challenge.KindConnection) {
		return challengeHref(topic, level)
	}
	return "/challenges/prepare?" + url.Values{"kind": {string(challenge.KindConnection)}, "topic": {topic}, "level": {strconv.Itoa(int(level))}}.Encode()
}

// kindOf reads the Challenge Kind of a form or query: Timed unless it says
// connection.
func kindOf(q url.Values) challenge.Kind {
	if challenge.Kind(q.Get("kind")) == challenge.KindConnection {
		return challenge.KindConnection
	}
	return challenge.KindTimed
}
