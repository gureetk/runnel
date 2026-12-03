// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

// Package deploy holds what installs Runnel: the systemd unit and
// install.sh. Its tests run install.sh without a real systemd
// (docs/02-architecture.md, section 11.1).
package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// TestInstall builds two releases, v0.4.0 and v0.4.1, serves them from a
// stand-in for GitHub, and runs install.sh on a machine made in a folder:
// the paths it writes are under RUNNEL_INSTALL_ROOT, and stand-ins for
// systemctl, useradd, userdel, getent, id, sudo and runuser
// (testdata/bin) keep their state there. The stand-in for systemctl starts
// the installed binary for real.
func TestInstall(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary twice")
	}
	if runtime.GOARCH != "amd64" {
		t.Skip("releases are built for x86_64 only, and the script refuses others")
	}
	for _, tool := range []string{"bash", "curl", "sha256sum"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}
	gh := newGitHub(t)

	t.Run("a first install, then an update to the newest", func(t *testing.T) {
		m := newMachine(t, gh)
		before := m.others()
		out := m.ok("--tag", "v0.4.0")
		for _, want := range []string{
			"Downloading Runnel v0.4.0.",
			"Runnel v0.4.0 is running.",
			"To set it up, open http://",
			"It asks for this setup code: ",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("the output has no %q:\n%s", want, out)
			}
		}
		if m.version() != "v0.4.0" {
			t.Fatalf("the server says %s, not v0.4.0", m.version())
		}
		m.wrote(t, "v0.4.0")
		if !m.has("enabled") {
			t.Error("a first install leaves the service not enabled")
		}
		calls := m.calls()
		if !strings.Contains(calls, "useradd --system --home-dir /var/lib/runnel --shell /usr/sbin/nologin runnel") {
			t.Errorf("the user runnel is not made as the unit's comments say:\n%s", calls)
		}
		if !strings.Contains(calls, "sudo systemctl enable --now runnel.service") || !strings.Contains(calls, "sudo install -m 755") {
			t.Errorf("the steps that need root do not go through sudo:\n%s", calls)
		}
		instance := m.instance()

		// A person made on v0.4.0 is still there on v0.4.1, and the new
		// binary is renamed over the old one, not written into its file.
		m.runnel(t, "a long enough password\n", "user", "add", "noor")
		old := m.inode(t, "usr/local/bin/runnel")
		out = m.ok()
		if m.inode(t, "usr/local/bin/runnel") == old {
			t.Error("the new binary is written into the old one's file")
		}
		if !strings.Contains(out, "Runnel is updated from v0.4.0 to v0.4.1, and running.") {
			t.Errorf("the update does not say so:\n%s", out)
		}
		if strings.Contains(out, "setup code") {
			t.Errorf("an update asks for a setup code:\n%s", out)
		}
		if m.version() != "v0.4.1" || m.instance() != instance {
			t.Errorf("after the update, the server is %s with instance %s; want v0.4.1 with %s", m.version(), m.instance(), instance)
		}
		if users := m.runnel(t, "", "user", "list"); !strings.Contains(users, "noor") {
			t.Errorf("the person made before the update is gone:\n%s", users)
		}
		m.wrote(t, "v0.4.1")

		// Again, with the newest installed: it restarts and says so.
		if out = m.ok(); !strings.Contains(out, "Runnel v0.4.1 is running.") {
			t.Errorf("a second run to the same release:\n%s", out)
		}
		// A stopped service is started.
		m.systemctl(t, "stop", "runnel.service")
		if out = m.ok(); !strings.Contains(out, "Runnel v0.4.1 is running.") || m.version() != "v0.4.1" {
			t.Errorf("a run with the service stopped:\n%s", out)
		}
		m.unchanged(t, before)
	})

	t.Run("no systemd", func(t *testing.T) {
		m := newMachine(t, gh)
		if err := os.RemoveAll(filepath.Join(m.root, "run")); err != nil {
			t.Fatal(err)
		}
		before := m.everything()
		m.fails("systemd is not running here")
		m.nothingChanged(t, before)
	})

	t.Run("a download that does not match SHA256SUMS", func(t *testing.T) {
		m := newMachine(t, gh)
		before := m.everything()
		m.fails("the files of v0.3.9 do not match its SHA256SUMS: nothing was changed", "--tag", "v0.3.9")
		m.nothingChanged(t, before)

		// Nor on an update: the installed release keeps running.
		m.ok("--tag", "v0.4.0")
		bin := m.read(t, "usr/local/bin/runnel")
		m.fails("do not match its SHA256SUMS", "--tag", "v0.3.9")
		if m.read(t, "usr/local/bin/runnel") != bin || m.version() != "v0.4.0" {
			t.Error("a bad download changed the installed release")
		}
	})

	t.Run("a tag that is not a release", func(t *testing.T) {
		m := newMachine(t, gh)
		before := m.everything()
		m.fails("could not download runnel-linux-amd64 of v9.9.9: is v9.9.9 a release?", "--tag", "v9.9.9")
		m.nothingChanged(t, before)
	})

	t.Run("another program on the port", func(t *testing.T) {
		m := newMachine(t, gh)
		ln, err := net.Listen("tcp", m.addr)
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		before := m.everything()
		m.fails(fmt.Sprintf("another program listens on port %d: nothing was changed", m.port))
		m.nothingChanged(t, before)
	})

	t.Run("the render or video group missing", func(t *testing.T) {
		m := newMachine(t, gh)
		m.write(t, ".standin/groups", "video\n")
		m.ok()
		if got := m.read(t, "etc/systemd/system/runnel.service.d/install-groups.conf"); !strings.Contains(got, "\nSupplementaryGroups=\n") {
			t.Errorf("install-groups.conf:\n%s", got)
		}
		if m.version() != "v0.4.1" {
			t.Fatal("the server did not start without the render group")
		}
		// With both groups there, the drop-in goes.
		m.write(t, ".standin/groups", "render\nvideo\n")
		m.ok()
		if m.exists("etc/systemd/system/runnel.service.d/install-groups.conf") {
			t.Error("install-groups.conf stays with both groups there")
		}
	})

	t.Run("an ffprobe given", func(t *testing.T) {
		m := newMachine(t, gh)
		m.fails("/nowhere/ffprobe is not a program that can be run: nothing was changed", "--ffprobe", "/nowhere/ffprobe")
		quoted := filepath.Join(t.TempDir(), `a "quoted" ffprobe`)
		if err := os.WriteFile(quoted, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		m.fails("has a quote or a backslash, which this script does not put in a unit: nothing was changed", "--ffprobe", quoted)
		// A % in a unit is a specifier unless doubled (systemd.unit(5)).
		tools := filepath.Join(t.TempDir(), "ff 100%")
		if err := os.Mkdir(tools, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"ffprobe", "ffmpeg"} {
			if err := os.WriteFile(filepath.Join(tools, name), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		m.ok("--ffprobe", filepath.Join(tools, "ffprobe"))
		unit := strings.ReplaceAll(tools, "%", "%%")
		want := fmt.Sprintf("Environment=\"RUNNEL_FFPROBE=%s/ffprobe\"\nEnvironment=\"RUNNEL_FFMPEG=%s/ffmpeg\"\n", unit, unit)
		if got := m.read(t, "etc/systemd/system/runnel.service.d/install-ffmpeg.conf"); !strings.HasSuffix(got, want) {
			t.Errorf("install-ffmpeg.conf:\n%s\nwant it to end with:\n%s", got, want)
		}
		// The next run keeps it.
		m.ok()
		if got := m.read(t, "etc/systemd/system/runnel.service.d/install-ffmpeg.conf"); !strings.HasSuffix(got, want) {
			t.Errorf("an update without --ffprobe changed install-ffmpeg.conf:\n%s", got)
		}
	})

	t.Run("--fresh", func(t *testing.T) {
		m := newMachine(t, gh)
		m.ok()
		m.runnel(t, "a long enough password\n", "user", "add", "noor")
		instance := m.instance()
		m.fails("Run it again with --yes", "--fresh")
		if aside, _ := filepath.Glob(filepath.Join(m.root, "var/lib/runnel.old-*")); m.instance() != instance || len(aside) > 0 {
			t.Fatal("--fresh without an answer moved the data directory")
		}

		out := m.ok("--fresh", "--yes")
		if !strings.Contains(out, "Moved the data directory aside to ") || !strings.Contains(out, "It asks for this setup code: ") {
			t.Errorf("--fresh:\n%s", out)
		}
		if m.instance() == instance {
			t.Error("--fresh kept the data directory")
		}
		aside, _ := filepath.Glob(filepath.Join(m.root, "var/lib/runnel.old-*"))
		if len(aside) != 1 {
			t.Fatalf("the data directory moved aside: %v", aside)
		}
		if _, err := os.Stat(filepath.Join(aside[0], "admin.token")); err != nil {
			t.Errorf("the data directory moved aside is not whole: %v", err)
		}
	})

	t.Run("--remove", func(t *testing.T) {
		m := newMachine(t, gh)
		before := m.others()
		m.ok()
		m.fails("Run it again with --yes", "--remove")
		if m.version() != "v0.4.1" {
			t.Fatal("--remove without an answer stopped the server")
		}
		out := m.ok("--remove", "--yes")
		if !strings.Contains(out, "Runnel is removed. Its data is still in "+filepath.Join(m.root, "var/lib/runnel")) {
			t.Errorf("--remove:\n%s", out)
		}
		for _, p := range []string{
			"usr/local/bin/runnel",
			"etc/systemd/system/runnel.service",
			"etc/systemd/system/runnel.service.d/install-ffmpeg.conf",
			".standin/enabled",
		} {
			if m.exists(p) {
				t.Errorf("--remove left %s", p)
			}
		}
		if strings.Contains(m.read(t, ".standin/users"), "runnel") {
			t.Error("--remove left the user runnel")
		}
		if !m.exists("var/lib/runnel/admin.token") {
			t.Error("--remove did not keep the data directory")
		}
		if _, err := http.Get("http://" + m.addr + "/api/v1/server"); err == nil {
			t.Error("the server still answers")
		}
		m.unchanged(t, before)

		// Without an admin's drop-in, the drop-in folder goes too.
		if err := os.Remove(filepath.Join(m.root, "etc/systemd/system/runnel.service.d/listen.conf")); err != nil {
			t.Fatal(err)
		}
		m.ok("--remove", "--yes")
		if m.exists("etc/systemd/system/runnel.service.d") {
			t.Error("--remove left an empty drop-in folder")
		}
	})

	t.Run("the newest release", func(t *testing.T) {
		m := newMachine(t, gh)
		for _, c := range newestCases() {
			m.env = append(m.env, "RUNNEL_RELEASES="+gh.URL+"/lists/"+url.PathEscape(c.name))
			if c.want == "" {
				m.fails("found no release of Runnel")
				continue
			}
			m.fails(fmt.Sprintf("could not download runnel-linux-amd64 of %[1]s: is %[1]s a release?", c.want))
		}
	})
}

// release is one entry of GitHub's list of releases, with the fields the
// script reads. GitHub's own list has many more, and a body; JSON names its
// fields in this order, draft before tag_name, which is not GitHub's.
type release struct {
	Body       string `json:"body"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Tag        string `json:"tag_name"`
}

// newestCases are lists of releases with none of their files, and the tag
// the script must choose from each: the download of that tag's files is
// then what fails.
func newestCases() []struct {
	name string
	list []release
	want string
} {
	type c = struct {
		name string
		list []release
		want string
	}
	// SemVer's own example of precedence (semver.org, 2.0.0, item 11), as
	// tags; each case is a part of it, in an order of its own.
	chain := []string{"v1.0.0-alpha", "v1.0.0-alpha.1", "v1.0.0-alpha.beta", "v1.0.0-beta", "v1.0.0-beta.2", "v1.0.0-beta.11", "v1.0.0-rc.1", "v1.0.0"}
	var cases []c
	for i := range chain {
		var list []release
		for _, tag := range append(slices.Clone(chain[i/2:i+1]), chain[:i/2]...) {
			list = append(list, release{Tag: tag})
		}
		slices.Reverse(list[:len(list)/2])
		cases = append(cases, c{fmt.Sprintf("chain-%d", i), list, chain[i]})
	}
	return append(cases,
		c{"numbers", []release{{Tag: "v0.9.0"}, {Tag: "v0.10.0"}, {Tag: "v0.10.0-rc.3"}}, "v0.10.0"},
		c{"rc", []release{{Tag: "v0.5.0-rc.10"}, {Tag: "v0.4.1"}, {Tag: "v0.5.0-rc"}, {Tag: "v0.5.0-rc.2"}}, "v0.5.0-rc.10"},
		c{"build", []release{{Tag: "v0.4.1+linux"}, {Tag: "v0.4.0"}}, "v0.4.1+linux"},
		c{"draft", []release{{Tag: "v2.0.0", Draft: true}, {Tag: "v1.1.0", Draft: true}, {Tag: "v1.0.0"}, {Tag: "nightly"}, {Tag: "1.5.0"}}, "v1.0.0"},
		c{"none", nil, ""},
		c{"only drafts", []release{{Tag: "v1.0.0", Draft: true}}, ""},
	)
}

// gitHub is a stand-in for GitHub's API and its release downloads.
type gitHub struct {
	*httptest.Server
	files map[string][]byte // by path: /download/<tag>/<file>
	lists map[string][]release
}

func newGitHub(t *testing.T) *gitHub {
	gh := &gitHub{files: map[string][]byte{}, lists: map[string][]release{}}
	unit, err := os.ReadFile("runnel.service")
	if err != nil {
		t.Fatal(err)
	}
	builds := t.TempDir()
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, tag := range []string{"v0.4.0", "v0.4.1"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = build(filepath.Join(builds, tag), tag)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	serve := func(tag, binFrom string, badSum bool) {
		bin, err := os.ReadFile(filepath.Join(builds, binFrom))
		if err != nil {
			t.Fatal(err)
		}
		sums := fmt.Sprintf("%x  runnel-linux-amd64\n%x  runnel.service\n", sha256.Sum256(bin), sha256.Sum256(unit))
		if badSum {
			sums = fmt.Sprintf("%x  runnel-linux-amd64\n%x  runnel.service\n", sha256.Sum256(append(bin, 0)), sha256.Sum256(unit))
		}
		gh.files["/download/"+tag+"/runnel-linux-amd64"] = bin
		gh.files["/download/"+tag+"/runnel.service"] = unit
		gh.files["/download/"+tag+"/SHA256SUMS"] = []byte(sums)
	}
	serve("v0.4.0", "v0.4.0", false)
	serve("v0.4.1", "v0.4.1", false)
	serve("v0.3.9", "v0.4.0", true)
	gh.lists["releases"] = []release{
		{Tag: "v0.4.0", Body: `Notes that quote JSON: "tag_name":"v9.0.0", "draft":false.`},
		{Tag: "v0.9.0", Draft: true},
		{Tag: "v0.4.1"},
		{Tag: "v0.4.1-rc.1", Prerelease: true},
		{Tag: "v0.3.9"},
		{Tag: "nightly"},
	}
	for _, c := range newestCases() {
		gh.lists[c.name] = c.list
	}
	gh.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name, ok := strings.CutPrefix(r.URL.Path, "/lists/"); ok {
			if r.URL.Query().Get("per_page") != "100" || r.Header.Get("Accept") != "application/vnd.github+json" {
				http.Error(w, "not the request GitHub's documents give", http.StatusBadRequest)
				return
			}
			list, ok := gh.lists[name]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			json.NewEncoder(w).Encode(append([]release{}, list...))
			return
		}
		body, ok := gh.files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(body)
	}))
	t.Cleanup(gh.Close)
	return gh
}

// build builds runnel as a release is, with the version it says. In the
// release workflow, which links statically with the flags in STATIC, so do
// these builds.
func build(out, version string) error {
	ldflags := strings.TrimSpace("-s -w -X main.version=" + version + " " + os.Getenv("STATIC"))
	cmd := exec.Command("go", "build", "-tags", "sqlite_fts5", "-trimpath", "-ldflags", ldflags, "-o", out, "../cmd/runnel")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=1")
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go build %s: %v\n%s", version, err, b)
	}
	return nil
}

// machine is a machine with systemd, made in a folder.
type machine struct {
	t    *testing.T
	bin  string // the stand-ins
	root string
	port int
	addr string
	env  []string
}

// newMachine makes the folders systemd has, an admin's own drop-in that
// gives the server a port of the test's, both groups the unit asks for, and
// files the script must not touch.
func newMachine(t *testing.T, gh *gitHub) *machine {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	m := &machine{t: t, root: t.TempDir(), port: port, addr: fmt.Sprintf("127.0.0.1:%d", port)}
	for _, dir := range []string{"run/systemd/system", "etc/systemd/system/runnel.service.d", ".standin", "home"} {
		if err := os.MkdirAll(filepath.Join(m.root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	m.write(t, "etc/systemd/system/runnel.service.d/listen.conf", "# An admin's own drop-in.\n[Service]\nEnvironment=RUNNEL_LISTEN="+m.addr+"\n")
	m.write(t, ".standin/groups", "render\nvideo\n")
	m.write(t, "etc/systemd/system/other.service", "[Service]\nExecStart=/bin/true\n")
	m.write(t, "usr/local/bin/other", "#!/bin/sh\n")
	m.write(t, "srv/media/Films/An Invented Film (2001)/An Invented Film (2001).mkv", "not a film")
	bin, err := filepath.Abs("testdata/bin")
	if err != nil {
		t.Fatal(err)
	}
	m.bin = bin
	m.env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"HOME="+filepath.Join(m.root, "home"),
		"RUNNEL_INSTALL_ROOT="+m.root,
		"RUNNEL_RELEASES="+gh.URL+"/lists/releases",
		"RUNNEL_DOWNLOADS="+gh.URL+"/download",
		"no_proxy=127.0.0.1", "NO_PROXY=127.0.0.1",
	)
	t.Cleanup(func() {
		stop := exec.Command(filepath.Join(m.bin, "systemctl"), "stop", "runnel.service")
		stop.Env = m.env
		if out, err := stop.CombinedOutput(); err != nil {
			t.Errorf("stopping the server: %v\n%s", err, out)
		}
	})
	return m
}

func (m *machine) command(name string, args ...string) *exec.Cmd {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	m.t.Cleanup(cancel)
	if !strings.Contains(name, "/") && name != "bash" {
		name = filepath.Join(m.bin, name) // not the test's own PATH
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = m.env
	return cmd
}

// run runs install.sh, with no terminal.
func (m *machine) run(args ...string) (string, error) {
	b, err := m.command("bash", append([]string{"install.sh"}, args...)...).CombinedOutput()
	return string(b), err
}

func (m *machine) ok(args ...string) string {
	m.t.Helper()
	out, err := m.run(args...)
	if err != nil {
		m.t.Fatalf("install.sh %s: %v\n%s\nthe server's log:\n%s", strings.Join(args, " "), err, out, m.read(m.t, ".standin/log"))
	}
	return out
}

func (m *machine) fails(want string, args ...string) {
	m.t.Helper()
	out, err := m.run(args...)
	if err == nil {
		m.t.Fatalf("install.sh %s went on:\n%s", strings.Join(args, " "), out)
	}
	if !strings.Contains(out, "install.sh: ") || !strings.Contains(out, want) {
		m.t.Errorf("install.sh %s stopped without saying %q:\n%s", strings.Join(args, " "), want, out)
	}
}

func (m *machine) systemctl(t *testing.T, args ...string) {
	t.Helper()
	if b, err := m.command("systemctl", args...).CombinedOutput(); err != nil {
		t.Fatalf("systemctl %v: %v\n%s", args, err, b)
	}
}

// runnel runs a subcommand of the installed binary as the server's user
// does, with its data directory and port.
func (m *machine) runnel(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	cmd := m.command(filepath.Join(m.root, "usr/local/bin/runnel"), args...)
	cmd.Env = append(cmd.Env, "RUNNEL_DATA="+filepath.Join(m.root, "var/lib/runnel"), "RUNNEL_LISTEN="+m.addr)
	cmd.Stdin = strings.NewReader(stdin)
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("runnel %v: %v\n%s", args, err, b)
	}
	return string(b)
}

func (m *machine) server() map[string]any {
	m.t.Helper()
	res, err := http.Get("http://" + m.addr + "/api/v1/server")
	if err != nil {
		m.t.Fatal(err)
	}
	defer res.Body.Close()
	var s map[string]any
	if err := json.NewDecoder(res.Body).Decode(&s); err != nil {
		m.t.Fatal(err)
	}
	return s
}

func (m *machine) version() string  { return fmt.Sprint(m.server()["version"]) }
func (m *machine) instance() string { return fmt.Sprint(m.server()["instance_id"]) }

func (m *machine) write(t *testing.T, path, s string) {
	t.Helper()
	p := filepath.Join(m.root, path)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (m *machine) read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(m.root, path))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func (m *machine) exists(path string) bool {
	_, err := os.Stat(filepath.Join(m.root, path))
	return err == nil
}

func (m *machine) inode(t *testing.T, path string) uint64 {
	t.Helper()
	info, err := os.Stat(filepath.Join(m.root, path))
	if err != nil {
		t.Fatal(err)
	}
	return info.Sys().(*syscall.Stat_t).Ino
}

func (m *machine) has(state string) bool { return m.exists(".standin/" + state) }
func (m *machine) calls() string         { return m.read(m.t, ".standin/calls") }

// wrote checks what the script writes, for a release.
func (m *machine) wrote(t *testing.T, version string) {
	t.Helper()
	info, err := os.Stat(filepath.Join(m.root, "usr/local/bin/runnel"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Errorf("the binary's mode is %v", info.Mode())
	}
	if m.exists("usr/local/bin/runnel.new") {
		t.Error("runnel.new is left")
	}
	unit, err := os.ReadFile("runnel.service")
	if err != nil {
		t.Fatal(err)
	}
	if m.read(t, "etc/systemd/system/runnel.service") != string(unit) {
		t.Error("the unit installed is not the release's")
	}
	ffmpeg := m.read(t, "etc/systemd/system/runnel.service.d/install-ffmpeg.conf")
	if probe, err := exec.LookPath("ffprobe"); err == nil {
		if !strings.Contains(ffmpeg, `Environment="RUNNEL_FFPROBE=`+probe+`"`) {
			t.Errorf("install-ffmpeg.conf does not name %s:\n%s", probe, ffmpeg)
		}
	} else if ffmpeg != "" {
		t.Errorf("install-ffmpeg.conf names an ffprobe that is not on PATH:\n%s", ffmpeg)
	}
	if m.exists("etc/systemd/system/runnel.service.d/install-groups.conf") {
		t.Error("install-groups.conf is written with both groups there")
	}
	if !strings.Contains(m.read(t, ".standin/users"), "runnel") {
		t.Error("no user runnel")
	}
}

// everything is every file under the machine's folder, with its content.
func (m *machine) everything() map[string]string {
	m.t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(m.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(m.root, p)
		if rel == ".standin" && d.IsDir() {
			return filepath.SkipDir
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		content := ""
		if !d.IsDir() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			content = fmt.Sprintf("%x", sha256.Sum256(b))
		}
		files[rel] = info.Mode().String() + " " + content
		return nil
	})
	if err != nil {
		m.t.Fatal(err)
	}
	return files
}

// written are the paths the script writes, and the data directory, which
// the server writes.
var written = regexp.MustCompile(`^(usr/local/bin/runnel|etc/systemd/system/runnel\.service|etc/systemd/system/runnel\.service\.d/install-(ffmpeg|groups)\.conf|var/lib/runnel(\.old-[0-9-]+)?(/.*)?|home/.*)$`)

// others is every file the script must leave as it was.
func (m *machine) others() map[string]string {
	files := m.everything()
	for p := range files {
		if written.MatchString(p) {
			delete(files, p)
		}
	}
	return files
}

func (m *machine) unchanged(t *testing.T, before map[string]string) {
	t.Helper()
	after := m.others()
	for p, was := range before {
		if is, ok := after[p]; !ok && !strings.HasSuffix(p, "runnel.service.d") && p != "var" && p != "var/lib" {
			t.Errorf("%s is gone", p)
		} else if ok && is != was {
			t.Errorf("%s changed: %s, was %s", p, is, was)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok && p != "var" && p != "var/lib" && p != "etc/systemd/system/runnel.service.d" {
			t.Errorf("%s is new", p)
		}
	}
}

func (m *machine) nothingChanged(t *testing.T, before map[string]string) {
	t.Helper()
	after := m.everything()
	for p, was := range before {
		if after[p] != was {
			t.Errorf("%s changed", p)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			t.Errorf("%s is new", p)
		}
	}
	if m.has("calls") && strings.Contains(m.calls(), "useradd") {
		t.Error("the user runnel was made")
	}
}
