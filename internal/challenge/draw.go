package challenge

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Source is what a Question is about.
type Source string

// Question sources.
const (
	SourceClaim Source = "claim"
	SourceLink  Source = "link"
)

// Format is a Question's answer format.
type Format string

// Question formats. Only the auto-checked ones take part in a Challenge.
const (
	FormatMultipleChoice Format = "multiple-choice"
	FormatCloze          Format = "cloze"
	FormatTrueFalse      Format = "true-false"
	FormatOpen           Format = "open"
)

// AutoChecked reports whether answers in format f can be checked without
// the LLM, which a Challenge requires.
func (f Format) AutoChecked() bool {
	return f == FormatMultipleChoice || f == FormatCloze || f == FormatTrueFalse
}

// Question is what the Challenge rules need to know about a Question of the
// Topic. The caller maps its stored Questions to this shape.
type Question struct {
	ID     string `json:"id"`
	Source Source `json:"source"`
	Format Format `json:"format"`
	// Seen is whether the user has already answered it in a Daily Review.
	Seen bool `json:"seen"`
	// Text is the prompt, and Options the choices shown, if any. Both set
	// the time budget.
	Text    string   `json:"text"`
	Options []string `json:"options,omitempty"`
}

// Eligible returns the distinct Questions a Challenge of kind k may draw
// from: seen, auto-checked and from the Kind's source. The caller passes the
// Questions of one Topic. The result is sorted by ID, so a draw depends only
// on the RNG and not on the order the caller listed them in. When an ID
// repeats, the first occurrence is kept.
func Eligible(k Kind, questions []Question) []Question {
	seen := make(map[string]bool, len(questions))
	out := make([]Question, 0, len(questions))
	for _, q := range questions {
		if !q.Seen || !q.Format.AutoChecked() || q.Source != k.Source() || seen[q.ID] {
			continue
		}
		seen[q.ID] = true
		out = append(out, q)
	}
	slices.SortStableFunc(out, func(a, b Question) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// Missing returns how many more eligible Questions level l needs, or 0 when
// eligible is enough.
func Missing(eligible int, l Level) int {
	return max(l.Spec().Questions-eligible, 0)
}

// RNG is the random source for a draw. *math/rand/v2.Rand satisfies it.
type RNG interface {
	// IntN returns a uniform int in [0, n).
	IntN(n int) int
}

// Draw is the Questions drawn for one run, in the order they are asked, or
// how many are missing when the level is blocked.
type Draw struct {
	Questions []Question `json:"questions,omitempty"`
	Missing   int        `json:"missing,omitempty"`
}

// Blocked reports whether the level cannot start for lack of Questions.
func (d Draw) Blocked() bool { return d.Missing > 0 }

// BlockedReason is the UI copy for a blocked level, or "" when it is not.
func (d Draw) BlockedReason() string {
	switch {
	case d.Missing <= 0:
		return ""
	case d.Missing == 1:
		return "falta 1 pergunta vista"
	default:
		return fmt.Sprintf("faltam %d perguntas vistas", d.Missing)
	}
}

// DrawQuestions draws the Questions for a run of ch from the Topic's
// Questions. It draws without replacement, so no Question repeats within a
// run, in a random order from rng. If fewer distinct Questions are eligible
// than the level needs, the Draw is blocked and says how many are missing.
func DrawQuestions(ch Challenge, questions []Question, rng RNG) (Draw, error) {
	if err := ch.Validate(); err != nil {
		return Draw{}, err
	}
	pool := Eligible(ch.Kind, questions)
	n := ch.Level.Spec().Questions
	if missing := Missing(len(pool), ch.Level); missing > 0 {
		return Draw{Missing: missing}, nil
	}
	// Partial Fisher-Yates: the first n slots end up a uniform sample.
	for i := range n {
		j := i + rng.IntN(len(pool)-i)
		pool[i], pool[j] = pool[j], pool[i]
	}
	return Draw{Questions: slices.Clip(pool[:n])}, nil
}

// Time budget constants. A Question costs a fixed reading time plus a time
// per word of its prompt and options. A typical short multiple-choice
// Question (a 12-word prompt and four 3-word options, 24 words) costs
// 5 s + 24 × 0.3 s = 12.2 s, so a level 1 run of ten lands near 2:00.
const (
	// ReadingBase covers orienting on a new Question and picking an answer.
	ReadingBase = 5 * time.Second
	// PerWord is 200 words a minute, a careful reading pace for technical
	// text.
	PerWord = 300 * time.Millisecond
)

// Words counts the words of a Question's prompt and options.
func (q Question) Words() int {
	n := len(strings.Fields(q.Text))
	for _, o := range q.Options {
		n += len(strings.Fields(o))
	}
	return n
}

// ReadingTime is the full time budget of one Question.
func (q Question) ReadingTime() time.Duration {
	return ReadingBase + time.Duration(q.Words())*PerWord
}

// TimeBudget is the time a run of level l allows for the drawn Questions:
// the level's share of their reading time, truncated to whole seconds.
func TimeBudget(questions []Question, l Level) time.Duration {
	var total time.Duration
	for _, q := range questions {
		total += q.ReadingTime()
	}
	return (total * time.Duration(l.Spec().TimeSharePercent) / 100).Truncate(time.Second)
}
