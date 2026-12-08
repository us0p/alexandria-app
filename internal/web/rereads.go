package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/reread"
	"github.com/us0p/alexandria-app/internal/review"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// RereadWorkspace is the Reread list of an open Library. *workspace.Workspace
// satisfies it; a Workspace that does not (the in-memory one) has no Reread
// list.
type RereadWorkspace interface {
	Rereads(ctx context.Context) ([]projection.RereadDay, error)
	RereadsOfNote(ctx context.Context, notePath string) ([]projection.RereadItem, error)
	MarkReread(ctx context.Context, itemID string) error
}

func (s *Server) registerRereads() {
	s.mux.HandleFunc("POST /rereads/{id}/done", s.handleMarkReread)
}

func (s *Server) rereadWorkspace() RereadWorkspace {
	rw, _ := s.currentWorkspace().(RereadWorkspace)
	return rw
}

// rereadView is the "Para reler" column on "Hoje".
type rereadView struct {
	Count int
	Days  []rereadDayView
}

// rereadDayView is the items that arrived on one day, under its label
// ("Hoje", "Ontem" or a short date).
type rereadDayView struct {
	Label string
	Items []rereadItemView
}

// rereadItemView is one entry of the list.
type rereadItemView struct {
	ID       string
	NotePath string
	Title    string
	Href     string
	Verdict  review.Verdict
	// Times is "×2" when several Rereads merged into the item, else "".
	Times string
	// Source is where the Rereads came from: "Revisão diária" or "Desafio
	// golang nv 2", comma-separated when there are several.
	Source string
	// Where is "§ section · linhas A–B", with whichever parts exist.
	Where string
}

// rereadsView builds the column from the open Rereads. today is the local
// day ("2006-01-02") that "Hoje" stands for.
func (s *Server) rereadsView(days []projection.RereadDay, today string) *rereadView {
	v := &rereadView{}
	for _, d := range days {
		dv := rereadDayView{Label: s.rereadDayLabel(d.Day, today)}
		for _, it := range d.Items {
			dv.Items = append(dv.Items, s.rereadItem(it))
			v.Count++
		}
		v.Days = append(v.Days, dv)
	}
	return v
}

var monthKeys = [...]string{
	"reread.month_1", "reread.month_2", "reread.month_3", "reread.month_4", "reread.month_5", "reread.month_6",
	"reread.month_7", "reread.month_8", "reread.month_9", "reread.month_10", "reread.month_11", "reread.month_12",
}

// rereadDayLabel names a day: "Hoje", "Ontem" or a short date such as
// "26 nov" (with the year when it is not the current one).
func (s *Server) rereadDayLabel(day, today string) string {
	d, err1 := time.Parse(time.DateOnly, day)
	t, err2 := time.Parse(time.DateOnly, today)
	if err1 != nil || err2 != nil {
		return day
	}
	switch {
	case d.Equal(t):
		return s.t("reread.day_today")
	case d.Equal(t.AddDate(0, 0, -1)):
		return s.t("reread.day_yesterday")
	}
	month := s.t(monthKeys[d.Month()-1])
	if d.Year() != t.Year() {
		return s.t("reread.date_year", "day", d.Day(), "month", month, "year", d.Year())
	}
	return s.t("reread.date", "day", d.Day(), "month", month)
}

func (s *Server) rereadItem(it projection.RereadItem) rereadItemView {
	v := rereadItemView{
		ID: it.ID, NotePath: it.NotePath, Title: it.NoteTitle, Verdict: it.Verdict,
		Href: rereadHref(it.NotePath, it.StartLine, it.EndLine),
	}
	if it.Count > 1 {
		v.Times = s.t("reread.times", "count", it.Count)
	}
	var sources []string
	for _, src := range it.Sources {
		sources = append(sources, s.rereadSource(src))
	}
	v.Source = strings.Join(sources, ", ")
	var where []string
	if sec := strings.TrimSpace(it.Section); sec != "" {
		where = append(where, s.t("reread.section", "section", sec))
	}
	if l := s.rereadLines(it.StartLine, it.EndLine); l != "" {
		where = append(where, l)
	}
	v.Where = strings.Join(where, " · ")
	return v
}

func (s *Server) rereadSource(src reread.Source) string {
	if src.Kind == reread.SourceChallenge {
		return s.t("reread.source_chal", "topic", src.Topic, "level", src.Level)
	}
	return s.t("reread.source_review")
}

