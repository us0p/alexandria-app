package workspace

import (
	"context"
	"fmt"
	"slices"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/links"
	"github.com/us0p/alexandria-app/internal/llm"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/translation"
)

// ErrTranslationOff is returned when no LLM is set up for Translations.
var ErrTranslationOff = &llm.Error{Kind: llm.KindNotConfigured, Message: "as traduções estão desligadas", Code: llm.CodeTranslationOff}

// AppLanguage returns the App Language (ADR 0007). The Library's own choice
// (the last app.language_set in its log, the same on every device) wins; a
// Library that never chose falls back to this machine's setting
// (Config.AppLanguage), and then to applang.Default.
func (w *Workspace) AppLanguage(ctx context.Context) (applang.Language, error) {
	l, ok, err := projection.AppLanguage(ctx, w.cache.DB())
	if err != nil {
		return applang.Default, err
	}
	if ok {
		return l, nil
	}
	if w.defaultLang != nil {
		return w.defaultLang().OrDefault(), nil
	}
	return applang.Default, nil
}

// appLang is AppLanguage for callers that cannot do anything about an error:
// a cache that cannot be read fails the next query too.
func (w *Workspace) appLang(ctx context.Context) applang.Language {
	l, err := w.AppLanguage(ctx)
	if err != nil {
		return applang.Default
	}
	return l
}

// SetAppLanguage records the user's choice of App Language in the Library, so
// every device follows it. It only records the setting: nothing is translated
// until an item is shown in the new language (ADR 0007). Choosing the language
// already recorded changes nothing.
func (w *Workspace) SetAppLanguage(ctx context.Context, lang applang.Language) error {
	if !lang.Valid() {
		return fmt.Errorf("workspace: unknown app language %q", lang)
	}
	if cur, ok, err := projection.AppLanguage(ctx, w.cache.DB()); err != nil {
		return err
	} else if ok && cur == lang {
		return nil
	}
	_, err := record(ctx, w, applang.SetKind, applang.Set{Language: lang})
	return err
}

// TranslateNoteClaims translates the active Claims of the Note at path that
// are not in the App Language yet, for the Claims screen to call in the
// background. It returns how many it translated. A Budget that runs out
// keeps what was already translated and returns the Budget error; the rest
// is tried again on the next call. Claims already translated cost nothing.
func (w *Workspace) TranslateNoteClaims(ctx context.Context, path string) (int, error) {
	cs, err := projection.NoteClaims(ctx, w.cache.DB(), path)
	if err != nil {
		return 0, err
	}
	ids := make([]string, len(cs))
	for i, c := range cs {
		ids[i] = c.ID
	}
	return w.ensureTranslated(ctx, w.appLang(ctx), ids, nil)
}

// translateBest is ensureTranslated for the Daily Review and Challenges,
// which show the original text when a Translation cannot be made (no LLM, no
// Budget left); the error is for the caller to report, not to fail on.
func (w *Workspace) translateBest(ctx context.Context, claimIDs, questionIDs []string) error {
	if w.rv.cfg.NewTranslator == nil {
		return nil
	}
	_, err := w.ensureTranslated(ctx, w.appLang(ctx), claimIDs, questionIDs)
	return err
}

// ensureTranslated gives the Claims and Questions with these ids a
// Translation into lang when they are not written in lang and have none, in
// as few LLM calls as possible (one for up to translation.MaxBatch items),
// and records each as an event linked to its original. It returns how many
// items it translated; on an error it stops and keeps what it recorded.
func (w *Workspace) ensureTranslated(ctx context.Context, lang applang.Language, claimIDs, questionIDs []string) (int, error) {
	// One translation at a time, so a block being prepared and the Claims
	// screen never translate the same item twice.
	w.trMu.Lock()
	defer w.trMu.Unlock()
	src, err := w.pendingTranslations(ctx, lang, claimIDs, questionIDs)
	if err != nil || src.Len() == 0 {
		return 0, err
	}
	if w.rv.cfg.NewTranslator == nil {
		return 0, ErrTranslationOff
	}
	tr, err := w.rv.cfg.NewTranslator(ctx)
	if err != nil {
		return 0, err
	}
	tr.LLM = w.recordingLLM(tr.LLM)
	done := 0
	for _, part := range batches(src, translation.MaxBatch) {
		res, err := tr.Translate(ctx, lang, part)
		if err != nil {
			return done, err
		}
		for _, c := range res.Claims {
			if _, err := record(ctx, w, translation.ClaimKind, c); err != nil {
				return done, err
			}
			done++
		}
		for _, q := range res.Questions {
			if _, err := record(ctx, w, translation.QuestionKind, q); err != nil {
				return done, err
			}
			done++
		}
	}
	return done, nil
}

