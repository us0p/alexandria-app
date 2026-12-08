package workspace

import (
	"context"
	"fmt"
	"slices"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/projection"
)

// ExclusionRules returns the Library's Exclusion Rules text, as saved.
func (w *Workspace) ExclusionRules(ctx context.Context) (string, error) {
	return projection.ExclusionRules(ctx, w.cache.DB())
}

// exclusionRules returns the saved rules, parsed. Lines that do not parse
// are left out; SetExclusionRules never saves them.
func (w *Workspace) exclusionRules(ctx context.Context, q projection.Querier) (*library.Rules, error) {
	text, err := projection.ExclusionRules(ctx, q)
	if err != nil {
		return nil, err
	}
	rs, _ := library.ParseRules(text)
	return rs, nil
}

// ActiveClaimCounts returns how many active Claims each Note holds, by path.
func (w *Workspace) ActiveClaimCounts(ctx context.Context) (map[string]int, error) {
	active, err := projection.ActiveClaims(ctx, w.cache.DB())
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	for _, c := range active {
		out[c.NotePath]++
	}
	return out, nil
}

// SetExclusionRules records the full Exclusion Rules text (the last one
// recorded wins), then retires the Claims of the Notes it excludes and
// restores the ones of the Notes it includes again. A text with invalid
// lines is refused with a *library.InvalidRulesError and nothing changes.
func (w *Workspace) SetExclusionRules(ctx context.Context, text string) error {
	text = library.NormalizeRulesText(text)
	if problems := library.ValidateRules(text); len(problems) > 0 {
		return &library.InvalidRulesError{Problems: problems}
	}
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	cur, err := projection.ExclusionRules(ctx, w.cache.DB())
	if err != nil {
		return err
	}
	if cur != text {
		d, err := library.ExclusionRulesKind.Draft(library.ExclusionRulesSet{Text: text})
		if err != nil {
			return err
		}
		if _, err := w.log.Append(d); err != nil {
			return fmt.Errorf("record exclusion rules: %w", err)
		}
		if _, err := w.cache.CatchUp(ctx); err != nil {
			return fmt.Errorf("project exclusion rules: %w", err)
		}
	}
	if err := w.reconcileExcluded(ctx); err != nil {
		return err
	}
	w.WakeExtraction()
	w.wakeContinuity()
	return nil
}

// ExclusionPreview is what saving a draft rule text would do.
type ExclusionPreview struct {
	// Problems lists the invalid lines; the counts ignore them.
	Problems []library.RuleProblem
	// Excluded is how many Notes the draft excludes.
	Excluded int
	// NewlyExcluded and NewlyIncluded are the Notes whose state differs from
	// the saved rules.
	NewlyExcluded, NewlyIncluded int
	// ClaimsRetired is how many active Claims saving would retire, and
	// ClaimsRestored how many Claims retired by an earlier exclusion it
	// would bring back.
	ClaimsRetired, ClaimsRestored int
}

// PreviewExclusionRules computes the effect of saving the draft text,
// without recording anything.
func (w *Workspace) PreviewExclusionRules(ctx context.Context, draft string) (ExclusionPreview, error) {
	db := w.cache.DB()
	var out ExclusionPreview
	next, problems := library.ParseRules(draft)
	out.Problems = problems
	saved, err := w.exclusionRules(ctx, db)
	if err != nil {
		return out, err
	}
	notes, err := projection.CurrentNotes(ctx, db)
	if err != nil {
		return out, err
	}
	present := make(map[string]bool, len(notes))
	for _, n := range notes {
		present[n.Path] = true
		now, before := next.Excludes(n.Path), saved.Excludes(n.Path)
		switch {
		case now && !before:
			out.NewlyExcluded++
		case before && !now:
			out.NewlyIncluded++
		}
		if now {
			out.Excluded++
		}
	}
	active, err := projection.ActiveClaims(ctx, db)
	if err != nil {
		return out, err
	}
	for _, c := range active {
		if next.Excludes(c.NotePath) {
			out.ClaimsRetired++
		}
	}
	retired, err := projection.ExcludedRetired(ctx, db)
	if err != nil {
		return out, err
	}
	for _, c := range retired {
		if present[c.NotePath] && !next.Excludes(c.NotePath) {
			out.ClaimsRestored++
		}
	}
	return out, nil
}

// ExclusionTree lists the Library's folders and Notes with, for each,
// whether the saved rules exclude it and which line does.
func (w *Workspace) ExclusionTree(ctx context.Context) ([]library.TreeEntry, error) {
	db := w.cache.DB()
	rules, err := w.exclusionRules(ctx, db)
	if err != nil {
		return nil, err
	}
	notes, err := projection.CurrentNotes(ctx, db)
	if err != nil {
		return nil, err
	}
	paths := make([]string, len(notes))
	for i, n := range notes {
		paths[i] = n.Path
	}
	return library.Tree(paths, rules), nil
}

// reconcileExcluded makes the Claims agree with the Exclusion Rules: the
// active Claims of an excluded Note are retired (ReasonExcluded), and the
// ones this reason retired are restored when their Note exists and no rule
// excludes it any more. Every step derives from the log and repeating it
// changes nothing, so devices that run it after syncing end the same. The
// caller holds writeMu.
func (w *Workspace) reconcileExcluded(ctx context.Context) error {
	db := w.cache.DB()
	rules, err := w.exclusionRules(ctx, db)
	if err != nil {
		return err
	}
	active, err := projection.ActiveClaims(ctx, db)
	if err != nil {
		return err
	}
	retired, err := projection.ExcludedRetired(ctx, db)
	if err != nil {
		return err
	}
	toRetire := slices.DeleteFunc(slices.Clone(active), func(c claims.Active) bool { return !rules.Excludes(c.NotePath) })
	if len(toRetire) == 0 && len(retired) == 0 {
		return nil
	}
	notes, err := projection.CurrentNotes(ctx, db)
	if err != nil {
		return err
	}
	present := make(map[string]bool, len(notes))
	for _, n := range notes {
		present[n.Path] = true
	}
	var restore []string
	for _, c := range retired {
		if present[c.NotePath] && !rules.Excludes(c.NotePath) {
			restore = append(restore, c.ID)
		}
	}
	changed := false
	if len(restore) > 0 {
		d, err := claims.RestoredKind.Draft(claims.Restored{ClaimIDs: restore})
		if err != nil {
			return err
		}
		if _, err := w.log.Append(d); err != nil {
			return fmt.Errorf("restore claims: %w", err)
		}
		changed = true
	}
	for _, c := range toRetire {
		d, err := claims.RetiredKind.Draft(claims.Retired{ClaimID: c.ID, Reason: claims.ReasonExcluded})
		if err != nil {
			return err
		}
		if _, err := w.log.Append(d); err != nil {
			return fmt.Errorf("retire claim: %w", err)
		}
		changed = true
	}
	if !changed {
		return nil
	}
	if _, err := w.cache.CatchUp(ctx); err != nil {
		return fmt.Errorf("project excluded claims: %w", err)
	}
	return nil
}
