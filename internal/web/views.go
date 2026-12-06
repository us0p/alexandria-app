package web

import (
	"html/template"
	"net/url"

	"github.com/us0p/alexandria-app/internal/economy"
	"github.com/us0p/alexandria-app/internal/i18n"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/review"
	"github.com/us0p/alexandria-app/internal/workspace"
)

var templateFuncs = template.FuncMap{
	"noteHref":        noteHref,
	"gapHref":         gapHref,
	"topicHref":       topicHref,
	"noteInTopicHref": notesHref,
	"warningHref":     warningHref,
	"claimsHref":      claimsHref,
	"claimsPanelHref": claimsPanelHref,
	"percent":         percent,
	"modelOnly":       func(model string) modelsView { return modelsView{Model: model} },
	"verdictIcon":     verdictIcon,
	"rereadVals":      rereadVals,
	"scores":          func() []int { return []int{1, 2, 3, 4, 5} },
	"historyHref":     historyHref,
	"conflictHref":    conflictHref,
	"challengeHref":   challengeHref,
	"countdown":       countdown,
	"multiplier":      multiplier,
	"optionNumber":    func(i int) int { return i + 1 },
	"doubtNewHref":    doubtNewHref,
	"chatDomID":       chatDomID,
}

// funcsFor is the template function set of one language: the shared
// helpers plus every function that reads the text catalog.
//
//	{{t "key" "name" .Value "count" .N}}   text, escaped by html/template
//	{{th "key" "name" .Value}}             text with markup; string args are escaped
func funcsFor(lang i18n.Lang) template.FuncMap {
	fm := template.FuncMap{}
	for k, v := range templateFuncs {
		fm[k] = v
	}
	fm["t"] = func(key string, args ...any) string { return i18n.T(lang, key, args...) }
	// reviewTabLabel names the pinned tab of the Daily Review: the Question
	// or Correction on screen, or the session itself between them.
	fm["reviewTabLabel"] = func(v *reviewView) string {
		if v.Position > 0 && (v.Screen == "question" || v.Screen == "correction") {
			return i18n.T(lang, "review.tab_question", "n", v.Position)
		}
		if v.Session {
			return i18n.T(lang, "term.focus_session")
		}
		return i18n.T(lang, "term.daily_review")
	}
	fm["th"] = func(key string, args ...any) template.HTML {
		safe := make([]any, len(args))
		for i, a := range args {
			safe[i] = a
			if str, ok := a.(string); ok && i%2 == 1 {
				safe[i] = template.HTMLEscapeString(str)
			}
		}
		return template.HTML(i18n.T(lang, key, safe...)) //nolint:gosec // catalog text is trusted; arguments are escaped above
	}
	fm["lang"] = func() string { return string(lang) }
	helpFuncs(lang, fm)
	fm["verdictLabel"] = func(v review.Verdict) string { return verdictLabel(lang, v) }
	fm["tierLabel"] = func(t questions.Tier) string { return tierLabel(lang, t) }
	fm["criteria"] = func() []criterion { return feedbackCriteria(lang) }
	fm["refusal"] = func(err error) string { return refusalText(lang, err) }
	fm["achievementTitle"] = func(id economy.AchievementID) string { return i18n.T(lang, "achievement."+string(id)+".title") }
	fm["achievementDetail"] = func(id economy.AchievementID) string { return i18n.T(lang, "achievement."+string(id)+".detail") }
	fm["celebrationTitle"] = func(c workspace.Celebration) string {
		if c.Achievement != "" {
			return i18n.T(lang, "celebration.achievement", "title", i18n.T(lang, "achievement."+string(c.Achievement)+".title"))
		}
		return i18n.T(lang, "celebration.level_up", "topic", c.Topic, "level", c.Level)
	}
	fm["celebrationDetail"] = func(c workspace.Celebration) string {
		if c.Achievement != "" {
			return i18n.T(lang, "achievement."+string(c.Achievement)+".detail")
		}
		return i18n.T(lang, "celebration.level_up_detail")
	}
	fm["missionTitle"] = func(id economy.MissionID) string { return i18n.T(lang, "mission."+string(id)+".title") }
	fm["missionDetail"] = func(id economy.MissionID) string { return i18n.T(lang, "mission."+string(id)+".detail") }
	return fm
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

// feedbackCriteria are the three dimensions of Question Feedback, in the
// language of the interface.
func feedbackCriteria(lang i18n.Lang) []criterion {
	out := make([]criterion, 0, 3)
	for _, name := range []string{"correctness", "clarity", "relevance"} {
		out = append(out, criterion{
			Name:  name,
			Label: i18n.T(lang, "criterion."+name),
			Hint:  i18n.T(lang, "criterion."+name+".hint"),
		})
	}
	return out
}
