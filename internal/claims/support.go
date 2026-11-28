package claims

import (
	"regexp"
	"strings"
	"unicode"
)

// MinSupport is the share of a statement's content words that must appear,
// as the same word or the same stem, in the lines it rests on (or in the
// headings above them). It was calibrated on testdata/recursion.md (see
// TestSupportCalibration): faithful paraphrases score 0.75 or more, and
// statements the lines do not back score 0.5 or less.
const MinSupport = 0.6

// Support scores how well the referenced lines back a statement: the share,
// from 0 to 1, of the statement's content words found in lines or context.
// lines is the passage itself; context is the headings and title above it,
// which often carry the subject a statement names ("Tail-call is not
// available in Go" under "### Tail-Call"). At least one word must come from
// lines, otherwise the score is 0: a heading alone supports nothing.
func Support(statement, lines, context string) float64 {
	words := contentStems(statement)
	if len(words) == 0 {
		return 0
	}
	inLines := stemSet(lines)
	inContext := stemSet(context)
	found, fromLines := 0, 0
	for w := range words {
		switch {
		case inLines[w]:
			found++
			fromLines++
		case inContext[w]:
			found++
		}
	}
	if fromLines == 0 {
		return 0
	}
	return float64(found) / float64(len(words))
}

// Supported reports whether Support reaches MinSupport.
func Supported(statement, lines, context string) bool {
	return Support(statement, lines, context) >= MinSupport
}

var (
	// markdownLink keeps a link's text and drops its target.
	markdownLink = regexp.MustCompile(`\]\([^)]*\)`)
	bareURL      = regexp.MustCompile(`[a-z][a-z0-9+.-]*://\S+`)
)

// words normalizes s (case, accents, Markdown, link targets, punctuation)
// and splits it into words of letters and digits.
func words(s string) []string {
	s = markdownLink.ReplaceAllString(s, "]")
	s = strings.ToLower(s)
	s = bareURL.ReplaceAllString(s, " ")
	s = foldAccents(s)
	return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

func stemSet(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range words(s) {
		out[stem(w)] = true
	}
	return out
}

// contentStems are the stems of the words of s that carry meaning: no stop
// words, no single letters.
func contentStems(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range words(s) {
		if len([]rune(w)) < 2 || stopWords[w] {
			continue
		}
		out[stem(w)] = true
	}
	return out
}

// stemSuffixes are stripped, longest first, before a word is cut to
// stemLength: a light English and Portuguese stemmer, enough to match
// "calls" with "call" and "copying" with "copy".
var stemSuffixes = []string{"mente", "coes", "cao", "ing", "ies", "es", "ed", "ly", "s"}

// stemLength is how many letters of a word make its stem, so "recursion"
// matches "recursive" and "simple" matches "simplicity".
const stemLength = 5

func stem(w string) string {
	for _, suf := range stemSuffixes {
		if len(w) > len(suf)+2 && strings.HasSuffix(w, suf) {
			w = strings.TrimSuffix(w, suf)
			if suf == "ies" {
				w += "y"
			}
			break
		}
	}
	if r := []rune(w); len(r) > stemLength {
		return string(r[:stemLength])
	}
	return w
}

var accents = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ã", "a", "ä", "a",
	"é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i",
	"ó", "o", "ò", "o", "ô", "o", "õ", "o", "ö", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u",
	"ç", "c", "ñ", "n",
)

func foldAccents(s string) string { return accents.Replace(s) }

// stopWords are English and Portuguese function words (accents folded),
// plus the verbs every definition uses: they say nothing about whether a
// passage backs a statement.
//
//nolint:misspell // Portuguese words such as "eles" are not English typos.
var stopWords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`
		a an the and or but nor not no so if then than that this these those there here
		is are was were be been being am do does did done has have had having
		of in on at to for from by with without into onto over under about as per via
		it its it's itself they them their theirs we our you your he she his her i me my
		which who whom whose what when where why how all any each every some such
		can could may might must shall should will would also only just very more most less
		other another same own one ones both either neither too much many few
		o os um uma uns umas e ou mas nem nao sim se entao que este esta estes estas esse essa
		esses essas isso isto aquele aquela aquilo ser sao foi foram era eram sera estar esta
		estao tem ter tinha ha de do da dos das em no na nos nas ao aos pelo pela pelos pelas
		por para com sem sobre entre como quando onde porque qual quais quem cujo seu sua seus
		suas ele ela eles elas voce nos lhe lhes mais menos muito muitos muita muitas tambem
		so ja ainda pode podem deve devem cada todo toda todos todas outro outra outros outras
	`) {
		m[w] = true
	}
	return m
}()

// IsStopWord reports whether w is an English or Portuguese function word,
// one that says nothing about a statement's subject.
func IsStopWord(w string) bool { return stopWords[foldAccents(strings.ToLower(w))] }
