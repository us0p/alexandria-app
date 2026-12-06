package questions

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/eventlog"
)

// ClozeDistractorCount is how many wrong words a cloze offers beside the
// answer: four choices in all.
const ClozeDistractorCount = 3

// ClozeDistractors records the wrong words offered beside the blanked word
// of a stored cloze Question in a Challenge. The Question is not changed,
// since its id comes from its content: the words are kept next to it so the
// question pool keeps them and the choices stay the same on every run.
// Language is the language the Question was shown in, because a Translation
// changes the blanked word.
type ClozeDistractors struct {
	QuestionID string           `json:"questionId"`
	Language   applang.Language `json:"language,omitempty"`
	Words      []string         `json:"words"`
}

// DistractorsKind is the event that records ClozeDistractors.
var DistractorsKind = eventlog.NewKind[ClozeDistractors]("question.distractors_added", 1)

// DeriveClozeDistractors picks up to n wrong words for a cloze whose
// blanked word is answer, from the words of sources (the other Claims of
// the Topic), without the LLM. A word is a candidate when it is a content
// word, differs from the answer and does not already show in the prompt.
// The closest come first: same capitalization, a similar length, then a
// shared ending or beginning. Ties break alphabetically, so the same
// sources always give the same words.
func DeriveClozeDistractors(answer, prompt string, sources []string, n int) []string {
	skip := map[string]bool{normalize(answer): true}
	for _, w := range wordRe.FindAllString(prompt, -1) {
		skip[normalize(w)] = true
	}
	type cand struct {
		word  string
		score [4]int
	}
	var cands []cand
	for _, src := range sources {
		for _, w := range wordRe.FindAllString(src, -1) {
			key := normalize(w)
			if utf8.RuneCountInString(w) < 3 || claims.IsStopWord(w) || !hasLetter(w) || skip[key] {
				continue
			}
			skip[key] = true
			cands = append(cands, cand{w, [4]int{
				boolInt(capitalized(w) != capitalized(answer)),
				absInt(utf8.RuneCountInString(w) - utf8.RuneCountInString(answer)),
				-commonSuffix(key, normalize(answer)),
				-commonPrefix(key, normalize(answer)),
			}})
		}
	}
	slices.SortFunc(cands, func(a, b cand) int {
		if c := slices.Compare(a.score[:], b.score[:]); c != 0 {
			return c
		}
		return strings.Compare(strings.ToLower(a.word), strings.ToLower(b.word))
	})
	var out []string
	for _, c := range cands {
		if len(out) == n {
			break
		}
		out = append(out, c.word)
	}
	return out
}

// WithChoices returns the cloze q offered as choices: the answer first,
// then the words. The caller shuffles them for the run. A cloze with fewer
// than ClozeDistractorCount distinct words besides the answer is returned
// unchanged, to be answered by typing.
func WithChoices(q Question, words []string) Question {
	opts := []string{q.Answer}
	seen := map[string]bool{normalize(q.Answer): true}
	for _, w := range words {
		if k := normalize(w); k != "" && !seen[k] && len(opts) <= ClozeDistractorCount {
			seen[k] = true
			opts = append(opts, w)
		}
	}
	if len(opts) < ClozeDistractorCount+1 {
		return q
	}
	q.Options, q.Correct = opts, 0
	return q
}

func capitalized(w string) bool {
	r, _ := utf8.DecodeRuneInString(w)
	return unicode.IsUpper(r)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func commonSuffix(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	n := 0
	for n < len(ra) && n < len(rb) && ra[len(ra)-1-n] == rb[len(rb)-1-n] {
		n++
	}
	return n
}

func commonPrefix(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	n := 0
	for n < len(ra) && n < len(rb) && ra[n] == rb[n] {
		n++
	}
	return n
}
