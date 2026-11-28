package library

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
)

// MarkdownExtensions are the goldmark extensions Notes are parsed with.
// Rendering must use the same ones, so the Links found while parsing are the
// Links shown on screen.
func MarkdownExtensions() []goldmark.Extender {
	return []goldmark.Extender{extension.GFM, Wikilinks}
}

var markdown = goldmark.New(goldmark.WithExtensions(MarkdownExtensions()...))

// FileMeta is what a Scan knows about a file before reading it.
type FileMeta struct {
	Size    int64
	ModTime time.Time
}

// ParseNote parses the Markdown file at path (slash-separated, relative to the
// Library root) from its full contents.
func ParseNote(notePath string, src []byte, meta FileMeta) Note {
	sum := sha256.Sum256(src)
	n := Note{
		Path:    notePath,
		Hash:    hex.EncodeToString(sum[:]),
		Size:    meta.Size,
		ModTime: meta.ModTime,
	}

	body := src
	if block, rest, ok := splitFrontmatter(src); ok {
		body = rest
		fm, err := parseFrontmatter(block)
		if err != nil {
			n.Warnings = append(n.Warnings, newWarning(WarnInvalidFrontmatter, err.Error()))
		} else {
			n.ID = strings.TrimSpace(fm.ID)
			n.Status = strings.TrimSpace(fm.Status)
			n.Created = strings.TrimSpace(fm.Created)
			n.Topics = cleanTopics(fm.Tags)
			n.Type = NoteType(strings.ToLower(strings.TrimSpace(fm.Type)))
			if !n.Type.valid() {
				n.Warnings = append(n.Warnings, newWarning(WarnUnknownType, fm.Type))
				n.Type = NoteTypeNone
			}
		}
	}
	n.Body = string(body)

	doc := markdown.Parser().Parse(text.NewReader(body))
	n.Title, n.Links = walkBody(doc, body)

	if n.ID == "" {
		n.Warnings = append(n.Warnings, newWarning(WarnMissingID, ""))
	}
	if len(n.Topics) == 0 {
		n.Warnings = append(n.Warnings, newWarning(WarnMissingTopics, ""))
	}
	if n.Title == "" {
		n.Warnings = append(n.Warnings, newWarning(WarnMissingTitle, ""))
	}
	return n
}

// walkBody finds the first H1 heading and every Link to a Note.
func walkBody(doc ast.Node, src []byte) (title string, links []Link) {
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := node.(type) {
		case *ast.Heading:
			if n.Level == 1 && title == "" {
				title = strings.TrimSpace(PlainText(n, src))
			}
		case *ast.Link:
			kind := LinkMarkdown
			if IsWikilink(n) {
				kind = LinkWiki
			}
			if dest, ok := NoteDestination(kind, string(n.Destination)); ok {
				links = append(links, Link{
					Kind: kind,
					Dest: dest,
					Text: strings.TrimSpace(PlainText(n, src)),
					Type: linkTypeOf(n, src),
				})
			}
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return title, links
}

// PlainText concatenates the text inside n, dropping markup.
func PlainText(n ast.Node, src []byte) string {
	var b strings.Builder
	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch t := c.(type) {
		case *ast.Text:
			b.Write(t.Segment.Value(src))
			if t.SoftLineBreak() || t.HardLineBreak() {
				b.WriteByte(' ')
			}
		case *ast.String:
			b.Write(t.Value)
		}
		return ast.WalkContinue, nil
	})
	return b.String()
}

var typedPrefix = regexp.MustCompile(`^\s*(depends-on|contrasts|expands|example-of)\s*:\s*$`)

// linkTypeOf returns the type of a Link written as a list item of the form
// "- depends-on: [X](x.md)". Any other Link is untyped.
func linkTypeOf(link *ast.Link, src []byte) LinkType {
	para := link.Parent()
	if para == nil {
		return LinkUntyped
	}
	if _, ok := para.Parent().(*ast.ListItem); !ok || para.Parent().FirstChild() != para {
		return LinkUntyped
	}
	var prefix strings.Builder
	for c := para.FirstChild(); c != nil; c = c.NextSibling() {
		if _, ok := c.(*ast.Link); ok {
			break
		}
		prefix.WriteString(PlainText(c, src))
	}
	m := typedPrefix.FindStringSubmatch(strings.ToLower(prefix.String()))
	if m == nil {
		return LinkUntyped
	}
	return LinkType(m[1])
}

// attachmentExt are wikilink targets that are files, not Notes.
var attachmentExt = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".svg": true, ".webp": true,
	".bmp": true, ".pdf": true, ".mp3": true, ".mp4": true, ".webm": true, ".excalidraw": true,
	".canvas": true, ".txt": true, ".csv": true, ".json": true,
}

var urlScheme = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)

// NoteDestination turns a Link destination as written into the Dest of a
// Link to a Note: it strips the #anchor and URL-decodes it. ok is false for
// anything that is not a Note: external URLs (http, https, mailto…),
// same-page anchors and non-Markdown files.
func NoteDestination(kind LinkKind, raw string) (dest string, ok bool) {
	raw = strings.TrimSpace(raw)
	if kind == LinkWiki {
		raw, _, _ = strings.Cut(raw, "#")
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return "", false
		}
		ext := strings.ToLower(path.Ext(raw))
		if attachmentExt[ext] {
			return "", false
		}
		if ext != ".md" {
			raw += ".md"
		}
		return raw, true
	}

	if urlScheme.MatchString(raw) || strings.HasPrefix(raw, "//") {
		return "", false
	}
	raw, _, _ = strings.Cut(raw, "#")
	raw, _, _ = strings.Cut(raw, "?")
	if decoded, err := url.PathUnescape(raw); err == nil {
		raw = decoded
	}
	if raw == "" || !strings.EqualFold(path.Ext(raw), ".md") {
		return "", false
	}
	return raw, true
}
