package web

import (
	"html/template"
	"net/url"
)

var templateFuncs = template.FuncMap{
	"plural":          plural,
	"noteHref":        noteHref,
	"gapHref":         gapHref,
	"topicHref":       topicHref,
	"noteInTopicHref": notesHref,
	"warningHref":     warningHref,
	"claimsHref":      claimsHref,
	"claimsPanelHref": claimsPanelHref,
	"percent":         percent,
	"modelOnly":       func(model string) modelsView { return modelsView{Model: model} },
	"verdictLabel":    verdictLabel,
	"verdictIcon":     verdictIcon,
	"tierLabel":       tierLabel,
	"scores":          func() []int { return []int{1, 2, 3, 4, 5} },
	"criteria":        func() []criterion { return feedbackCriteria },
	"historyHref":     historyHref,
	"conflictHref":    conflictHref,
	"challengeHref":   challengeHref,
	"countdown":       countdown,
	"multiplier":      multiplier,
	"optionKey":       func(i int) string { return string(rune('A' + i)) },
	"refusal":         refusalText,
}

// percent is done as a whole percentage of total, 0 when total is 0.
func percent(done, total int) int {
	if total <= 0 {
		return 0
	}
	return min(100, done*100/total)
}

// warningHref selects the Note at path in the warnings list.
func warningHref(path string) string { return "/warnings?path=" + url.QueryEscape(path) }

// plural picks the singular or plural word for n.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// topicHref filters the Note list by Topic ("" for every Note).
func topicHref(topic string) string { return notesHref(topic, "") }

func notesHref(topic, path string) string {
	q := url.Values{}
	if topic != "" {
		q.Set("topic", topic)
	}
	if path != "" {
		q.Set("path", path)
	}
	if len(q) == 0 {
		return "/notes"
	}
	return "/notes?" + q.Encode()
}

// criterion is one dimension of Question Feedback.
type criterion struct {
	Name  string // the form field prefix
	Label string
	Hint  string
}

var feedbackCriteria = []criterion{
	{Name: "correctness", Label: "Correção", Hint: "A pergunta e a resposta esperada concordam com a nota?"},
	{Name: "clarity", Label: "Clareza", Hint: "A pergunta é inequívoca e não entrega a resposta?"},
	{Name: "relevance", Label: "Relevância", Hint: "Testa algo que vale lembrar, e não um detalhe?"},
}