func (s *Server) rereadLines(start, end int) string {
	switch {
	case start < 1:
		return ""
	case end > start:
		return s.t("reread.lines", "from", start, "to", end)
	default:
		return s.t("reread.line", "line", start)
	}
}

// rereadHref opens the Note in the reader at the passage: the reader
// scrolls to the lines and highlights them. A Reread with no lines (a Link
// Reread) opens the Note itself.
//
// The anchors that carry it also carry data-reread-id and data-note-path,
// which the app tabs hook into.
func rereadHref(notePath string, start, end int) string {
	href := noteHref(notePath)
	if start < 1 {
		return href
	}
	if end < start {
		end = start
	}
	return href + "&passage=" + url.QueryEscape(fmt.Sprintf("%d-%d", start, end))
}

// rereadColumn reads the Reread list into its column. A Library without a
// Reread list, or one that cannot be read, gets the empty column.
func (s *Server) rereadColumn(ctx context.Context, today string) *rereadView {
	rw := s.rereadWorkspace()
	if rw == nil {
		return &rereadView{}
	}
	days, err := rw.Rereads(ctx)
	if err != nil {
		s.log.Error("read rereads", "err", err)
		return &rereadView{}
	}
	return s.rereadsView(days, today)
}

// todayDay is the local day "Hoje" stands for: the Daily Review's day when
// it is set up, else the computer's.
func todayDay(daily *dashboardReview) string {
	if daily != nil && daily.Day != "" {
		return string(daily.Day)
	}
	return time.Now().Format(time.DateOnly)
}

// rereadNote is one open Reread of the Note being read, as an item of the
// reader's Reread column: the section, the Question the user saw and what
// they answered.
type rereadNote struct {
	ID      string
	Verdict review.Verdict
	Times   string
	// Title is "§ section", or the lines when the Reread has no section.
	Title string
	// Href opens the Note with this item's passage highlighted.
	Href string
	// Lines is "a-b" when the Reread points at lines, else "".
	Lines string
	// Selected marks the item whose passage is highlighted.
	Selected bool
	// Last is "última em 7 dez" when the item merged several Rereads, else "".
	Last    string
	Entries []rereadEntry
}

// rereadEntry is one Question of an item with the user's last attempt at it.
type rereadEntry struct {
	Verdict  review.Verdict
	Prompt   string
	Response string
	// Expected is the Question's expected answer; Explanation is why the
	// last answer was wrong, "" for a Skip or a Challenge.
	Expected    string
	Explanation string
}

// rereadCol is the "Para reler" column of the reader (a sticky bar when
// narrow): the Note's open Rereads and the selected one.
type rereadCol struct {
	// Path is the Note, Passage the selected item's lines ("" for none).
	Path    string
	Passage string
	Items   []rereadNote
	// Selected is the title shown on the narrow bar ("" for none).
	Selected string
	// Notice is what "Já reli" has to say about the item (it was gone, or
	// could not be marked), shown above the list.
	Notice, Level string
}

// rereadVals is what "Já reli" sends along: the Note and the highlighted
// lines, so the answer can redraw the Note's column as it stands.
func rereadVals(path, passage string) string {
	b, _ := json.Marshal(map[string]string{"note": path, "passage": passage})
	return string(b)
}

func (s *Server) rereadNotes(items []projection.RereadItem) []rereadNote {
	out := make([]rereadNote, 0, len(items))
	for _, it := range items {
		n := rereadNote{ID: it.ID, Verdict: it.Verdict, Href: rereadHref(it.NotePath, it.StartLine, it.EndLine)}
		if it.Count > 1 {
			n.Times = s.t("reread.times", "count", it.Count)
		}
		if it.StartLine >= 1 {
			end := max(it.EndLine, it.StartLine)
			n.Lines = fmt.Sprintf("%d-%d", it.StartLine, end)
		}
		switch sec := strings.TrimSpace(it.Section); {
		case sec != "":
			n.Title = s.t("reread.section", "section", sec)
		case s.rereadLines(it.StartLine, it.EndLine) != "":
			n.Title = s.rereadLines(it.StartLine, it.EndLine)
		default:
			n.Title = s.t("reread.whole_note")
		}
		n.Entries = rereadEntries(it.Rereads)
		if it.Count > 1 && len(it.Rereads) > 0 {
			n.Last = s.rereadLast(it.Rereads[len(it.Rereads)-1].Day)
		}
		out = append(out, n)
	}
	return out
}

