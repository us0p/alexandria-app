package projection

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/us0p/alexandria-app/internal/eventlog"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/links"
	"github.com/us0p/alexandria-app/internal/review"
)

// Links projects the Link item events (M8) into two tables: link_items
// (every Link item, Retired ones included, at its Notes' current paths) and
// link_relations (the relations inferred for untyped Links, one per pair of
// Note versions).
//
// An item's id is derived from its two Notes (links.NewItemID), so two
// devices that record the same Link record one item, and link.recorded is
// an upsert: it updates the paths, ids and type, and brings a Retired item
// back. Renames in scan.applied move items to the new paths, so an item
// keeps its card and history. Only the first inference of a pair of Note
// versions counts.
//
// Whether an item is a knowledge item (both Notes exist and have an active
// Claim) is decided when it is read, from the notes and claims tables, so
// it follows extraction and Revalidation without events of its own. Its
// Questions, answers, card and Recheck flags live in the Review tables,
// keyed by the item id where a Claim's would be.
type Links struct{}

// Name implements cache.Projector.
func (Links) Name() string { return "links" }

// Version implements cache.Projector.
func (Links) Version() int { return 1 }

// Migrate implements cache.Projector.
func (Links) Migrate(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
	CREATE TABLE link_items (
		id             TEXT PRIMARY KEY,
		source_path    TEXT NOT NULL,
		source_id      TEXT NOT NULL,
		target_path    TEXT NOT NULL,
		target_id      TEXT NOT NULL,
		type           TEXT NOT NULL,
		recorded_at_ns INTEGER NOT NULL,
		seq            INTEGER NOT NULL,
		retired_at_ns  INTEGER,
		retire_reason  TEXT
	);
	CREATE INDEX link_items_by_source ON link_items (source_path);
	CREATE INDEX link_items_by_target ON link_items (target_path);
	CREATE TABLE link_relations (
		item_id        TEXT NOT NULL,
		source_hash    TEXT NOT NULL,
		target_hash    TEXT NOT NULL,
		relation       TEXT NOT NULL,
		rationale      TEXT NOT NULL,
		prompt_version INTEGER NOT NULL,
		model          TEXT NOT NULL,
		input_tokens   INTEGER NOT NULL,
		output_tokens  INTEGER NOT NULL,
		total_tokens   INTEGER NOT NULL,
		at_ns          INTEGER NOT NULL,
		event_id       TEXT NOT NULL,
		seq            INTEGER NOT NULL,
		PRIMARY KEY (item_id, source_hash, target_hash)
	);`)
	return err
}

// Apply implements cache.Projector.
func (Links) Apply(ctx context.Context, tx *sql.Tx, e eventlog.Event) error {
	if r, ok, err := links.RecordedKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		if !links.IsItemID(r.ItemID) || r.Source == "" || r.Target == "" {
			return fmt.Errorf("%w: link item without id or Notes", eventlog.ErrMalformedPayload)
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO link_items (id, source_path, source_id, target_path, target_id, type, recorded_at_ns, seq)
			VALUES (?, ?, ?, ?, ?, ?, ?, (SELECT COUNT(*) FROM link_items))
			ON CONFLICT (id) DO UPDATE SET source_path = excluded.source_path, source_id = excluded.source_id,
				target_path = excluded.target_path, target_id = excluded.target_id, type = excluded.type,
				retired_at_ns = NULL, retire_reason = NULL`,
			r.ItemID, r.Source, r.SourceID, r.Target, r.TargetID, r.Type, e.At.UnixNano())
		return err
	}
	if r, ok, err := links.RetiredKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE link_items SET retired_at_ns = ?, retire_reason = ? WHERE id = ? AND retired_at_ns IS NULL`,
			e.At.UnixNano(), r.Reason, r.ItemID)
		return err
	}
	if x, ok, err := links.InferredKind.Decode(e); err != nil || ok {
		if err != nil {
			return err
		}
		if !x.Relation.Valid() {
			return fmt.Errorf("%w: unknown relation %q", eventlog.ErrMalformedPayload, x.Relation)
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO link_relations
			(item_id, source_hash, target_hash, relation, rationale, prompt_version, model, input_tokens, output_tokens, total_tokens, at_ns, event_id, seq)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, (SELECT COUNT(*) FROM link_relations))
			ON CONFLICT (item_id, source_hash, target_hash) DO NOTHING`,
			x.ItemID, x.SourceHash, x.TargetHash, x.Relation, x.Rationale, x.PromptVersion, x.Model,
			x.Usage.Input, x.Usage.Output, x.Usage.Total, e.At.UnixNano(), e.ID)
		return err
	}
	scan, ok, err := library.ScanAppliedKind.Decode(e)
	if err != nil || !ok {
		return err
	}
	for _, r := range scan.Renamed {
		if _, err := tx.ExecContext(ctx, `UPDATE link_items SET source_path = ? WHERE source_path = ?`, r.To, r.From); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE link_items SET target_path = ? WHERE target_path = ?`, r.To, r.From); err != nil {
			return err
		}
	}
	return nil
}

// RecordedLinks returns every Link item recorded, Retired ones included,
// for links.Sync.
func RecordedLinks(ctx context.Context, q Querier) ([]links.Item, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, source_path, source_id, target_path, target_id, type, retired_at_ns IS NOT NULL FROM link_items ORDER BY seq`)
	if err != nil {
		return nil, fmt.Errorf("read link items: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []links.Item
	for rows.Next() {
		var it links.Item
		if err := rows.Scan(&it.ID, &it.Source, &it.SourceID, &it.Target, &it.TargetID, &it.Type, &it.Retired); err != nil {
			return nil, fmt.Errorf("read link items: %w", err)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// LinkItem is an active Link item between two current Notes, with its
// relation.
type LinkItem struct {
	ID          string
	Source      string
	Target      string
	SourceTitle string
	TargetTitle string
	SourceHash  string
	TargetHash  string
	Type        library.LinkType
	// Relation is the typed relation, or the inferred one ("" while none
	// was inferred). Rationale says why an inferred one holds.
	Relation  links.Relation
	Rationale string
	Inferred  bool
	// Current is false when the relation was inferred from older versions
	// of the Notes, or not inferred yet: it is due for inference.
	Current bool
	// Topics are the Topics both Notes share.
	Topics []string
	// Knowledge is true when both Notes have an active Claim: the item is
	// asked in the Daily Review and in Connection Challenges.
	Knowledge bool
	// Seen is true once the item was answered in the Daily Review.
	Seen bool
}

// Subject is what the item's Questions are about.
func (l LinkItem) Subject() links.Subject {
	return links.Subject{ItemID: l.ID, Source: l.SourceTitle, Target: l.TargetTitle, Relation: l.Relation, Rationale: l.Rationale}
}

// Askable reports whether Questions can be asked about the item: it is a
// knowledge item and its relation is known.
func (l LinkItem) Askable() bool { return l.Knowledge && l.Relation != "" }

const hasActiveClaim = `EXISTS (SELECT 1 FROM claims c WHERE c.note_path = %s AND c.retired_at_ns IS NULL AND c.superseded_by IS NULL)`

var linkItemQuery = `SELECT l.id, l.source_path, l.target_path, s.title, t.title, s.hash, t.hash, l.type, s.topics, t.topics,
		COALESCE(r.relation, ''), COALESCE(r.rationale, ''), COALESCE(r.source_hash = s.hash AND r.target_hash = t.hash, 0),
		` + fmt.Sprintf(hasActiveClaim, "l.source_path") + ` AND ` + fmt.Sprintf(hasActiveClaim, "l.target_path") + `,
		EXISTS (SELECT 1 FROM review_answers a WHERE a.claim_id = l.id)
	FROM link_items l
	JOIN notes s ON s.path = l.source_path
	JOIN notes t ON t.path = l.target_path
	LEFT JOIN link_relations r ON r.item_id = l.id AND r.seq = (SELECT r2.seq FROM link_relations r2 WHERE r2.item_id = l.id
		ORDER BY (r2.source_hash = s.hash AND r2.target_hash = t.hash) DESC, r2.seq DESC LIMIT 1)
	WHERE l.retired_at_ns IS NULL`

func scanLinkItem(row interface{ Scan(dest ...any) error }) (LinkItem, error) {
	var (
		l                      LinkItem
		sTopics, tTopics       string
		relation               string
		current                bool
		sourceList, targetList []string
	)
	err := row.Scan(&l.ID, &l.Source, &l.Target, &l.SourceTitle, &l.TargetTitle, &l.SourceHash, &l.TargetHash, &l.Type, &sTopics, &tTopics,
		&relation, &l.Rationale, &current, &l.Knowledge, &l.Seen)
	if err != nil {
		return l, err
	}
	if l.SourceTitle == "" {
		l.SourceTitle = l.Source
	}
	if l.TargetTitle == "" {
		l.TargetTitle = l.Target
	}
	if err := errors.Join(json.Unmarshal([]byte(sTopics), &sourceList), json.Unmarshal([]byte(tTopics), &targetList)); err != nil {
		return l, fmt.Errorf("topics of link %s: %w", l.ID, err)
	}
	for _, t := range sourceList {
		if slices.Contains(targetList, t) {
			l.Topics = append(l.Topics, t)
		}
	}
	if typed := links.RelationOf(l.Type); typed != "" {
		l.Relation, l.Rationale, l.Current = typed, "", true
		return l, nil
	}
	l.Relation, l.Inferred, l.Current = links.Relation(relation), relation != "", current
	return l, nil
}

func linkItems(ctx context.Context, q Querier, where string, args ...any) ([]LinkItem, error) {
	rows, err := q.QueryContext(ctx, linkItemQuery+where+` ORDER BY l.seq`, args...)
	if err != nil {
		return nil, fmt.Errorf("read link items: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []LinkItem
	for rows.Next() {
		l, err := scanLinkItem(rows)
		if err != nil {
			return nil, fmt.Errorf("read link items: %w", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// KnowledgeLinks returns the knowledge items: active Link items between
// two current Notes that both have an active Claim, in the order they were
// recorded.
func KnowledgeLinks(ctx context.Context, q Querier) ([]LinkItem, error) {
	all, err := linkItems(ctx, q, "")
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(l LinkItem) bool { return !l.Knowledge }), nil
}

// NoteLinks returns the active Link items from or to the Note at path, for
// the reader's "Relações", knowledge items or not.
func NoteLinks(ctx context.Context, q Querier, path string) ([]LinkItem, error) {
	return linkItems(ctx, q, ` AND (l.source_path = ? OR l.target_path = ?)`, path, path)
}

// LinkByID returns an active Link item between two current Notes.
func LinkByID(ctx context.Context, q Querier, id string) (LinkItem, bool, error) {
	l, err := scanLinkItem(q.QueryRowContext(ctx, linkItemQuery+` AND l.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return l, false, nil
	}
	if err != nil {
		return l, false, fmt.Errorf("read link item: %w", err)
	}
	return l, true, nil
}

// PendingRelations returns the untyped knowledge items whose relation was
// not inferred from the current versions of their Notes.
func PendingRelations(ctx context.Context, q Querier) ([]LinkItem, error) {
	all, err := KnowledgeLinks(ctx, q)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(l LinkItem) bool { return l.Current }), nil
}

// askableIDs are the ids of the knowledge items whose relation is known.
func askableIDs(ctx context.Context, q Querier) (map[string]LinkItem, error) {
	all, err := KnowledgeLinks(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make(map[string]LinkItem, len(all))
	for _, l := range all {
		if l.Askable() {
			out[l.ID] = l
		}
	}
	return out, nil
}

// LinkCards returns the cards of the askable Link items that have entered
// review.
func LinkCards(ctx context.Context, q Querier) ([]review.InReview, error) {
	askable, err := askableIDs(ctx, q)
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `SELECT `+cardColumns+` FROM review_cards k JOIN link_items l ON l.id = k.claim_id ORDER BY l.seq`)
	if err != nil {
		return nil, fmt.Errorf("read link cards: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []review.InReview
	for rows.Next() {
		r, err := scanCard(rows)
		if err != nil {
			return nil, fmt.Errorf("read link cards: %w", err)
		}
		if _, ok := askable[r.ClaimID]; ok {
			out = append(out, r)
		}
	}
	return out, rows.Err()
}

// LinkQueue returns the askable Link items that have not entered review,
// in the order they were recorded.
func LinkQueue(ctx context.Context, q Querier) ([]string, error) {
	all, err := KnowledgeLinks(ctx, q)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, l := range all {
		if l.Askable() && !l.Seen {
			out = append(out, l.ID)
		}
	}
	return out, nil
}

// LinksIntroducedOn counts the Link items whose first answer was given in
// a block of day d: the Link items that entered review that day.
func LinksIntroducedOn(ctx context.Context, q Querier, d review.Day) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM review_answers a
		WHERE a.day = ? AND a.claim_id LIKE 'link:%' AND `+inDailyBlock+`
			AND a.seq = (SELECT MIN(b.seq) FROM review_answers b WHERE b.claim_id = a.claim_id)`, string(d)).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count introduced links: %w", err)
	}
	return n, nil
}

// OpenLinkRechecks returns the Recheck flags not cleared yet on askable
// Link items, oldest first, one per item.
func OpenLinkRechecks(ctx context.Context, q Querier) ([]Recheck, error) {
	askable, err := askableIDs(ctx, q)
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `SELECT claim_id, question_id FROM review_rechecks
		WHERE cleared_at_ns IS NULL AND claim_id LIKE 'link:%' ORDER BY flagged_at_ns, event_id`)
	if err != nil {
		return nil, fmt.Errorf("read link rechecks: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Recheck
	seen := map[string]bool{}
	for rows.Next() {
		var r Recheck
		if err := rows.Scan(&r.ClaimID, &r.QuestionID); err != nil {
			return nil, fmt.Errorf("read link rechecks: %w", err)
		}
		if _, ok := askable[r.ClaimID]; ok && !seen[r.ClaimID] {
			seen[r.ClaimID] = true
			out = append(out, r)
		}
	}
	return out, rows.Err()
}

// TopicLinks is a Topic with its askable Link items: those whose two Notes
// share the Topic.
type TopicLinks struct {
	Topic string
	Links []LinkItem
}

// Seen lists the ids of the Topic's items answered in the Daily Review.
func (t TopicLinks) Seen() []string {
	var out []string
	for _, l := range t.Links {
		if l.Seen {
			out = append(out, l.ID)
		}
	}
	return out
}

// ConnectionTopics returns, per Topic, the askable Link items whose two
// Notes share it, sorted by Topic.
func ConnectionTopics(ctx context.Context, q Querier) ([]TopicLinks, error) {
	all, err := KnowledgeLinks(ctx, q)
	if err != nil {
		return nil, err
	}
	byTopic := map[string][]LinkItem{}
	for _, l := range all {
		if !l.Askable() {
			continue
		}
		for _, t := range l.Topics {
			byTopic[t] = append(byTopic[t], l)
		}
	}
	out := make([]TopicLinks, 0, len(byTopic))
	for t, ls := range byTopic {
		out = append(out, TopicLinks{Topic: t, Links: ls})
	}
	slices.SortFunc(out, func(a, b TopicLinks) int {
		switch {
		case a.Topic < b.Topic:
			return -1
		case a.Topic > b.Topic:
			return 1
		}
		return 0
	})
	return out, nil
}

// TopicNote is a current Note of a Topic, by path and title.
type TopicNote struct {
	Path  string
	Title string
}

// TopicNotes returns the current Notes of a Topic, sorted by path.
func TopicNotes(ctx context.Context, q Querier, topic string) ([]TopicNote, error) {
	rows, err := q.QueryContext(ctx, `SELECT n.path, n.title FROM notes n JOIN json_each(n.topics) t
		WHERE t.type = 'text' AND t.value = ? ORDER BY n.path`, topic)
	if err != nil {
		return nil, fmt.Errorf("read topic notes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []TopicNote
	for rows.Next() {
		var n TopicNote
		if err := rows.Scan(&n.Path, &n.Title); err != nil {
			return nil, fmt.Errorf("read topic notes: %w", err)
		}
		if n.Title == "" {
			n.Title = n.Path
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// LinkedPaths returns, for every active Link item, both directions: the
// Notes each Note is linked with. It tells closer distractors apart.
func LinkedPaths(ctx context.Context, q Querier) (map[string][]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT source_path, target_path FROM link_items WHERE retired_at_ns IS NULL`)
	if err != nil {
		return nil, fmt.Errorf("read linked notes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string][]string{}
	for rows.Next() {
		var s, t string
		if err := rows.Scan(&s, &t); err != nil {
			return nil, fmt.Errorf("read linked notes: %w", err)
		}
		out[s] = append(out[s], t)
		out[t] = append(out[t], s)
	}
	return out, rows.Err()
}