// pendingTranslations collects, from the ids given, the items that are shown
// in another language than lang and have no Translation into it.
func (w *Workspace) pendingTranslations(ctx context.Context, lang applang.Language, claimIDs, questionIDs []string) (translation.Source, error) {
	var src translation.Source
	db := w.cache.DB()
	for _, id := range dedupe(claimIDs) {
		if id == "" || links.IsItemID(id) {
			continue
		}
		row, ok, err := projection.ClaimByID(ctx, db, id)
		if err != nil {
			return src, err
		}
		if !ok {
			continue
		}
		c := row.Claim
		pending, err := projection.LocalizeClaim(ctx, db, &c, lang)
		if err != nil {
			return src, err
		}
		if pending {
			src.Claims = append(src.Claims, translation.ClaimSource{ID: id, Text: row.Text})
		}
	}
	for _, id := range dedupe(questionIDs) {
		s, ok, err := projection.QuestionByID(ctx, db, id)
		if err != nil {
			return src, err
		}
		if !ok {
			continue
		}
		pending, err := projection.LocalizeQuestion(ctx, db, &s, lang)
		if err != nil {
			return src, err
		}
		if pending {
			src.Questions = append(src.Questions, translation.QuestionSource{
				ID: id, Format: s.Format, Prompt: s.Prompt, Answer: s.Answer, Options: slices.Clone(s.Options), Correct: s.Correct,
			})
		}
	}
	return src, nil
}

// batches splits src into calls of at most n items, Claims first.
func batches(src translation.Source, n int) []translation.Source {
	var out []translation.Source
	var cur translation.Source
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur)
			cur = translation.Source{}
		}
	}
	for _, c := range src.Claims {
		if cur.Len() == n {
			flush()
		}
		cur.Claims = append(cur.Claims, c)
	}
	for _, q := range src.Questions {
		if cur.Len() == n {
			flush()
		}
		cur.Questions = append(cur.Questions, q)
	}
	flush()
	return out
}

func dedupe(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// questionByID returns a Question as it is shown in the App Language: its
// Translation when it has one, else the original.
func (w *Workspace) questionByID(ctx context.Context, id string) (questions.Stored, bool, error) {
	db := w.cache.DB()
	s, ok, err := projection.QuestionByID(ctx, db, id)
	if err != nil || !ok {
		return s, ok, err
	}
	_, err = projection.LocalizeQuestion(ctx, db, &s, w.appLang(ctx))
	return s, true, err
}

// showQuestions replaces each Question with the one shown in lang.
func (w *Workspace) showQuestions(ctx context.Context, lang applang.Language, qs []*questions.Question) error {
	for _, q := range qs {
		if q == nil {
			continue
		}
		s := questions.Stored{Question: *q}
		if _, err := projection.LocalizeQuestion(ctx, w.cache.DB(), &s, lang); err != nil {
			return err
		}
		*q = s.Question
	}
	return nil
}

// claimLanguage returns the language a Claim was written in, "" when unknown.
func (w *Workspace) claimLanguage(ctx context.Context, id string) (applang.Language, error) {
	return projection.WrittenLanguage(ctx, w.cache.DB(), true, id)
}

// shownClaims returns cs as they are shown in the App Language.
func (w *Workspace) shownClaims(ctx context.Context, cs []claims.Claim) ([]claims.Claim, error) {
	lang := w.appLang(ctx)
	out := slices.Clone(cs)
	for i := range out {
		if _, err := projection.LocalizeClaim(ctx, w.cache.DB(), &out[i], lang); err != nil {
			return nil, err
		}
	}
	return out, nil
}
