package web

import (
	"context"
	"html/template"
	"net/http"
	"net/url"

	"github.com/us0p/alexandria-app/internal/library"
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
	// Relations are the Note's Link items with their relations (M8).
	Relations []relationView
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
	Title string
	Level library.Severity
	Items []warningItem
}

type warningItem struct {
	Path string
	// Href opens the Note in the reader; "" when the warning is about a path
	// that is not a Note (a file the Scan could not read).
	Href    string
	Title   string
	Level   library.Severity
	Message string
}

// browse starts a browser view of the open Library. ok is false when no
// Library is open, and v is then the opening screen explaining why.
func (s *Server) browse(section string, q url.Values) (lib *library.Library, v appView, ok bool) {
	s.mu.Lock()
	cur := s.current
	s.mu.Unlock()
	if cur == nil {
		v = s.today(infoNotice("Escolha a pasta da Library para navegar pelas notas."))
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
	return lib, appView{Open: true, Screen: section, Browse: b}, true
}

func (s *Server) notesPage(q url.Values) appView {
	lib, v, ok := s.browse("notes", q)
	if !ok {
		return v
	}
	b := v.Browse
	b.Notes = lib.Notes(b.Topic)
	if len(b.Notes) == 0 && b.Topic != "" {
		b.Notice = infoNotice("Nenhuma nota no Topic %q.", b.Topic)
	}
	if p := q.Get("path"); p != "" {
		v.status = s.selectNote(lib, b, p)
		if b.Reader != nil {
			b.Reader.NoteHref = notesHref(b.Topic, p)
			b.Reader.ClaimsHref = claimsHref(b.Topic, p)
			b.Reader.Excerpt = excerpt(b.Reader.Note, q.Get("lines"))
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
		b.Notice = errorNotice("A nota %s não existe nesta Library.", p)
		return http.StatusNotFound
	}
	html, err := s.notes.Render(lib, n)
	if err != nil {
		s.log.Error("render note", "path", p, "err", err)
		b.Notice = errorNotice("Não foi possível mostrar a nota %s.", p)
		return http.StatusInternalServerError
	}
	r := &readerView{Note: n, HTML: html, View: "note", NoteHref: noteHref(n.Path), ClaimsHref: claimsHref("", n.Path)}
	for _, l := range n.Links {
		if l.Type == library.LinkUntyped {
			continue
		}
		res := lib.Resolve(n.Path, l)
		t := typedLinkView{Label: linkTypeLabel(l.Type), Text: l.Text, Exists: res.Exists, Href: gapHref(res.Target)}
		if res.Exists {
			t.Href = noteHref(res.Target)
		}
		if t.Text == "" {
			t.Text = res.Target
		}
		r.Typed = append(r.Typed, t)
	}
	for _, w := range n.Warnings {
		r.Warnings = append(r.Warnings, warningItem{Path: n.Path, Title: n.DisplayTitle(), Level: w.Severity, Message: warningMessage(w)})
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
			b.Notice = infoNotice("%s não é um Knowledge Gap: nenhuma nota aponta para ela, ou ela já existe.", t)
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

func (s *Server) warningsPage(q url.Values) appView {
	lib, v, ok := s.browse("warnings", q)
	if !ok {
		return v
	}
	b := v.Browse
	groups := []warningGroup{
		{Title: "Obrigatório", Level: library.SeverityWarning},
		{Title: "Recomendado", Level: library.SeverityInfo},
	}
	for _, w := range lib.Warnings() {
		item := warningItem{Path: w.Path, Title: w.Title, Level: w.Severity, Message: warningMessage(w.Warning)}
		if _, isNote := lib.Note(w.Path); isNote {
			item.Href = warningHref(w.Path)
		}
		for i := range groups {
			if groups[i].Level == w.Severity {
				groups[i].Items = append(groups[i].Items, item)
			}
		}
	}
	for _, g := range groups {
		if len(g.Items) > 0 {
			b.Groups = append(b.Groups, g)
		}
	}
	if p := q.Get("path"); p != "" {
		v.status = s.selectNote(lib, b, p)
	}
	return v
}

// warningMessage is the Portuguese explanation of a contract Warning.
func warningMessage(w library.Warning) string {
	switch w.Code {
	case library.WarnMissingID:
		return "Sem id. Recomendado: o id mantém o histórico da nota quando ela é renomeada."
	case library.WarnMissingTopics:
		return "Sem tags. Obrigatório: as tags são os Topics da nota."
	case library.WarnMissingTitle:
		return "Sem título. Obrigatório: um cabeçalho \"# \" no início da nota."
	case library.WarnInvalidFrontmatter:
		return "Frontmatter inválido, ignorado: " + w.Detail
	case library.WarnDuplicateID:
		return "Id repetido. Obrigatório: cada nota precisa de um id único. Também usado em: " + w.Detail
	case library.WarnUnreadable:
		return "Não foi possível ler, ignorado no Scan: " + w.Detail
	case library.WarnUnknownType:
		return "Tipo \"" + w.Detail + "\" desconhecido, ignorado. Use concept, practice ou decision."
	default:
		return string(w.Code)
	}
}

func linkTypeLabel(t library.LinkType) string {
	switch t {
	case library.LinkDependsOn:
		return "depende de"
	case library.LinkContrasts:
		return "contrasta com"
	case library.LinkExpands:
		return "expande"
	case library.LinkExampleOf:
		return "é exemplo de"
	default:
		return string(t)
	}
}
