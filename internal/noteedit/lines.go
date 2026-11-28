// Package noteedit holds Note Edits: the changes the app proposes to files
// of the Library, the Change Review that approves them, the Note History of
// the ones applied, and the three-way merge behind reverts and Edit
// Conflicts (ADR 0001, ADR 0004).
//
// The package is pure. It takes file contents as bytes and returns new
// contents, patches and event payloads; reading and writing the Library,
// the LLM and the clock come in from the caller.
//
// Texts are handled as lines that keep their terminators ("a\n", "b\r\n",
// and a last line without one), so joining the lines gives back every byte
// of the file, line endings and a missing final newline included.
package noteedit

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// Hash is the hex sha256 of a file's contents, the same as library.Note.Hash.
func Hash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// SplitLines splits s into lines that keep their "\n" terminator. The last
// line has none when s does not end with a newline. An empty s has no lines.
func SplitLines(s string) []string {
	var out []string
	for s != "" {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			out = append(out, s)
			break
		}
		out = append(out, s[:i+1])
		s = s[i+1:]
	}
	return out
}

// JoinLines concatenates lines; it is the inverse of SplitLines.
func JoinLines(lines []string) string {
	return strings.Join(lines, "")
}

// lineEnding is the line terminator a text uses: "\r\n" when its first line
// break is one, otherwise "\n".
func lineEnding(s string) string {
	i := strings.IndexByte(s, '\n')
	if i > 0 && s[i-1] == '\r' {
		return "\r\n"
	}
	return "\n"
}

// trimEOL removes a line's terminator.
func trimEOL(line string) string {
	line = strings.TrimSuffix(line, "\n")
	return strings.TrimSuffix(line, "\r")
}

// eolOf returns a line's terminator: "\r\n", "\n" or "".
func eolOf(line string) string {
	switch {
	case strings.HasSuffix(line, "\r\n"):
		return "\r\n"
	case strings.HasSuffix(line, "\n"):
		return "\n"
	}
	return ""
}

func equalLines(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
