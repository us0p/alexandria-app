package projection

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/us0p/alexandria-app/internal/applang"
	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/questions"
	"github.com/us0p/alexandria-app/internal/translation"
)

// Translations projects the App Language (ADR 0007): the Library's chosen
// language, the language every Claim and Question was written in, and the
// Translations of Claims and Questions.
//
// Events are applied in eventlog.Compare order on every device and after any
// rebuild, so both rules are deterministic: the last app.language_set wins,
// and when two devices translate the same item into the same language before
// their logs sync, the Translation that sorts first wins and the other is
// ignored. A Translation is keyed by the original's id and the language; the
// original's schedule, answers and Feedback live under that id in other
// projections and are never touched here.
type Translations struct{}

// Name implements cache.Projector.
func (Translations) Name() string { return "translations" }

// Version implements cache.Projector.
func (Translations) Version() int { return 1 }

// Migrate implements cache.Projector.
func (Translations) Migrate(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
	CREATE TABLE app_language (
		id       INTEGER PRIMARY KEY CHECK (id = 1),
		language TEXT NOT NULL,
		event_id TEXT NOT NULL,
		at_ns    INTEGER NOT NULL
	);
	CREATE TABLE written_language (
		kind     TEXT NOT NULL,
		item_id  TEXT NOT NULL,
		language TEXT NOT NULL,
		PRIMARY KEY (kind, item_id)
	);
	CREATE TABLE claim_translations (
		claim_id       TEXT NOT NULL,
		language       TEXT NOT NULL,
		text           TEXT NOT NULL,
		prompt_version INTEGER NOT NULL,
		model          TEXT NOT NULL,
		input_tokens   INTEGER NOT NULL,
		output_tokens  INTEGER NOT NULL,
		total_tokens   INTEGER NOT NULL,
		at_ns          INTEGER NOT NULL,
		event_id       TEXT NOT NULL,
		PRIMARY KEY (claim_id, language)
	);
	CREATE TABLE question_translations (
		question_id    TEXT NOT NULL,
		language       TEXT NOT NULL,
		prompt         TEXT NOT NULL,
		answer         TEXT NOT NULL,
		options        TEXT NOT NULL,
		prompt_version INTEGER NOT NULL,
		model          TEXT NOT NULL,
		input_tokens   INTEGER NOT NULL,
		output_tokens  INTEGER NOT NULL,
		total_tokens   INTEGER NOT NULL,
		at_ns          INTEGER NOT NULL,
		event_id       TEXT NOT NULL,
		PRIMARY KEY (question_id, language)
	);`)
	return err
}

// Kinds of item whose written language is recorded.
const (
	kindClaim    = "claim"
	kindQuestion = "question"
)

// Apply implements cache.Projector.
func (Translations) Apply(ctx context.Context, tx *sql.Tx, e eventlog.Event) error {
	if s, ok, err := applang.SetKind.Decode(e); err != nil || ok {
		if err != nil || !s.Language.Valid() {
			return nil // a malformed or unknown choice changes nothing
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO app_language (id, language, event_id, at_ns) VALUES (1, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET language = excluded.language, event_id = excluded.event_id, at_ns = excluded.at_ns`,
			s.Language, e.ID, e.At.UnixNano())
		return err
	}
	if c, ok, err := claims.ExtractedKind.Decode(e); err != nil || ok {
		if err != nil || !c.Language.Valid() {
			return nil
		}
		return setWritten(ctx, tx, kindClaim, c.ID, c.Language)
	}
	if q, ok, err := questions.GeneratedKind.Decode(e); err != nil || ok {
		if err != nil || !q.Language.Valid() {
			return nil
		}
		return setWritten(ctx, tx, kindQuestion, q.ID, q.Language)
	}
	if t, ok, err := translation.ClaimKind.Decode(e); err != nil || ok {
		if err != nil || t.ClaimID == "" || !t.Language.Valid() || strings.TrimSpace(t.Text) == "" {
			return nil
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO claim_translations
			(claim_id, language, text, prompt_version, model, input_tokens, output_tokens, total_tokens, at_ns, event_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (claim_id, language) DO NOTHING`,
			t.ClaimID, t.Language, t.Text, t.PromptVersion, t.Model, t.Usage.Input, t.Usage.Output, t.Usage.Total, e.At.UnixNano(), e.ID)
		return err
	}
	if t, ok, err := translation.QuestionKind.Decode(e); err != nil || ok {
		if err != nil || t.QuestionID == "" || !t.Language.Valid() || strings.TrimSpace(t.Prompt) == "" {
			return nil
		}
		options, err := json.Marshal(t.Options)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO question_translations
			(question_id, language, prompt, answer, options, prompt_version, model, input_tokens, output_tokens, total_tokens, at_ns, event_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (question_id, language) DO NOTHING`,
			t.QuestionID, t.Language, t.Prompt, t.Answer, string(options), t.PromptVersion, t.Model, t.Usage.Input, t.Usage.Output, t.Usage.Total, e.At.UnixNano(), e.ID)
		return err
	}
	return nil
}

