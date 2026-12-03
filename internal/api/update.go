// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"net/http"

	"github.com/gureetk/runnel/internal/update"
)

// Updates is the check for a newer release (D47; docs/04-api.md, section
// 8.8).
type Updates interface {
	// State is what the last checks found.
	State() update.State
}

// handleUpdate is GET /admin/update: whether a newer release exists, as
// the last check found it.
func (s *Server) handleUpdate(w http.ResponseWriter, r *http.Request) {
	if s.updates == nil {
		writeJSON(w, http.StatusOK, update.Off(s.info.Version))
		return
	}
	writeJSON(w, http.StatusOK, s.updates.State())
}
