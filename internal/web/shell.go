package web

import (
	"context"

	"github.com/us0p/alexandria-app/internal/library"
)

// Tabs of the top bar.
const (
	tabToday      = "today"
	tabNotes      = "notes"
	tabChallenges = "challenges"
	tabProgress   = "progress"
	tabShop       = "shop"
	tabSettings   = "settings"
)

// Tab is the top bar tab the screen belongs to, "" when it belongs to none
// (the first-run guide). Every Notes screen (the Library browser, Note
// Edits and Claim matches) marks Notas.
func (v appView) Tab() string {
	switch {
	case v.Today != nil:
		return tabToday
	case v.Browse != nil, v.Edits != nil, v.Continuity != nil, v.Doubts != nil:
		return tabNotes
	case v.Challenges != nil:
		return tabChallenges
	case v.Achievements != nil:
		return tabProgress
	case v.Shop != nil:
		return tabShop
	case v.Settings != nil:
		return tabSettings
	}
	return ""
}

// NotesDot says something in Notas waits for the user: Change Review
// edits, Edit Conflicts or Claim matches.
func (v appView) NotesDot() bool {
	return (v.Badge != nil && (v.Badge.Pending > 0 || v.Badge.Conflicts > 0)) || v.MatchBadge > 0
}

// notesNav is the side navigation shared by every Notes screen: the
// Library, Note Edits, Claims and the Topics.
type notesNav struct {
	// Active is the current entry: "notes", "gaps", "warnings", "review",
	// "conflicts", "history", "matches" or "retired".
	Active string
	// Topic is the Topic the Note list is filtered by, "" for none.
	Topic       string
	Topics      []library.Topic
	TopicLevels map[string]int
	Notes       int
	Gaps        int
	Warnings    int
	Pending     int
	Conflicts   int
	Matches     int
	Retired     int
	// Doubts counts the open Doubts.
	Doubts int
	// Detail says a Note or Knowledge Gap is open: at the narrowest width
	// the detail pane is then the only one shown.
	Detail bool
	// Badge is the Change Review count, swapped out of band when a Claim is
	// flagged.
	Badge *editBadge
}

func (v appView) inNotes() bool { return v.Tab() == tabNotes }

// navActive is the side navigation entry of a Notes screen.
func (v appView) navActive() string {
	switch {
	case v.Browse != nil:
		return v.Browse.Section
	case v.Edits != nil:
		return v.Edits.Section
	case v.Continuity != nil:
		return v.Continuity.Section
	case v.Doubts != nil:
		return "doubts"
	}
	return ""
}

// notesNavFor builds the side navigation of a Notes screen, or nil when no
// Library is open.
func (s *Server) notesNavFor(ctx context.Context, v appView) *notesNav {
	s.mu.Lock()
	cur := s.current
	s.mu.Unlock()
	if cur == nil {
		return nil
	}
	lib := cur.lib
	n := &notesNav{
		Active:      v.navActive(),
		Topics:      lib.Topics(),
		TopicLevels: s.topicLevels(ctx),
		Notes:       lib.Len(),
		Gaps:        len(lib.KnowledgeGaps()),
		Warnings:    len(lib.Warnings()),
		Matches:     v.MatchBadge,
		Doubts:      s.doubtOpenCount(ctx),
		Badge:       v.Badge,
	}
	if v.Badge != nil {
		n.Pending, n.Conflicts = v.Badge.Pending, v.Badge.Conflicts
	}
	if v.Browse != nil {
		n.Topic = v.Browse.Topic
		n.Detail = v.Browse.Selected != ""
	}
	if c := s.continuityOf(); c != nil {
		if rs, err := c.RetiredClaims(ctx); err == nil {
			n.Retired = len(rs)
		}
	}
	return n
}

// coinBalance is the Coin balance shown on the Loja tab.
func (s *Server) coinBalance(ctx context.Context) (coins int, ok bool) {
	ew := s.economyWorkspace()
	if ew == nil {
		return 0, false
	}
	shop, err := ew.Shop(ctx)
	if err != nil {
		return 0, false
	}
	return shop.Coins, true
}
