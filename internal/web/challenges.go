package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/us0p/alexandria-app/internal/challenge"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// ChallengeWorkspace is the Challenge side of an open Library.
// *workspace.Workspace satisfies it; a Workspace that does not (the
// in-memory one) has no Challenges.
type ChallengeWorkspace interface {
	ChallengeTopics(ctx context.Context) ([]workspace.TopicChallenge, error)
	OpenChallenge(ctx context.Context) (workspace.ChallengeRun, bool, error)
	StartChallenge(ctx context.Context, topic string, level challenge.Level) (workspace.ChallengeRun, error)
	ChallengeRun(ctx context.Context, runID string) (workspace.ChallengeRun, error)
	AnswerChallenge(ctx context.Context, runID string, pos int, r questions.Response) (workspace.ChallengeRun, error)
	AbandonChallenge(ctx context.Context, runID string) (workspace.ChallengeRun, error)
}

func (s *Server) registerChallenges() {
	s.mux.HandleFunc("GET /challenges", s.page(s.challengesPage))
	s.mux.HandleFunc("GET /challenges/prepare", s.handlePrepareChallenge)
	s.mux.HandleFunc("POST /challenges/start", s.handleStartChallenge)
	s.mux.HandleFunc("GET /challenges/runs/{id}", s.handleChallengeRun)
	s.mux.HandleFunc("POST /challenges/runs/{id}/answer", s.handleChallengeAnswer)
	s.mux.HandleFunc("POST /challenges/runs/{id}/leave", s.handleLeaveChallenge)
}

func (s *Server) challengeWorkspace() ChallengeWorkspace {
	cw, _ := s.currentWorkspace().(ChallengeWorkspace)
	return cw
}

func (s *Server) libraryOpen() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current != nil
}

// challengesView is the "Desafios" screen: every Topic with its levels.
type challengesView struct {
	Notice *notice
	// Unavailable is set when no Library with Challenges is open.
	Unavailable bool
	// Topics are the Topics with Claims, the most seen first; Empty
	// names the Topics with no Claims yet.
	Topics []workspace.TopicChallenge
	Empty  []string
	// Open is a run in progress, to continue.
	Open *workspace.ChallengeRun
	// TopicLevels is the Topic Level of each Topic.
	TopicLevels map[string]int
}

func (s *Server) challengesPage(url.Values) appView {
	return s.challenges(context.Background(), nil)
}

func (s *Server) challenges(ctx context.Context, n *notice) appView {
	v := &challengesView{Notice: n}
	out := appView{Open: s.libraryOpen(), Screen: "challenges", Challenges: v}
	cw := s.challengeWorkspace()
	if cw == nil {
		v.Unavailable = true
		return out
	}
	topics, err := cw.ChallengeTopics(ctx)
	if err != nil {
		s.log.Error("read challenges", "err", err)
		if v.Notice == nil {
			v.Notice = s.fail("challenges.read_error")
		}
		return out
	}
	for _, t := range topics {
		if t.Claims == 0 {
			v.Empty = append(v.Empty, t.Topic)
			continue
		}
		v.Topics = append(v.Topics, t)
	}
	slices.SortStableFunc(v.Topics, func(a, b workspace.TopicChallenge) int { return cmp.Compare(b.Seen, a.Seen) })
	v.TopicLevels = s.topicLevels(ctx)
	if r, ok, err := cw.OpenChallenge(ctx); err != nil {
		s.log.Error("read open challenge", "err", err)
	} else if ok {
		v.Open = &r
	}
	return out
}

// challengeView is one screen of a Challenge run, in full-screen focus
// mode.
type challengeView struct {
	// Screen is "preparing", "question" or "outcome".
	Screen string
	Notice *notice
	Topic  string
	Level  challenge.Level
	// Kind is the Timed or the Connection Challenge (M8).
	Kind challenge.Kind
	// Retry offers to try the preparation again after it failed.
	Retry bool

	RunID string
	// HUD: Position is 1-based; RemainingMS feeds the display countdown.
	Position    int
	Total       int
	Remaining   string
	RemainingMS int64
	Combo       int
	Question    *challengeQuestion
	// Last says how the previous answer went.
	Last    *lastAnswer
	Outcome *outcomeView
}

type challengeQuestion struct {
	Pos     int
	Prompt  string
	Format  questions.Format
	Tier    questions.Tier
	Options []string
}

