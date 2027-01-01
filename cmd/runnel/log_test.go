// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestAnAdminReadsTheLastLogLines: GET /admin/log gives what the server
// writes to standard error, the newest last, without the setup code and
// without the requests that were answered, and to admins only.
func TestAnAdminReadsTheLastLogLines(t *testing.T) {
	srv := startServer(t)
	token, err := os.ReadFile(filepath.Join(srv.data, "admin.token"))
	if err != nil {
		t.Fatal(err)
	}
	admin := strings.TrimSpace(string(token))
	read := func(token string) (int, []string) {
		t.Helper()
		req, _ := http.NewRequest("GET", "http://"+srv.addr+"/api/v1/admin/log?t=rn_invented", nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var b struct {
			Lines []string `json:"lines"`
		}
		json.NewDecoder(resp.Body).Decode(&b)
		return resp.StatusCode, b.Lines
	}
	if code, lines := read(""); code != 401 || lines != nil {
		t.Fatalf("without a token: %d %v", code, lines)
	}
	srv.waitFor(t, `path=/api/v1/admin/log status=401`)
	// More requests that go well than there are lines, as a page that reads
	// itself again every few seconds makes in a quarter of an hour.
	for range 600 {
		if code, _ := read(admin); code != 200 {
			t.Fatal(code)
		}
	}
	srv.waitFor(t, `path=/api/v1/admin/log status=200`)
	code, lines := read(admin)
	all := strings.Join(lines, "\n")
	setup := regexp.MustCompile(`setup_code=(\S+)`).FindStringSubmatch(srv.logs.String())
	if code != 200 || len(lines) < 3 || setup == nil || strings.Contains(all, setup[1]) || strings.Contains(all, admin) || strings.Contains(all, "invented") ||
		strings.Contains(all, "status=200") {
		t.Fatalf("%d\n%s", code, all)
	}
	if !strings.Contains(all, "msg=listening") || !strings.Contains(lines[len(lines)-1], "path=/api/v1/admin/log status=401") {
		t.Errorf("the lines, the newest last:\n%s", all)
	}
}
