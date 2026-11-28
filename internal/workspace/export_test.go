package workspace

import "database/sql"

// ProjectionDB exposes the cache to the package's black-box tests.
func ProjectionDB(w *Workspace) *sql.DB { return w.cache.DB() }
