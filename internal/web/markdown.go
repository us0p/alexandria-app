package web

import (
	"bytes"
	"html/template"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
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
		goldmark.WithParserOptions(parser.WithASTTransformers(
			util.Prioritized(linkRewriter{}, 100),
			util.Prioritized(passageMarker{}, 200),
		)),
		goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(passageWrapRenderer{}, 500))),
	)
	return noteRenderer{md: md}
}

// Render renders the Note at n.Path, resolving its Links against lib.
func (r noteRenderer) Render(lib *library.Library, n library.Note) (template.HTML, error) {
	return r.RenderPassage(lib, n, linesRange{})
}

// RenderPassage is Render with the blocks that touch the lines of p marked
// as the passage (see passageMarker).
func (r noteRenderer) RenderPassage(lib *library.Library, n library.Note, p linesRange) (template.HTML, error) {
	ctx := parser.NewContext()
	if p.ok() {
		ctx.Set(passageContextKey, p)
	}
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

var (
	externalScheme = regexp.MustCompile(`^(?i)(https?|mailto):`)
	anyScheme      = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
)

type linkRewriter struct{}

// Transform points Links to Notes and Knowledge Gaps inside the app, opens
// external links outside, and points images and PDFs of the Library at the
// files route: Markdown images, links to a PDF or image, and wikilinks and
// ![[embeds]] of attachments.
func (linkRewriter) Transform(doc *ast.Document, _ text.Reader, pc parser.Context) {
	lc, ok := pc.Get(linkContextKey).(linkContext)
	if !ok || lc.lib == nil {
		return
	}
	type swap struct{ old, new ast.Node }
	var swaps []swap
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := node.(type) {
		case *ast.Image:
			if href, ok := lc.markdownFile(string(n.Destination)); ok {
				n.Destination = []byte(href)
			}
		case *ast.Link:
			if library.IsWikilink(n) {
				if repl := lc.wikilink(n); repl != nil {
					swaps = append(swaps, swap{n, repl})
					return ast.WalkSkipChildren, nil
				}
				return ast.WalkContinue, nil
			}
			lc.markdownLink(n)
		}
		return ast.WalkContinue, nil
	})
	for _, sw := range swaps {
		if parent := sw.old.Parent(); parent != nil {
			parent.ReplaceChild(parent, sw.old, sw.new)
		}
	}
}

// markdownLink rewrites a [text](dest) link.
func (lc linkContext) markdownLink(link *ast.Link) {
	raw := string(link.Destination)
	if dest, isNote := library.NoteDestination(library.LinkMarkdown, raw); isNote {
		lc.pointAtNote(link, library.LinkMarkdown, dest)
		return
	}
	if href, ok := lc.markdownFile(raw); ok {
		link.Destination = []byte(href)
		link.SetAttributeString("class", "c-reader__link")
		return
	}
	if externalScheme.MatchString(raw) {
		link.SetAttributeString("target", "_blank")
		link.SetAttributeString("rel", "noopener noreferrer")
		link.SetAttributeString("class", "c-reader__link c-reader__link--external")
	}
}

// wikilink rewrites a [[wikilink]] or ![[embed]] in place, or returns the
// node to put in its place: an image for an embedded image, or the plain
// name for an attachment that cannot be shown.
func (lc linkContext) wikilink(link *ast.Link) ast.Node {
	embed := library.IsEmbed(link)
	link.RemoveAttributes() // drop the parser's markers from the HTML
	raw := string(link.Destination)
	if dest, isNote := library.NoteDestination(library.LinkWiki, raw); isNote {
		lc.pointAtNote(link, library.LinkWiki, dest)
		return nil
	}
	name, _, _ := strings.Cut(strings.TrimSpace(raw), "#")
	p, found := "", false
	if _, ok := library.AttachmentType(name); ok {
		p, found = lc.lib.ResolveAttachment(lc.from, library.LinkWiki, name)
	}
	if !found {
		return ast.NewString(link.Destination)
	}
	link.Destination = []byte(fileHref(p))
	if embed && library.IsImage(p) {
		return ast.NewImage(link)
	}
	link.SetAttributeString("class", "c-reader__link")
	return nil
}

// pointAtNote sends a Link to the Note it resolves to, or to its Knowledge Gap.
func (lc linkContext) pointAtNote(link *ast.Link, kind library.LinkKind, dest string) {
	res := lc.lib.Resolve(lc.from, library.Link{Kind: kind, Dest: dest})
	if res.Exists {
		link.Destination = []byte(noteHref(res.Target))
		link.SetAttributeString("class", "c-reader__link")
		return
	}
	link.Destination = []byte(gapHref(res.Target))
	link.SetAttributeString("class", "c-reader__link c-reader__link--gap")
	link.SetAttributeString("title", "Knowledge Gap: "+res.Target)
}

// markdownFile is the files route URL for a Markdown image source or link
// to an image or PDF of the Library. ok is false for anything else: URLs
// with a scheme (https, data…), other file types, and paths that leave the
// Library root. A path that is not in the last Scan is still pointed at the
// route, relative to the Note, so the reader shows it once it exists.
func (lc linkContext) markdownFile(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || anyScheme.MatchString(raw) || strings.HasPrefix(raw, "//") {
		return "", false
	}
	raw, _, _ = strings.Cut(raw, "#")
	raw, _, _ = strings.Cut(raw, "?")
	if decoded, err := url.PathUnescape(raw); err == nil {
		raw = decoded
	}
	if _, ok := library.AttachmentType(raw); !ok {
		return "", false
	}
	p, found := lc.lib.ResolveAttachment(lc.from, library.LinkMarkdown, raw)
	if !found {
		if strings.HasPrefix(raw, "/") {
			p = path.Clean(strings.TrimPrefix(raw, "/"))
		} else {
			p = path.Join(path.Dir(lc.from), raw)
		}
		if p == ".." || strings.HasPrefix(p, "../") {
			return "", false
		}
	}
	return fileHref(p), true
}
