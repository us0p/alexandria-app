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
