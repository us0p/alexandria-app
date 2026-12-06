package web

import (
	"context"
	"html/template"
	"net/http"
	"net/url"

	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/noteedit"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// browseView is the three-pane browser: navigation and Topics, a list, and
// a detail pane.
type browseView struct {
	Section string // "notes", "gaps" or "warnings"
	Topics  []library.Topic
	// TopicLevels is the Topic Level of each Topic, when known.
	TopicLevels map[string]int
	Topic       string // the Topic filter, "" for every Note
	Counts      browseCounts
	Notes       []library.Note
	Gaps        []library.KnowledgeGap
	Groups      []warningGroup
	Selected    string // the selected Note path or Knowledge Gap target
	Reader      *readerView
	Gap         *gapDetail
	Notice      *notice
	// ListNotice is the result of a Warning fix, shown above the Warnings.
	ListNotice *notice
	// IgnoredFolders are the Library's Ignored Folders; Ignored marks the
	// listed Notes that lie in one.
	IgnoredFolders []string
	Ignored        map[string]bool
}

type browseCounts struct {
	Notes    int
	Gaps     int
	Warnings int
}

type readerView struct {
	Note     library.Note
	HTML     template.HTML
	Typed    []typedLinkView
	Warnings []warningItem
	// View is "note" or "claims"; Claims is set for the latter.
	View       string
	Claims     *claimsView
	NoteHref   string
	ClaimsHref string
	// Excerpt is the passage a Correction pointed at, when asked for.
	Excerpt *excerptView
	// Rereads is the column of the Note's open Rereads beside the text; nil
	// when it has none.
	Rereads *rereadCol
	// Passage is true when the text has a highlighted passage to scroll to.
	Passage bool
	// Relations are the Note's Link items with their relations (M8).
	Relations []relationView
	// Ignored is true when the Note lies in an Ignored Folder.
	Ignored bool
}

type typedLinkView struct {
	Label  string
	Text   string
	Href   string
	Exists bool
}

type gapDetail struct {
	Target  string
	Sources []library.Note
}

type warningGroup struct {
	Code  library.WarningCode
	Title string
	Items []warningItem
	// Fixable is true when the group's Warnings have a fix. Suggestable
	// counts the items "Sugerir para todos" would work on.
	Fixable     bool
	Suggestable int
}

type warningItem struct {
	Path string
	// Href opens the Note in the reader; "" when the warning is about a path
	// that is not a Note (a file the Scan could not read).
	Href    string
	Title   string
	Level   library.Severity
	Message string
	Code    library.WarningCode
	// Fixable items offer "Sugerir correção"; Pending ones already wait in
	// Change Review; Keeps marks the Note that keeps a duplicated id.
	Fixable bool
	Pending bool
	Keeps   bool
}

// browse starts a browser view of the open Library. ok is false when no
// Library is open, and v is then the opening screen explaining why.
func (s *Server) browse(section string, q url.Values) (lib *library.Library, v appView, ok bool) {
	s.mu.Lock()
	cur := s.current
	s.mu.Unlock()
	if cur == nil {
		v = s.today(s.info("browser.pick_library"))
		return nil, v, false
	}
	lib = cur.lib
	b := &browseView{
		Section:     section,
		Topics:      lib.Topics(),
		TopicLevels: s.topicLevels(context.Background()),
		Topic:       q.Get("topic"),
		Counts: browseCounts{
			Notes:    lib.Len(),
			Gaps:     len(lib.KnowledgeGaps()),
			Warnings: len(lib.Warnings()),
		},
	}
	if f := s.ignoredFoldersOf(); f != nil {
		b.IgnoredFolders, _ = f.IgnoredFolders(context.Background())
	}
	return lib, appView{Open: true, Screen: section, Browse: b}, true
}

func (s *Server) notesPage(q url.Values) appView {
	lib, v, ok := s.browse("notes", q)
	if !ok {
		return v
	}
	b := v.Browse
	b.Notes = lib.Notes(b.Topic)
	b.Ignored = map[string]bool{}
	for _, n := range b.Notes {
		b.Ignored[n.Path] = library.InIgnoredFolder(b.IgnoredFolders, n.Path)
	}
	if len(b.Notes) == 0 && b.Topic != "" {
		b.Notice = s.info("browser.no_notes_in_topic", "topic", b.Topic)
	}
	if p := q.Get("path"); p != "" {
		v.status = s.selectNote(lib, b, p)
		if b.Reader != nil {
			b.Reader.NoteHref = notesHref(b.Topic, p)
			b.Reader.ClaimsHref = claimsHref(b.Topic, p)
			b.Reader.Excerpt = excerpt(b.Reader.Note, q.Get("lines"))
			s.highlightPassage(lib, b.Reader, q.Get("passage"))
			s.bannerFor(context.Background(), b.Reader, q.Get("passage"))
			s.relationsFor(context.Background(), b.Reader)
			if q.Get("view") == "claims" {
				b.Reader.View = "claims"
				b.Reader.Claims, _ = s.claimsFor(context.Background(), p)
			}
		}
	}
	return v
}

// selectNote opens the Note at path in the reader and returns the HTTP status.
func (s *Server) selectNote(lib *library.Library, b *browseView, p string) int {
	b.Selected = p
	n, found := lib.Note(p)
	if !found {
		b.Notice = s.fail("browser.note_missing", "path", p)
		return http.StatusNotFound
	}
	html, err := s.notes.Render(lib, n)
	if err != nil {
		s.log.Error("render note", "path", p, "err", err)
		b.Notice = s.fail("browser.note_render_error", "path", p)
		return http.StatusInternalServerError
	}
	r := &readerView{Note: n, HTML: html, Ignored: library.InIgnoredFolder(b.IgnoredFolders, n.Path), View: "note", NoteHref: noteHref(n.Path), ClaimsHref: claimsHref("", n.Path)}
	for _, l := range n.Links {
		if l.Type == library.LinkUntyped {
			continue
		}
		res := lib.Resolve(n.Path, l)
		t := typedLinkView{Label: s.linkTypeLabel(l.Type), Text: l.Text, Exists: res.Exists, Href: gapHref(res.Target)}
		if res.Exists {
			t.Href = noteHref(res.Target)
		}
		if t.Text == "" {
			t.Text = res.Target
		}
		r.Typed = append(r.Typed, t)
	}
	for _, w := range n.Warnings {
		r.Warnings = append(r.Warnings, warningItem{Path: n.Path, Title: n.DisplayTitle(), Level: w.Severity, Message: s.warningMessage(w)})
	}
	b.Reader = r
	return http.StatusOK
}

func (s *Server) gapsPage(q url.Values) appView {
	lib, v, ok := s.browse("gaps", q)
	if !ok {
		return v
	}
	b := v.Browse
	b.Gaps = lib.KnowledgeGaps()
	if t := q.Get("target"); t != "" {
		b.Selected = t
		g, found := lib.KnowledgeGap(t)
		if !found {
			b.Notice = s.info("browser.not_a_gap", "target", t)
			v.status = http.StatusNotFound
			return v
		}
		d := &gapDetail{Target: g.Target}
		for _, p := range g.Sources {
			if n, ok := lib.Note(p); ok {
				d.Sources = append(d.Sources, n)
			}
		}
		b.Gap = d
	}
	return v
}

// warningOrder is the order of the groups on Avisos: required checks
// first, then the recommended ones.
var warningOrder = []library.WarningCode{
	library.WarnMissingTitle, library.WarnMissingTopics, library.WarnInvalidFrontmatter,
	library.WarnDuplicateID, library.WarnUnreadable, library.WarnMissingID, library.WarnUnknownType,
}

func (s *Server) warningsPage(q url.Values) appView {
	lib, v, ok := s.browse("warnings", q)
	if !ok {
		return v
	}
	b := v.Browse
	b.Groups = s.warningGroups(context.Background(), lib)
	if p := q.Get("path"); p != "" {
		v.status = s.selectNote(lib, b, p)
	}
	return v
}

// warningGroups groups the Library's Warnings by kind, marking which have a
// fix waiting in Change Review.
func (s *Server) warningGroups(ctx context.Context, lib *library.Library) []warningGroup {
	var pending map[workspace.FixKey]bool
	canFix := false
	if ed := s.editor(); ed != nil {
		canFix = true
		var err error
		if pending, err = ed.PendingWarningFixes(ctx); err != nil {
			s.log.Error("read pending warning fixes", "err", err)
		}
	}
	keepers := duplicateIDKeepers(lib)
	byCode := map[library.WarningCode]*warningGroup{}
	for _, code := range warningOrder {
		byCode[code] = &warningGroup{Code: code, Title: s.t("fix.group." + string(code)), Fixable: canFix && workspace.Fixable(code)}
	}
	for _, w := range lib.Warnings() {
		g, known := byCode[w.Code]
		if !known {
			continue
		}
		item := warningItem{Path: w.Path, Title: w.Title, Level: w.Severity, Message: s.warningMessage(w.Warning), Code: w.Code, Fixable: g.Fixable}
		if _, isNote := lib.Note(w.Path); isNote {
			item.Href = warningHref(w.Path)
		}
		item.Pending = pending[workspace.FixKey{Path: w.Path, Code: w.Code}]
		item.Keeps = w.Code == library.WarnDuplicateID && keepers[w.Path]
		if item.Fixable && !item.Pending && !item.Keeps {
			g.Suggestable++
		}
		g.Items = append(g.Items, item)
	}
	var groups []warningGroup
	for _, code := range warningOrder {
		if g := byCode[code]; len(g.Items) > 0 {
			groups = append(groups, *g)
		}
	}
	return groups
}

// duplicateIDKeepers is the set of Notes that keep the id they share with
// others: the ones their id's fix leaves alone.
func duplicateIDKeepers(lib *library.Library) map[string]bool {
	byID := map[string][]library.Note{}
	for _, n := range lib.Notes("") {
		if n.ID != "" {
			byID[n.ID] = append(byID[n.ID], n)
		}
	}
	keepers := map[string]bool{}
	for _, group := range byID {
		if len(group) < 2 {
			continue
		}
		if k, ok := noteedit.DuplicateIDKeeper(group); ok {
			keepers[k.Path] = true
		}
	}
	return keepers
}

// warningKeys maps each contract Warning to its catalog message.
var warningKeys = map[library.WarningCode]string{
	library.WarnMissingID:          "warning.missing_id",
	library.WarnMissingTopics:      "warning.missing_topics",
	library.WarnMissingTitle:       "warning.missing_title",
	library.WarnInvalidFrontmatter: "warning.invalid_frontmatter",
	library.WarnDuplicateID:        "warning.duplicate_id",
	library.WarnUnreadable:         "warning.unreadable",
	library.WarnUnknownType:        "warning.unknown_type",
}

// warningMessage is the explanation of a contract Warning.
func (s *Server) warningMessage(w library.Warning) string {
	if key, ok := warningKeys[w.Code]; ok {
		return s.t(key, "detail", w.Detail)
	}
	return string(w.Code)
}

func (s *Server) linkTypeLabel(t library.LinkType) string {
	switch t {
	case library.LinkDependsOn, library.LinkContrasts, library.LinkExpands, library.LinkExampleOf:
		return s.t("relation." + string(t) + ".verb")
	default:
		return string(t)
	}
}
