package workspace

import (
	"context"
	"fmt"
	"slices"

	"github.com/us0p/alexandria-app/internal/claims"
	"github.com/us0p/alexandria-app/internal/library"
	"github.com/us0p/alexandria-app/internal/projection"
)

// IgnoredFolders returns the Library's Ignored Folders, sorted.
func (w *Workspace) IgnoredFolders(ctx context.Context) ([]string, error) {
	return projection.IgnoredFolders(ctx, w.cache.DB())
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

// SetIgnoredFolders records the full set of Ignored Folders (the last one
// recorded wins), then retires the Claims of the Notes it ignores and
// restores the ones of the Notes it includes again.
func (w *Workspace) SetIgnoredFolders(ctx context.Context, folders []string) error {
	folders = library.NormalizeFolders(folders)
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	cur, err := projection.IgnoredFolders(ctx, w.cache.DB())
	if err != nil {
		return err
	}
	if !slices.Equal(cur, folders) {
		d, err := library.IgnoredFoldersKind.Draft(library.IgnoredFolders{Folders: folders})
		if err != nil {
			return err
		}
		if _, err := w.log.Append(d); err != nil {
			return fmt.Errorf("record ignored folders: %w", err)
		}
		if _, err := w.cache.CatchUp(ctx); err != nil {
			return fmt.Errorf("project ignored folders: %w", err)
		}
	}
	if err := w.reconcileIgnored(ctx); err != nil {
		return err
	}
	w.WakeExtraction()
	w.wakeContinuity()
	return nil
}

// reconcileIgnored makes the Claims agree with the Ignored Folders: the
// active Claims of an ignored Note are retired (ReasonIgnoredFolder), and
// the ones this reason retired are restored when their Note exists and no
// longer lies in an Ignored Folder. Every step derives from the log and
// repeating it changes nothing, so devices that run it after syncing end
// the same. The caller holds writeMu.
func (w *Workspace) reconcileIgnored(ctx context.Context) error {
	db := w.cache.DB()
	ignored, err := projection.IgnoredFolders(ctx, db)
	if err != nil {
		return err
	}
	active, err := projection.ActiveClaims(ctx, db)
	if err != nil {
		return err
	}
	retired, err := projection.IgnoredRetired(ctx, db)
	if err != nil {
		return err
	}
	if len(ignored) == 0 && len(retired) == 0 {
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
		if present[c.NotePath] && !library.InIgnoredFolder(ignored, c.NotePath) {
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
	for _, c := range active {
		if !library.InIgnoredFolder(ignored, c.NotePath) {
			continue
		}
		d, err := claims.RetiredKind.Draft(claims.Retired{ClaimID: c.ID, Reason: claims.ReasonIgnoredFolder})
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
		return fmt.Errorf("project ignored claims: %w", err)
	}
	return nil
}