// rereadEntries turns an item's Rereads (oldest first) into one entry per
// Question, from the last attempt at it, in order of first appearance.
func rereadEntries(rs []reread.Record) []rereadEntry {
	var out []rereadEntry
	at := map[string]int{}
	for _, r := range rs {
		e := rereadEntry{
			Verdict: r.Verdict, Prompt: r.Prompt, Response: strings.TrimSpace(r.Response),
			Expected: strings.TrimSpace(r.Expected), Explanation: strings.TrimSpace(r.Explanation),
		}
		if r.QuestionID != "" {
			if n, ok := at[r.QuestionID]; ok {
				out[n] = e
				continue
			}
			at[r.QuestionID] = len(out)
		}
		out = append(out, e)
	}
	return out
}

// rereadLast words the day of an item's last attempt: "última em 7 dez".
func (s *Server) rereadLast(day string) string {
	d, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return ""
	}
	return s.t("reread.last", "date", s.t("reread.date", "day", d.Day(), "month", s.t(monthKeys[d.Month()-1])))
}

// rereadColumnOf builds the column of a Note. passage is the lines the
// reader highlights; the item with those lines is the selected one. It is nil
// when the Note has no open Rereads (or the Library has no Reread list).
func (s *Server) rereadColumnOf(ctx context.Context, notePath, passage string) *rereadCol {
	rw := s.rereadWorkspace()
	if rw == nil {
		return nil
	}
	items, err := rw.RereadsOfNote(ctx, notePath)
	if err != nil {
		s.log.Error("read rereads of note", "path", notePath, "err", err)
		return nil
	}
	if len(items) == 0 {
		return nil
	}
	c := &rereadCol{Path: notePath, Items: s.rereadNotes(items)}
	if p := parseLines(passage); p.ok() {
		want := fmt.Sprintf("%d-%d", p.start, p.end)
		for i := range c.Items {
			if c.Items[i].Lines == want {
				c.Items[i].Selected = true
				c.Passage, c.Selected = want, c.Items[i].Title
				break
			}
		}
	}
	return c
}

// bannerFor fills the Reread column of a reader. The selected item is the
// one whose lines are the highlighted passage, so it runs after the
// highlight.
func (s *Server) bannerFor(ctx context.Context, r *readerView, passage string) {
	if !r.Passage {
		passage = ""
	}
	r.Rereads = s.rereadColumnOf(ctx, r.Note.Path, passage)
}

// rereadResult is what "Já reli" answers: the reader's column of the Note
// (Col) that replaces the one the click came from, or the notice when there
// is none, and the Hoje column, for out-of-band updates of the count and the
// list when they are on the page. A Note with no Rereads left has no Col, so
// the column disappears.
type rereadResult struct {
	Notice string
	Level  string
	Column *rereadView
	Col    *rereadCol
}

func (s *Server) handleMarkReread(w http.ResponseWriter, r *http.Request) {
	rw := s.rereadWorkspace()
	res := rereadResult{}
	if rw == nil {
		res.Notice, res.Level = s.t("reread.unavailable"), "error"
		s.render(w, http.StatusOK, "rereadDone", res)
		return
	}
	failed := false
	switch err := rw.MarkReread(r.Context(), r.PathValue("id")); {
	case err == nil:
	case errors.Is(err, workspace.ErrUnknownReread):
		res.Notice, res.Level = s.t("reread.stale"), "info"
	default:
		s.log.Error("mark reread", "err", err)
		res.Notice, res.Level = s.t("reread.mark_error"), "error"
		failed = true
	}
	// The reader's column is redrawn as it stands, with the notice in it.
	if path := r.FormValue("note"); path != "" {
		if res.Col = s.rereadColumnOf(r.Context(), path, r.FormValue("passage")); res.Col != nil {
			res.Col.Notice, res.Col.Level = res.Notice, res.Level
		}
	}
	if !failed {
		res.Column = s.rereadColumn(r.Context(), todayDay(s.dashboardReview(r.Context())))
	}
	s.render(w, http.StatusOK, "rereadDone", res)
}

