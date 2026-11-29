package workspace

import (
	"context"
	"database/sql"

	"github.com/us0p/alexandria-app/internal/economy"
)

// ProjectionDB exposes the cache to the package's black-box tests.
func ProjectionDB(w *Workspace) *sql.DB { return w.cache.DB() }

// MissionEligibility is what decides today's Daily Missions.
func MissionEligibility(w *Workspace) (economy.Eligibility, error) {
	return w.missionEligibility(context.Background(), w.rv.today())
}