type lastAnswer struct {
	Correct  bool
	Expected string
}

type outcomeView struct {
	// Completed is a run that ended in time; Cleared is one that also
	// completes its level: flawless (M12), or recorded under the old rule.
	Completed bool
	Cleared   bool
	Impecavel bool
	Abandoned bool
	Questions int
	Answered  int
	Correct   int
	Combo     int
	// Multiplier is shown as "1,33×".
	Multiplier string
	TimeLeft   string
	XP         int
	XPReason   string
	Coins      int
	NewRecord  bool
	Unlocked   challenge.Level
	Wrong      []wrongAnswer
	// Next offers the level this run unlocked, and Again a replay of its
	// own level, each only when it can be played now.
	Next  *levelAction
	Again *levelAction
}

// levelAction is a level to play from the outcome screen: a link when it
// is playable now, otherwise why it is not.
type levelAction struct {
	Level    challenge.Level
	Playable bool
	Blocked  string
}

// NextPlayable reports whether the unlocked level can be played now, so it
// is the primary action.
func (v *outcomeView) NextPlayable() bool { return v.Next != nil && v.Next.Playable }

// Blockers are the offered levels that cannot be played now, with why.
func (v *outcomeView) Blockers() []*levelAction {
	var out []*levelAction
	for _, a := range []*levelAction{v.Next, v.Again} {
		if a != nil && !a.Playable {
			out = append(out, a)
		}
	}
	return out
}

func (s *Server) actionFor(levels [3]workspace.ChallengeLevel, l challenge.Level) *levelAction {
	if !l.Valid() {
		return nil
	}
	cl := levels[l-1]
	a := &levelAction{Level: l, Playable: cl.Playable()}
	switch {
	case cl.Level != l:
		// The Topic is gone from the Notes: nothing to play.
		a.Playable, a.Blocked = false, s.t("challenges.topic_gone")
	case !cl.Unlocked:
		a.Blocked = s.t("challenges.finish_level", "level", l-1)
	case !a.Playable:
		a.Blocked = s.t("challenges.missing", "count", cl.Missing)
	}
	return a
}

type wrongAnswer struct {
	Prompt   string
	Response string
	Expected string
}

// countdown renders a duration as m:ss, rounding up to the whole second
// so the display never shows 0:00 while time is left.
func countdown(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	sec := int((d + time.Second - 1) / time.Second)
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}

// multiplier renders a Combo multiplier the Brazilian way: "1,33×".
func multiplier(m float64) string {
	return strings.Replace(strconv.FormatFloat(math.Round(m*100)/100, 'f', 2, 64), ".", ",", 1) + "×"
}

// prompt is the Question's text, or a stand-in when it was purged with its
// Claim: a run keeps its history after a Purge, but not the Question's text.
func (s *Server) prompt(q questions.Stored) string {
	if q.ID == "" {
		return s.t("challenges.purged")
	}
	return q.Prompt
}

// expected says the right answer to a Question in words.
func (s *Server) expected(q questions.Stored) string {
	if q.ID == "" {
		return "—"
	}
	if q.Format == questions.FormatTrueFalse && q.Truth != nil {
		if *q.Truth {
			return s.t("challenges.true")
		}
		return s.t("challenges.false_because", "answer", q.Answer)
	}
	return q.Answer
}

func (s *Server) challengeScreen(r workspace.ChallengeRun) *challengeView {
	v := &challengeView{
		RunID: r.ID, Topic: r.Challenge.Topic, Level: r.Challenge.Level, Kind: r.Challenge.Kind, Total: len(r.Items), Combo: r.Combo,
	}
	if n := len(r.Answers); n > 0 {
		a := r.Answers[n-1]
		v.Last = &lastAnswer{Correct: a.Correct}
		if !a.Correct {
			v.Last.Expected = s.expected(r.Questions[a.Position])
		}
	}
	pos := r.Next()
	if pos < 0 {
		v.Screen, v.Outcome = "outcome", s.outcomeOf(r)
		return v
	}
	q := r.Questions[pos]
	v.Screen, v.Position = "question", pos+1
	v.Remaining, v.RemainingMS = countdown(r.Remaining), r.Remaining.Milliseconds()
	v.Question = &challengeQuestion{Pos: pos, Prompt: s.prompt(q), Format: q.Format, Tier: q.Tier, Options: q.Options}
	return v
}

