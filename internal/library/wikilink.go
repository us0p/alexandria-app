package library

import (
	"bytes"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// wikiAttr marks an *ast.Link that was written as an Obsidian [[wikilink]].
var wikiAttr = []byte("data-wikilink")

// Wikilinks is a goldmark extension that parses Obsidian [[name]] and
// [[name|alias]] links into ordinary *ast.Link nodes, marked so IsWikilink
// recognizes them. Use it wherever Notes are parsed or rendered, so both see
// the same Links.
var Wikilinks goldmark.Extender = wikilinks{}

type wikilinks struct{}

func (wikilinks) Extend(m goldmark.Markdown) {
	// Higher priority than goldmark's link parser (200), which also triggers on '['.
	m.Parser().AddOptions(parser.WithInlineParsers(util.Prioritized(wikilinkParser{}, 199)))
}

// IsWikilink reports whether l was written as a [[wikilink]].
func IsWikilink(l *ast.Link) bool {
	_, ok := l.AttributeString(string(wikiAttr))
	return ok
}

type wikilinkParser struct{}

func (wikilinkParser) Trigger() []byte { return []byte{'['} }

func (wikilinkParser) Parse(_ ast.Node, block text.Reader, _ parser.Context) ast.Node {
	line, _ := block.PeekLine()
	if !bytes.HasPrefix(line, []byte("[[")) {
		return nil
	}
	end := bytes.Index(line[2:], []byte("]]"))
	if end <= 0 {
		return nil
	}
	inner := line[2 : 2+end]
	if bytes.ContainsAny(inner, "[]\n") {
		return nil
	}
	target, label := inner, inner
	if i := bytes.IndexByte(inner, '|'); i >= 0 {
		target, label = inner[:i], inner[i+1:]
	}
	target, label = bytes.TrimSpace(target), bytes.TrimSpace(label)
	if len(target) == 0 {
		return nil
	}
	if len(label) == 0 {
		label = target
	}

	link := ast.NewLink()
	link.Destination = append([]byte(nil), target...)
	link.SetAttribute(wikiAttr, []byte("true"))
	link.AppendChild(link, ast.NewString(append([]byte(nil), label...)))
	block.Advance(2 + end + 2)
	return link
}
