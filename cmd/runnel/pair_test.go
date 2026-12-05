// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gureetk/runnel/internal/config"
)

func TestPairApprove(t *testing.T) {
	srv := startServer(t)
	ctx := context.Background()
	client, err := newAdminClient(config.Config{Listen: srv.addr, DataDir: srv.data})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := userAdd(ctx, client, "ada", "correct horse", false, &out); err != nil {
		t.Fatal(err)
	}
	post := func(path, body string, v any) int {
		t.Helper()
		resp, err := http.Post("http://"+srv.addr+"/api/v1"+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if v != nil {
			json.NewDecoder(resp.Body).Decode(v)
		}
		return resp.StatusCode
	}
	var p struct{ Code, Secret string }
	if code := post("/auth/pair/start", `{"device":{"id":"tv","name":"Living room TV","client":"runnel-androidtv/1.0.0"}}`, &p); code != 200 {
		t.Fatalf("start: %d", code)
	}

	// Without --full the device is let in to browse and to watch: ada is
	// an admin, and the device's token takes no call of administration
	// (D62).
	out.Reset()
	if err := pairApprove(ctx, client, strings.ToLower(p.Code), "ADA", false, &out); err != nil {
		t.Fatal(err)
	}
	if want := "Approved " + p.Code + ": Living room TV (runnel-androidtv/1.0.0) is signed in as ada, to browse and to watch, when it next asks.\n"; out.String() != want {
		t.Fatalf("printed %q, want %q", out.String(), want)
	}
	var signed struct {
		Token string
		Scope string
		User  struct {
			Name    string
			IsAdmin bool `json:"is_admin"`
		}
	}
	if code := post("/auth/pair/poll", `{"code":"`+p.Code+`","secret":"`+p.Secret+`"}`, &signed); code != 200 || signed.User.Name != "ada" ||
		!signed.User.IsAdmin || signed.Token == "" || signed.Scope != "playback" {
		t.Fatalf("poll: %d %+v", code, signed)
	}
	asked := func(token, path string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest("GET", "http://"+srv.addr+"/api/v1"+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var e struct{ Error struct{ Code string } }
		json.NewDecoder(resp.Body).Decode(&e)
		return resp.StatusCode, e.Error.Code
	}
	if status, code := asked(signed.Token, "/admin/users"); status != 403 || code != "playback_only" {
		t.Fatalf("the paired device on GET /admin/users: %d %s, want 403 playback_only", status, code)
	}
	if status, _ := asked(signed.Token, "/libraries"); status != 200 {
		t.Fatalf("the paired device on GET /libraries: %d", status)
	}
	if err := pairApprove(ctx, client, p.Code, "ada", false, &out); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("a spent code: %v", err)
	}
	if err := pairApprove(ctx, client, p.Code, "nobody", false, &out); err == nil || !strings.Contains(err.Error(), "no user") {
		t.Fatalf("an unknown user: %v", err)
	}

	// With --full the device can do everything ada can.
	if code := post("/auth/pair/start", `{"device":{"id":"desk","name":"Desk","client":"runnel-desktop/1.0.0"}}`, &p); code != 200 {
		t.Fatalf("start: %d", code)
	}
	out.Reset()
	var errOut bytes.Buffer
	t.Setenv("RUNNEL_LISTEN", srv.addr)
	t.Setenv("RUNNEL_DATA", srv.data)
	if code := run([]string{"pair", "approve", p.Code, "--user", "ada", "--full"}, nil, &out, &errOut); code != 0 {
		t.Fatalf("pair approve --full: %d %s", code, errOut.String())
	}
	if want := "Approved " + p.Code + ": Desk (runnel-desktop/1.0.0) is signed in as ada, with everything ada can do, when it next asks.\n"; out.String() != want {
		t.Fatalf("printed %q, want %q", out.String(), want)
	}
	if code := post("/auth/pair/poll", `{"code":"`+p.Code+`","secret":"`+p.Secret+`"}`, &signed); code != 200 || signed.Scope != "full" {
		t.Fatalf("poll: %d %+v", code, signed)
	}
	if status, code := asked(signed.Token, "/admin/users"); status != 200 {
		t.Fatalf("the device let in with --full on GET /admin/users: %d %s", status, code)
	}
	if code := run([]string{"pair", "approve", p.Code}, nil, &out, &errOut); code != 2 {
		t.Fatalf("without --user: %d", code)
	}
}
