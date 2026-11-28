package web

import (
	"bytes"
	"html/template"
	"net/url"
	"regexp"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"github.com/us0p/alexandria-app/internal/library"
)

// noteRenderer turns a Note's Markdown into HTML for the reader. Raw HTML in
// the Note is dropped (goldmark's default), and Links to other Notes are
// rewritten to navigate inside the app.
type noteRenderer struct {
	md goldmark.Markdown
}

var linkContextKey = parser.NewContextKey()

// linkContext is what the link rewriter needs to resolve a Link.
type linkContext struct {
	lib  *library.Library
	from string
}

func newNoteRenderer() noteRenderer {
	md := goldmark.New(
		goldmark.WithExtensions(library.MarkdownExtensions()...),
		goldmark.WithParserOptions(parser.WithASTTransformers(util.Prioritized(linkRewriter{}, 100))),
	)
	return noteRenderer{md: md}
}

// Render renders the Note at n.Path, resolving its Links against lib.
func (r noteRenderer) Render(lib *library.Library, n library.Note) (template.HTML, error) {
	ctx := parser.NewContext()
	ctx.Set(linkContextKey, linkContext{lib: lib, from: n.Path})
	var buf bytes.Buffer
	if err := r.md.Convert([]byte(n.Body), &buf, parser.WithContext(ctx)); err != nil {
		return "", err
	}
	// goldmark escapes text and drops raw HTML, so its output is safe.
	return template.HTML(buf.String()), nil //nolint:gosec // goldmark output with raw HTML disabled
}

// noteHref is where a link to the Note at path goes inside the app.
func noteHref(path string) string { return "/notes?path=" + url.QueryEscape(path) }

// gapHref is where a link to a Knowledge Gap goes inside the app.
func gapHref(target string) string { return "/gaps?target=" + url.QueryEscape(target) }

var externalScheme = regexp.MustCompile(`^(?i)(https?|mailto):`)

type linkRewriter struct{}

func (linkRewriter) Transform(doc *ast.Document, _ text.Reader, pc parser.Context) {
	lc, ok := pc.Get(linkContextKey).(linkContext)
	if !ok || lc.lib == nil {
		return
	}
	var attachments []*ast.Link
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		link, isLink := node.(*ast.Link)
		if !entering || !isLink {
			return ast.WalkContinue, nil
		}
		raw := string(link.Destination)
		kind := library.LinkMarkdown
		if library.IsWikilink(link) {
			kind = library.LinkWiki
			link.RemoveAttributes() // drop the parser's marker from the HTML
		}
		dest, isNote := library.NoteDestination(kind, raw)
		if !isNote && kind == library.LinkWiki {
			attachments = append(attachments, link)
			return ast.WalkSkipChildren, nil
		}
		if !isNote {
			if externalScheme.MatchString(raw) {
				link.SetAttributeString("target", "_blank")
				link.SetAttributeString("rel", "noopener noreferrer")
				link.SetAttributeString("class", "c-reader__link c-reader__link--external")
			}
			return ast.WalkContinue, nil
		}
		res := lc.lib.Resolve(lc.from, library.Link{Kind: kind, Dest: dest})
		if res.Exists {
			link.Destination = []byte(noteHref(res.Target))
			link.SetAttributeString("class", "c-reader__link")
		} else {
			link.Destination = []byte(gapHref(res.Target))
			link.SetAttributeString("class", "c-reader__link c-reader__link--gap")
			link.SetAttributeString("title", "Knowledge Gap: "+res.Target)
		}
		return ast.WalkContinue, nil
	})
	// A wikilink to a file that is not a Note ([[diagram.png]]) is shown as
	// its plain name: the reader does not serve Library attachments.
	for _, link := range attachments {
		if parent := link.Parent(); parent != nil {
			parent.ReplaceChild(parent, link, ast.NewString(link.Destination))
		}
	}
}