func (s *Server) outcomeOf(r workspace.ChallengeRun) *outcomeView {
	o, rw := r.Outcome, r.Reward
	if o == nil || rw == nil {
		return &outcomeView{}
	}
	v := &outcomeView{
		Completed: o.Completed, Cleared: o.Clears(), Impecavel: challenge.EarnsImpecavel(*o), Abandoned: r.Abandoned,
		Questions: o.Questions, Answered: o.Answered, Correct: o.Correct, Combo: o.Combo,
		Multiplier: multiplier(o.Multiplier), TimeLeft: countdown(o.TimeLeft),
		XP: rw.XP, Coins: rw.Coins, NewRecord: rw.NewRecord, Unlocked: rw.Unlocked,
		Next: s.actionFor(r.Levels, rw.Unlocked), Again: s.actionFor(r.Levels, r.Challenge.Level),
	}
	switch {
	case o.Completed && rw.FirstCompletion:
		v.XPReason = s.t("challenges.xp_first")
	case o.Completed && !o.Clears() && rw.NewRecord:
		v.XPReason = s.t("challenges.xp_mistakes_record")
	case o.Completed && !o.Clears():
		v.XPReason = s.t("challenges.xp_mistakes")
	case o.Completed && rw.NewRecord:
		v.XPReason = s.t("challenges.xp_record")
	case o.Completed:
		v.XPReason = s.t("challenges.xp_no_record")
	case rw.XP > 0:
		v.XPReason = s.t("challenges.xp_partial", "answered", o.Answered, "total", o.Questions)
	case rw.PartialXPWithheld:
		v.XPReason = s.t("challenges.xp_withheld")
	default:
		v.XPReason = s.t("challenges.xp_none")
	}
	for _, a := range r.Answers {
		if a.Correct || a.Position < 0 || a.Position >= len(r.Questions) {
			continue
		}
		q := r.Questions[a.Position]
		v.Wrong = append(v.Wrong, wrongAnswer{Prompt: s.prompt(q), Response: a.Response, Expected: s.expected(q)})
	}
	return v
}

func (s *Server) showChallenge(w http.ResponseWriter, r *http.Request, v *challengeView) {
	s.show(w, r, appView{Open: true, Screen: "challenge", Focus: true, Challenge: v})
}

// challengeUnavailable explains, on the "Desafios" screen, that no Library
// with Challenges is open.
func (s *Server) challengeUnavailable(w http.ResponseWriter, r *http.Request) {
	s.show(w, r, s.challenges(r.Context(), nil))
}

// challengeHref prepares a run of a Topic's level.
func challengeHref(topic string, level challenge.Level) string {
	return "/challenges/prepare?" + url.Values{"topic": {topic}, "level": {strconv.Itoa(int(level))}}.Encode()
}

func challengeOf(q url.Values) (string, challenge.Level, bool) {
	n, err := strconv.Atoi(q.Get("level"))
	topic := strings.TrimSpace(q.Get("topic"))
	return topic, challenge.Level(n), err == nil && topic != "" && challenge.Level(n).Valid()
}

// handlePrepareChallenge shows the "Preparando o desafio…" step. It posts
// the start by itself: the Questions are prepared, and the clock starts,
// in that request.
func (s *Server) handlePrepareChallenge(w http.ResponseWriter, r *http.Request) {
	if s.challengeWorkspace() == nil {
		s.challengeUnavailable(w, r)
		return
	}
	topic, level, ok := challengeOf(r.URL.Query())
	if !ok {
		s.show(w, r, s.challenges(r.Context(), s.fail("challenges.invalid")))
		return
	}
	s.showChallenge(w, r, &challengeView{Screen: "preparing", Topic: topic, Level: level, Kind: kindOf(r.URL.Query())})
}

