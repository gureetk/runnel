// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"encoding/json"
	"testing"

	"github.com/gureetk/runnel/internal/update"
)

type fakeUpdates struct{ st update.State }

func (f fakeUpdates) State() update.State { return f.st }

func TestUpdateAPI(t *testing.T) {
	ts := newTestServer(t)
	ts.addUser(t, "ada", "correct horse", true)
	noor := ts.signIn(t, "noor", false, "tv")

	// Off: nothing asked, everything but the version null.
	var raw map[string]any
	if rec := ts.call(t, "GET", "/api/v1/admin/update", ts.adminToken, local, nil, &raw); rec.Code != 200 {
		t.Fatalf("off: %d", rec.Code)
	}
	want := `{"check":false,"checked_at":null,"current":"0.0.0-test","error":null,"install":"service","newer":null,"newest":null,"url":null}`
	if got, _ := json.Marshal(raw); string(got) != want {
		t.Errorf("off: %s, want %s", got, want)
	}

	newest, url, newer, at := "v0.6.0", update.URL("v0.6.0"), true, int64(1795200000000)
	ts.updates = fakeUpdates{update.State{Check: true, Current: "v0.5.0", Newest: &newest, Newer: &newer, URL: &url, CheckedAt: &at}}
	raw = nil
	ts.call(t, "GET", "/api/v1/admin/update", ts.adminToken, local, nil, &raw)
	want = `{"check":true,"checked_at":1795200000000,"current":"v0.5.0","error":null,"install":"service","newer":true,"newest":"v0.6.0","url":"https://github.com/gureetk/runnel/releases/tag/v0.6.0"}`
	if got, _ := json.Marshal(raw); string(got) != want {
		t.Errorf("on: %s, want %s", got, want)
	}

	// In Runnel's image, which sets RUNNEL_INSTALL=container.
	ts.install = "container"
	raw = nil
	ts.call(t, "GET", "/api/v1/admin/update", ts.adminToken, local, nil, &raw)
	if raw["install"] != "container" || raw["check"] != true {
		t.Errorf("in a container: %v", raw)
	}

	if rec := ts.call(t, "GET", "/api/v1/admin/update", noor, local, nil, nil); rec.Code != 403 {
		t.Errorf("for a person who is not an admin: %d", rec.Code)
	}
}
