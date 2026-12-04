// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/gureetk/runnel/internal/db"
)

// Backups makes the copies of the whole database that an admin asks for
// (D65; docs/04-api.md, section 8.9). The database does.
type Backups interface {
	RequestedBackup(ctx context.Context) (db.Copy, error)
}

// backupAnswer is the copy that was made.
type backupAnswer struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	Schema int    `json:"schema"`
}

// handleBackup is POST /admin/backup: it copies the whole database into
// backup/ now, and answers where the copy is and how large.
func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	c, err := s.backups.RequestedBackup(r.Context())
	switch {
	case errors.Is(err, db.ErrNoRoom):
		s.fail(w, r, http.StatusInsufficientStorage, "no_room", err.Error())
	case err != nil:
		s.internal(w, r, err)
	default:
		s.log.Info("database copied on request", "copy", c.Path, "bytes", c.Size, "schema", c.Schema)
		writeJSON(w, http.StatusOK, backupAnswer{c.Path, c.Size, c.Schema})
	}
}
