// SPDX-License-Identifier: GPL-3.0-or-later

package api

import "testing"

// The admin's settings say the language that titles and details are in.
func TestTheLanguageSetting(t *testing.T) {
	ts := newTestServer(t)
	var s struct {
		Language string `json:"metadata_language"`
	}
	ts.call(t, "GET", "/api/v1/admin/settings", ts.adminToken, local, nil, &s)
	if s.Language != "en-US" {
		t.Errorf("%q", s.Language)
	}
	if rec := ts.call(t, "PATCH", "/api/v1/admin/settings", ts.adminToken, local, map[string]any{"metadata_language": "de-DE"}, nil); rec.Code != 400 {
		t.Errorf("changed while the server runs: %d", rec.Code)
	}
	ts.Server = New(ts.db, ts.logger, Config{Info: ts.info, AdminTokenHash: ts.adminTokenHash, Now: ts.now, Language: "de-DE"})
	ts.call(t, "GET", "/api/v1/admin/settings", ts.adminToken, local, nil, &s)
	if s.Language != "de-DE" {
		t.Errorf("%q", s.Language)
	}
}
