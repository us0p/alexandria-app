package workspace

import (
	"context"
	"database/sql"

	"github.com/us0p/alexandria-app/internal/economy"
	"github.com/us0p/alexandria-app/internal/reread"
)

// ProjectionDB exposes the cache to the package's black-box tests.
func ProjectionDB(w *Workspace) *sql.DB { return w.cache.DB() }

// RecordReread appends a Reread event as written by an older version.
func RecordReread(ctx context.Context, w *Workspace, a reread.Added) error {
	_, err := record(ctx, w, reread.AddedKind, a)
	return err
}

// MissionEligibility is what decides today's Daily Missions.
func MissionEligibility(w *Workspace) (economy.Eligibility, error) {
	return w.missionEligibility(context.Background(), w.rv.today())
}
