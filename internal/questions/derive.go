package questions

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/us0p/alexandria-app/internal/claims"
)

// Blank replaces the key word of a cloze.
const Blank = "_____"

// minClozeWord is the shortest word worth blanking.
const minClozeWord = 4

var wordRe = regexp.MustCompile(`[\p{L}\p{N}][\p{L}\p{N}_'-]*[\p{L}\p{N}]|[\p{L}\p{N}]`)

// Cloze derives a cloze from a Claim without the LLM: the Claim's text with
// its key word blanked. The key word is the longest content word that also
// appears in the source passage (the Note's own term), or the longest
// content word when none does; ties go to the first. ok is false when the
// Claim has no word worth blanking.
func Cloze(c claims.Claim, tier Tier) (q Question, ok bool) {
	inQuote := map[string]bool{}
	for _, w := range wordRe.FindAllString(c.Quote, -1) {
		inQuote[strings.ToLower(w)] = true
	}
	var best string
	bestScore := -1
	for _, w := range wordRe.FindAllString(c.Text, -1) {
		n := utf8.RuneCountInString(w)
		if n < minClozeWord || claims.IsStopWord(w) || !hasLetter(w) {
			continue
		}
		score := n
		if inQuote[strings.ToLower(w)] {
			score += 100
		}
		if score > bestScore {
			best, bestScore = w, score
		}
	}
	if best == "" {
		return Question{}, false
	}
	re := regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}])` + regexp.QuoteMeta(best) + `($|[^\p{L}\p{N}])`)
	prompt := re.ReplaceAllString(c.Text, "${1}"+Blank+"${2}")
	return withID(Question{ClaimID: c.ID, Format: FormatCloze, Tier: tier, Prompt: prompt, Answer: best, Language: c.Language}), true
}

func hasLetter(w string) bool {
	for _, r := range w {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

// TrueStatement derives a true/false Question from a Claim without the LLM:
// the Claim itself, which is true.
func TrueStatement(c claims.Claim, tier Tier) Question {
	truth := true
	return withID(Question{ClaimID: c.ID, Format: FormatTrueFalse, Tier: tier, Prompt: c.Text, Answer: c.Text, Truth: &truth, Language: c.Language})
}
