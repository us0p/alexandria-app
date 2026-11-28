package claims

import (
	"regexp"
	"strings"
)

// Section is the text under one heading of a Note body, up to the next
// heading of any level. Text before the first heading has no Heading.
type Section struct {
	Heading string
	Level   int // 1–6, or 0 for text before the first heading
	// Text is the section's lines, heading line included.
	Text string
	// Meta is true for sections that hold no facts to remember (Questions,
	// Iterate on, References…) and every subsection under them.
	Meta bool
	// Start and End are the section's first and last line numbers in the
	// body, counting from 1.
	Start, End int
}

var atxHeading = regexp.MustCompile(`^ {0,3}(#{1,6})(?:[ \t]+(.*?))?(?:[ \t]+#+)?[ \t]*$`)

// metaHeadings are the section names that never yield Claims, compared
// case-insensitively. They come from the Note templates (questions to think
// about, things to iterate on, sources) in English and Portuguese.
var metaHeadings = map[string]bool{
	"questions": true, "question": true, "perguntas": true, "questões": true, "questoes": true,
	"iterate on": true, "iterar": true, "to iterate": true, "a iterar": true, "next steps": true, "próximos passos": true,
	"references": true, "reference": true, "referências": true, "referencias": true, "sources": true, "fontes": true,
	"bibliography": true, "bibliografia": true, "links": true, "see also": true, "veja também": true,
	"flashcards": true, "todo": true, "to do": true,
}

// IsMetaHeading reports whether a heading names a section that holds no
// facts to remember.
func IsMetaHeading(h string) bool {
	h = strings.ToLower(strings.TrimSpace(strings.Trim(strings.TrimSpace(h), ":*_")))
	return metaHeadings[h]
}

// Sections splits a Markdown body at its ATX headings ("# Title"), ignoring
// lines inside fenced code blocks.
func Sections(body string) []Section {
	var out []Section
	cur := Section{}
	var lines []string
	metaLevel := 0 // the level of the meta heading being skipped, or 0
	fence := ""
	n := 0 // the number of the current line
	flush := func() {
		cur.Text = strings.Join(lines, "\n")
		cur.Start, cur.End = n-len(lines), n-1
		if cur.Heading != "" || strings.TrimSpace(cur.Text) != "" {
			out = append(out, cur)
		}
		lines = nil
	}
	for _, line := range strings.Split(body, "\n") {
		n++
		trimmed := strings.TrimLeft(line, " ")
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) {
				fence = ""
			}
			lines = append(lines, line)
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fence = trimmed[:3]
			lines = append(lines, line)
			continue
		}
		m := atxHeading.FindStringSubmatch(line)
		if m == nil {
			lines = append(lines, line)
			continue
		}
		flush()
		level := len(m[1])
		heading := strings.TrimSpace(m[2])
		if metaLevel != 0 && level <= metaLevel {
			metaLevel = 0
		}
		if metaLevel == 0 && IsMetaHeading(heading) {
			metaLevel = level
		}
		cur = Section{Heading: heading, Level: level, Meta: metaLevel != 0}
		lines = []string{line}
	}
	n++
	flush()
	return out
}

// normalizeSpace collapses every run of whitespace into one space.
func normalizeSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
