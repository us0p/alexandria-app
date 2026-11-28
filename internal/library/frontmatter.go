package library

import (
	"bytes"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// frontmatter is the YAML block at the top of a Note.
type frontmatter struct {
	ID      string   `yaml:"id"`
	Type    string   `yaml:"type"`
	Status  string   `yaml:"status"`
	Created string   `yaml:"created"`
	Tags    tagsList `yaml:"tags"`
}

// tagsList accepts a block list, an inline [a, b] list, or a single
// comma-separated string.
type tagsList []string

func (t *tagsList) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.SequenceNode:
		var items []string
		if err := n.Decode(&items); err != nil {
			return err
		}
		*t = items
	case yaml.ScalarNode:
		if n.Tag == "!!null" {
			*t = nil
			return nil
		}
		*t = strings.Split(n.Value, ",")
	default:
		return fmt.Errorf("tags: line %d: want a list", n.Line)
	}
	return nil
}

// splitFrontmatter separates a leading "---" YAML block from the body. ok is
// false when the file has no frontmatter, in which case body is all of src.
func splitFrontmatter(src []byte) (yamlBlock, body []byte, ok bool) {
	rest, found := cutLine(src, "---")
	if !found {
		return nil, src, false
	}
	for off := 0; off < len(rest); {
		end := bytes.IndexByte(rest[off:], '\n')
		line := rest[off:]
		next := len(rest)
		if end >= 0 {
			line = rest[off : off+end]
			next = off + end + 1
		}
		if s := strings.TrimRight(string(line), " \t\r"); s == "---" || s == "..." {
			return rest[:off], rest[next:], true
		}
		off = next
	}
	return nil, src, false
}

// cutLine reports whether src starts with a line equal to want (ignoring
// trailing spaces) and returns what follows that line.
func cutLine(src []byte, want string) ([]byte, bool) {
	src = bytes.TrimPrefix(src, []byte("\xef\xbb\xbf")) // UTF-8 BOM
	end := bytes.IndexByte(src, '\n')
	if end < 0 {
		return nil, false
	}
	if strings.TrimRight(string(src[:end]), " \t\r") != want {
		return nil, false
	}
	return src[end+1:], true
}

func parseFrontmatter(block []byte) (frontmatter, error) {
	var fm frontmatter
	if err := yaml.Unmarshal(block, &fm); err != nil {
		return frontmatter{}, err
	}
	return fm, nil
}

// cleanTopics trims tags, drops a leading '#', empties and duplicates.
func cleanTopics(tags []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, t := range tags {
		t = strings.TrimPrefix(strings.TrimSpace(t), "#")
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}
