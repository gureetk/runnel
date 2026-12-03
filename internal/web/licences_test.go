// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestServerLicences holds web/scripts/server-licences.txt, which the web
// interface's licences.txt carries, to what the server is built with: the
// licence of every module go.mod requires, as its module holds it, and Go's
// own. A module added or updated with another licence text fails here.
func TestServerLicences(t *testing.T) {
	norm := func(b []byte) string {
		var out []string
		for _, l := range strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n") {
			out = append(out, strings.TrimRight(l, " \t"))
		}
		return strings.TrimSpace(strings.Join(out, "\n"))
	}
	have, err := os.ReadFile(filepath.Join("..", "..", "web", "scripts", "server-licences.txt"))
	if err != nil {
		t.Fatal(err)
	}
	text := norm(have)

	goroot, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		goroot = []byte(runtime.GOROOT())
	}
	cache, err := exec.Command("go", "env", "GOMODCACHE").Output()
	if err != nil {
		t.Skip("go env GOMODCACHE:", err)
	}
	goLicence, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(goroot)), "LICENSE"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, norm(goLicence)) {
		t.Error("server-licences.txt lacks Go's LICENSE")
	}

	f, err := os.Open(filepath.Join("..", "..", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	in := false
	n := 0
	s := bufio.NewScanner(f)
	for s.Scan() {
		l := strings.TrimSpace(s.Text())
		switch {
		case l == "require (":
			in = true
			continue
		case l == ")":
			in = false
			continue
		case strings.HasPrefix(l, "require "):
			l = strings.TrimPrefix(l, "require ")
		case !in:
			continue
		}
		fields := strings.Fields(l)
		if len(fields) < 2 {
			continue
		}
		n++
		dir := filepath.Join(strings.TrimSpace(string(cache)), escape(fields[0])+"@"+fields[1])
		lic, err := os.ReadFile(filepath.Join(dir, "LICENSE"))
		if os.IsNotExist(err) {
			t.Skipf("%s is not in the module cache", fields[0])
		} else if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(text, norm(lic)) {
			t.Errorf("server-licences.txt lacks the LICENSE of %s %s", fields[0], fields[1])
		}
	}
	if n == 0 {
		t.Fatal("no module read from go.mod")
	}
	if !strings.Contains(text, "May you share freely, never taking more than you give.") {
		t.Error("server-licences.txt lacks SQLite's blessing")
	}
}

// escape writes a module path as the module cache does: a capital letter
// as "!" and the letter in small.
func escape(p string) string {
	var b strings.Builder
	for _, r := range p {
		if r >= 'A' && r <= 'Z' {
			b.WriteByte('!')
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}
