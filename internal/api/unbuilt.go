// SPDX-License-Identifier: GPL-3.0-or-later

package api

import "net/http"

// unbuilt are the calls that docs/04-api.md describes and that a later stage
// builds (docs/01-roadmap.md). They answer 404 with the code no_route, so
// that a client can tell a call this server does not have from a thing that
// is not there, which is not_found (docs/04-api.md, section 9; D61). A call
// that no document describes answers as any unknown address does.
//
// The two subtitle calls of section 7.9 end in .ass, which a pattern cannot
// say: the first is taken by its directory, and the second by
// handleExternal, where the route for a track's own file is.
var unbuilt = []string{
	"GET " + Prefix + "/files/{id}/video.mp4",         // stage 7: playing in a browser
	"GET " + Prefix + "/files/{id}/audio.mp4",         // stage 7
	"GET " + Prefix + "/files/{id}/subs/{idx}",        // stage 7: /subs/{idx}.ass
	"GET " + Prefix + "/files/{id}/attachments/{idx}", // stage 7
	"GET " + Prefix + "/files/{id}/sidecar.mkv",       // stage 10: the sidecar
}

// noRoute answers a call that is not built yet. It is behind the token, as
// the call will be.
func (s *Server) noRoute(w http.ResponseWriter, r *http.Request) {
	s.fail(w, r, http.StatusNotFound, "no_route", "this server has not built this call yet")
}