func (s *Server) handleStartChallenge(w http.ResponseWriter, r *http.Request) {
	cw := s.challengeWorkspace()
	if cw == nil {
		s.challengeUnavailable(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		s.show(w, r, s.challenges(r.Context(), s.fail("error.invalid_form")))
		return
	}
	topic, level, ok := challengeOf(r.PostForm)
	if !ok {
		s.show(w, r, s.challenges(r.Context(), s.fail("challenges.invalid")))
		return
	}
	kind := kindOf(r.PostForm)
	var (
		run workspace.ChallengeRun
		err error
	)
	if kind == challenge.KindConnection {
		conn := s.connectionWorkspace()
		if conn == nil {
			s.challengeUnavailable(w, r)
			return
		}
		run, err = conn.StartConnectionChallenge(r.Context(), topic, level)
	} else {
		run, err = cw.StartChallenge(r.Context(), topic, level)
	}
	var blocked *workspace.BlockedError
	switch {
	case errors.As(err, &blocked):
		s.show(w, r, s.challenges(r.Context(), s.info("challenges.level_blocked_notice", "level", level, "topic", topic, "reason", s.t("challenges.missing", "count", blocked.Missing))))
		return
	case errors.Is(err, challenge.ErrLevelLocked):
		s.show(w, r, s.challenges(r.Context(), s.info("challenges.finish_to_unlock", "previous", level-1, "topic", topic, "level", level)))
		return
	case err != nil:
		s.log.Error("start challenge", "topic", topic, "level", level, "err", err)
		s.showChallenge(w, r, &challengeView{
			Screen: "preparing", Topic: topic, Level: level, Kind: kind, Retry: true,
			Notice: s.fail("review.prepare_error", "reason", s.describeLLMError(err)),
		})
		return
	}
	w.Header().Set("HX-Push-Url", "/challenges/runs/"+url.PathEscape(run.ID))
	s.showChallenge(w, r, s.challengeScreen(run))
}

func (s *Server) runFor(w http.ResponseWriter, r *http.Request, get func(ChallengeWorkspace) (workspace.ChallengeRun, error)) (workspace.ChallengeRun, bool) {
	cw := s.challengeWorkspace()
	if cw == nil {
		s.challengeUnavailable(w, r)
		return workspace.ChallengeRun{}, false
	}
	run, err := get(cw)
	if err != nil {
		if !errors.Is(err, workspace.ErrUnknownRun) {
			s.log.Error("challenge run", "run", r.PathValue("id"), "err", err)
		}
		s.show(w, r, s.challenges(r.Context(), s.fail("challenges.not_found")))
		return run, false
	}
	return run, true
}

// handleChallengeRun shows a run: its next Question, or its outcome. The
// display countdown asks for it when it reaches zero, so a run whose time
// is up ends here as a timeout.
func (s *Server) handleChallengeRun(w http.ResponseWriter, r *http.Request) {
	run, ok := s.runFor(w, r, func(cw ChallengeWorkspace) (workspace.ChallengeRun, error) {
		return cw.ChallengeRun(r.Context(), r.PathValue("id"))
	})
	if ok {
		s.showChallenge(w, r, s.challengeScreen(run))
	}
}

func (s *Server) handleChallengeAnswer(w http.ResponseWriter, r *http.Request) {
	pos, err := strconv.Atoi(r.PostFormValue("position"))
	if err != nil {
		pos = -1
	}
	resp := questions.Response{Choice: -1, Text: strings.TrimSpace(r.PostFormValue("text")), True: r.PostFormValue("truth") == "true"}
	if c, err := strconv.Atoi(r.PostFormValue("choice")); err == nil {
		resp.Choice = c
	}
	run, ok := s.runFor(w, r, func(cw ChallengeWorkspace) (workspace.ChallengeRun, error) {
		return cw.AnswerChallenge(r.Context(), r.PathValue("id"), pos, resp)
	})
	if ok {
		s.showChallenge(w, r, s.challengeScreen(run))
	}
}

// handleLeaveChallenge leaves focus mode: the run ends as a timeout and the
// "Desafios" screen says what it earned.
func (s *Server) handleLeaveChallenge(w http.ResponseWriter, r *http.Request) {
	run, ok := s.runFor(w, r, func(cw ChallengeWorkspace) (workspace.ChallengeRun, error) {
		return cw.AbandonChallenge(r.Context(), r.PathValue("id"))
	})
	if !ok {
		return
	}
	n := s.info("challenges.ended")
	switch {
	case run.Abandoned && run.Reward != nil && run.Reward.PartialXPWithheld:
		n = s.info("challenges.left_no_xp")
	case run.Abandoned && run.Reward != nil:
		n = s.info("challenges.left_xp", "xp", run.Reward.XP)
	}
	w.Header().Set("HX-Push-Url", "/challenges")
	s.show(w, r, s.challenges(r.Context(), n))
}