func setWritten(ctx context.Context, tx *sql.Tx, kind, id string, lang applang.Language) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO written_language (kind, item_id, language) VALUES (?, ?, ?)
		ON CONFLICT (kind, item_id) DO NOTHING`, kind, id, lang)
	return err
}

// AppLanguage returns the language the Library chose, and whether it chose
// one at all.
func AppLanguage(ctx context.Context, q Querier) (applang.Language, bool, error) {
	var l applang.Language
	err := q.QueryRowContext(ctx, `SELECT language FROM app_language WHERE id = 1`).Scan(&l)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read app language: %w", err)
	}
	return l, l.Valid(), nil
}

// WrittenLanguage returns the language a Claim (isClaim) or a Question was
// written in, or "" when it is unknown: the item is older than the App
// Language.
func WrittenLanguage(ctx context.Context, q Querier, isClaim bool, id string) (applang.Language, error) {
	kind := kindQuestion
	if isClaim {
		kind = kindClaim
	}
	var l applang.Language
	err := q.QueryRowContext(ctx, `SELECT language FROM written_language WHERE kind = ? AND item_id = ?`, kind, id).Scan(&l)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read written language: %w", err)
	}
	return l, nil
}

// ClaimTranslation returns the Translation of a Claim into lang.
func ClaimTranslation(ctx context.Context, q Querier, claimID string, lang applang.Language) (translation.ClaimText, bool, error) {
	t := translation.ClaimText{ClaimID: claimID, Language: lang}
	err := q.QueryRowContext(ctx, `SELECT text, prompt_version, model, input_tokens, output_tokens, total_tokens
		FROM claim_translations WHERE claim_id = ? AND language = ?`, claimID, lang).
		Scan(&t.Text, &t.PromptVersion, &t.Model, &t.Usage.Input, &t.Usage.Output, &t.Usage.Total)
	if errors.Is(err, sql.ErrNoRows) {
		return t, false, nil
	}
	if err != nil {
		return t, false, fmt.Errorf("read claim translation: %w", err)
	}
	return t, true, nil
}

// QuestionTranslation returns the Translation of a Question into lang.
func QuestionTranslation(ctx context.Context, q Querier, questionID string, lang applang.Language) (translation.QuestionText, bool, error) {
	t := translation.QuestionText{QuestionID: questionID, Language: lang}
	var options string
	err := q.QueryRowContext(ctx, `SELECT prompt, answer, options, prompt_version, model, input_tokens, output_tokens, total_tokens
		FROM question_translations WHERE question_id = ? AND language = ?`, questionID, lang).
		Scan(&t.Prompt, &t.Answer, &options, &t.PromptVersion, &t.Model, &t.Usage.Input, &t.Usage.Output, &t.Usage.Total)
	if errors.Is(err, sql.ErrNoRows) {
		return t, false, nil
	}
	if err != nil {
		return t, false, fmt.Errorf("read question translation: %w", err)
	}
	if err := json.Unmarshal([]byte(options), &t.Options); err != nil {
		return t, false, fmt.Errorf("options of translation of question %s: %w", questionID, err)
	}
	return t, true, nil
}

// LocalizeQuestion makes s the Question as it is shown in lang: the original
// when it was written in lang, else its Translation. s.Language says what
// language the text is in. It reports whether the text is still in another
// language, because no Translation exists yet.
func LocalizeQuestion(ctx context.Context, q Querier, s *questions.Stored, lang applang.Language) (pending bool, err error) {
	written, err := WrittenLanguage(ctx, q, false, s.ID)
	if err != nil {
		return false, err
	}
	s.Language = written
	if !translation.Needed(written, lang) {
		return false, nil
	}
	t, ok, err := QuestionTranslation(ctx, q, s.ID, lang)
	if err != nil || !ok {
		return true, err
	}
	s.Question = t.Apply(s.Question)
	return false, nil
}

// LocalizeClaim makes c the Claim as it is shown in lang (see
// LocalizeQuestion). The quoted passage never changes.
func LocalizeClaim(ctx context.Context, q Querier, c *claims.Claim, lang applang.Language) (pending bool, err error) {
	written, err := WrittenLanguage(ctx, q, true, c.ID)
	if err != nil {
		return false, err
	}
	c.Language = written
	if !translation.Needed(written, lang) {
		return false, nil
	}
	t, ok, err := ClaimTranslation(ctx, q, c.ID, lang)
	if err != nil || !ok {
		return true, err
	}
	c.Text, c.Language = t.Text, lang
	return false, nil
}