// linesRange is a range of lines of a Note body, counted from 1; the zero
// value is no range.
type linesRange struct{ start, end int }

func (l linesRange) ok() bool { return l.start >= 1 && l.end >= l.start }

// parseLines reads "a-b" or "a".
func parseLines(s string) linesRange {
	from, to, ok := strings.Cut(s, "-")
	if !ok {
		to = from
	}
	a, err1 := strconv.Atoi(from)
	b, err2 := strconv.Atoi(to)
	if err1 != nil || err2 != nil {
		return linesRange{}
	}
	l := linesRange{a, b}
	if !l.ok() {
		return linesRange{}
	}
	return l
}

var passageContextKey = parser.NewContextKey()

// passageMarker marks the top-level blocks of a Note that touch the passage:
// each gets the class c-prose__passage, and the first one the id "passage",
// which the reader scrolls to.
type passageMarker struct{}

// Transform implements parser.ASTTransformer.
func (passageMarker) Transform(doc *ast.Document, reader text.Reader, pc parser.Context) {
	p, ok := pc.Get(passageContextKey).(linesRange)
	if !ok || !p.ok() {
		return
	}
	src := reader.Source()
	first := true
	for n := doc.FirstChild(); n != nil; {
		next := n.NextSibling()
		start, end, has := blockLines(n, src)
		if !has || end < p.start || start > p.end {
			n = next
			continue
		}
		id := ""
		if first {
			id, first = "passage", false
		}
		switch n.(type) {
		case *ast.CodeBlock, *ast.FencedCodeBlock:
			// These render without attributes: wrap them instead.
			w := &passageWrap{id: id}
			doc.InsertBefore(doc, n, w)
			doc.RemoveChild(doc, n)
			w.AppendChild(w, n)
		default:
			n.SetAttributeString("class", []byte("c-prose__passage"))
			if id != "" {
				n.SetAttributeString("id", []byte(id))
			}
		}
		n = next
	}
}

var passageWrapKind = ast.NewNodeKind("PassageWrap")

// passageWrap holds a block that cannot carry attributes (code) when it is
// part of the passage.
type passageWrap struct {
	ast.BaseBlock
	id string
}

func (*passageWrap) Kind() ast.NodeKind { return passageWrapKind }

func (w *passageWrap) Dump(src []byte, level int) { ast.DumpHelper(w, src, level, nil, nil) }

// passageWrapRenderer draws a passageWrap as a div.
type passageWrapRenderer struct{}

// RegisterFuncs implements renderer.NodeRenderer.
func (passageWrapRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(passageWrapKind, func(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			_, _ = w.WriteString("</div>\n")
			return ast.WalkContinue, nil
		}
		_, _ = w.WriteString(`<div class="c-prose__passage"`)
		if id := node.(*passageWrap).id; id != "" {
			_, _ = w.WriteString(` id="` + id + `"`)
		}
		_, _ = w.WriteString(">\n")
		return ast.WalkContinue, nil
	})
}

// blockLines is the span of source lines a block covers, from 1.
func blockLines(n ast.Node, src []byte) (start, end int, ok bool) {
	if n.Type() == ast.TypeBlock {
		if lines := n.Lines(); lines.Len() > 0 {
			from := lines.At(0).Start
			to := lines.At(lines.Len() - 1).Stop
			if to > from && to <= len(src) && src[to-1] == '\n' {
				to--
			}
			return 1 + bytes.Count(src[:from], []byte("\n")), 1 + bytes.Count(src[:to], []byte("\n")), true
		}
	}
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		s, e, has := blockLines(c, src)
		if !has {
			continue
		}
		if !ok || s < start {
			start = s
		}
		if !ok || e > end {
			end = e
		}
		ok = true
	}
	return start, end, ok
}

// highlightPassage marks the passage the reader was opened at (?passage=a-b)
// in the Note's text. A range outside the Note marks nothing.
func (s *Server) highlightPassage(lib *library.Library, r *readerView, raw string) {
	p := parseLines(raw)
	if !p.ok() || p.start > len(strings.Split(r.Note.Body, "\n")) {
		return
	}
	html, err := s.notes.RenderPassage(lib, r.Note, p)
	if err != nil {
		s.log.Error("render passage", "path", r.Note.Path, "err", err)
		return
	}
	r.HTML = html
	r.Passage = strings.Contains(string(html), `id="passage"`)
}
