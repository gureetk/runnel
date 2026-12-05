// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

package main

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

// served is one run of the binary that ships, as runnel serve.
type served struct {
	cmd    *exec.Cmd
	exited chan error
	logs   *logBuffer
	done   bool
}

// serveBinary starts runnel serve with an environment, and does not wait
// for it to listen. The test's end kills it if it still runs.
func serveBinary(t *testing.T, bin string, env []string) *served {
	t.Helper()
	s := &served{logs: &logBuffer{}, exited: make(chan error, 1)}
	s.cmd = exec.Command(bin, "serve")
	s.cmd.Env = env
	s.cmd.Stdout, s.cmd.Stderr = s.logs, s.logs
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { s.exited <- s.cmd.Wait() }()
	t.Cleanup(func() {
		if !s.done {
			s.cmd.Process.Kill()
			<-s.exited
		}
	})
	return s
}

// waitFor waits for a line of the server's log.
func (s *served) waitFor(t *testing.T, re string) {
	t.Helper()
	(&running{logs: s.logs}).waitFor(t, re)
}

// end sends the server a signal and waits for it to go: cleanly on
// SIGTERM, and killed on SIGKILL.
func (s *served) end(t *testing.T, sig syscall.Signal) {
	t.Helper()
	s.cmd.Process.Signal(sig)
	select {
	case err := <-s.exited:
		s.done = true
		var exit *exec.ExitError
		if sig == syscall.SIGTERM && err != nil || sig == syscall.SIGKILL && !errors.As(err, &exit) {
			t.Fatalf("serve after %v: %v\n%s", sig, err, s.logs.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("serve did not stop on %v:\n%s", sig, s.logs.String())
	}
}

// freeAddrs returns n loopback addresses that nothing listens on now, each
// another.
func freeAddrs(t *testing.T, n int) []string {
	t.Helper()
	addrs := make([]string, n)
	for i := range addrs {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		addrs[i] = ln.Addr().String()
	}
	return addrs
}

// freeAddr returns one such address.
func freeAddr(t *testing.T) string { return freeAddrs(t, 1)[0] }

// serveEnv is the environment of a server on an address and a data
// directory, with what would write to the database by itself turned off.
func serveEnv(addr, data string) []string {
	return append(os.Environ(), "RUNNEL_LISTEN="+addr, "RUNNEL_DATA="+data, "RUNNEL_LOG=info", "RUNNEL_UPDATE_CHECK=off", "RUNNEL_NIGHTLY_BACKUP=off")
}

// saidBesides is a server's output without the path of its data directory:
// a word looked for in what the server said must not be found in the name
// of a temporary folder, which the system's TMPDIR and the test's own name
// are part of.
func saidBesides(out, data string) string { return strings.ReplaceAll(out, data, "") }

// TestAnUncleanStopStartsTheFeedAgain kills the binary that ships, and
// takes away what a power cut can take: the commits that are only in the
// write-ahead log, which SQLite does not sync as they are made. The
// database is then the same server's, with its sequence further back: here
// as the clean stop before left it, with the whole run since gone, its
// start too. It has not heard of that run's epoch, so the app that synced
// in it is told to start again, though the sequence has passed what it saw
// (D60). An app that last synced before that stop is carried on, since the
// database is what it saw. Then a kill that loses nothing: the database
// says that its server never closed it, and every app starts again.
func TestAnUncleanStopStartsTheFeedAgain(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := builtBinary(t)
	addr := freeAddr(t)
	data := filepath.Join(t.TempDir(), "data")
	root := filepath.Join(t.TempDir(), "films")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	env := serveEnv(addr, data)
	start := func() *served {
		t.Helper()
		s := serveBinary(t, bin, env)
		s.waitFor(t, `msg=listening addr=`+regexp.QuoteMeta(addr))
		return s
	}
	run := func(stdin string, args ...string) {
		t.Helper()
		c := exec.Command(bin, args...)
		c.Env = env
		c.Stdin = strings.NewReader(stdin)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("runnel %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	latest := func(token string) int64 { return changes(t, addr, token, 0, "").Latest }

	// A server with a person and a library, which an old phone copies,
	// stopped cleanly once: all of it is in runnel.db itself, and not
	// only in the log.
	srv := start()
	run("correct horse\n", "user", "add", "ada")
	run("", "library", "add", "--name", "Films", "--kind", "movies", "--root", root)
	srv.waitFor(t, `msg="items built" library=1 `)
	token := signIn(t, addr, "ada", "correct horse")
	instance, first := serverEpoch(t, addr)
	phone := &app{addr: addr, token: token, libraries: map[int64]string{}}
	phone.sync(t)
	srv.end(t, syscall.SIGTERM)
	for _, gone := range []string{"runnel.db-wal", "runnel.db-shm"} {
		if _, err := os.Stat(filepath.Join(data, gone)); err == nil {
			t.Fatalf("%s is still there after a clean stop", gone)
		}
	}

	// It starts in a new epoch, which carries on from the first. A TV
	// copies the library, the library is renamed, and the TV syncs: this
	// is what it saw. The phone stays away.
	srv = start()
	id, second := serverEpoch(t, addr)
	if id != instance || second == first {
		t.Fatalf("after SIGTERM: instance %q, epoch %q, were %q and %q", id, second, instance, first)
	}
	checkpointed := latest(token)
	if phone.since != checkpointed {
		t.Fatalf("the sequence moved over a clean stop: %d, and the phone saw %d", checkpointed, phone.since)
	}
	srv.waitFor(t, fmt.Sprintf(`msg="the change feed carries on" epoch=%s from=%s seq=%d`, second, first, checkpointed))
	tv := &app{addr: addr, token: token, libraries: map[int64]string{}}
	tv.sync(t)
	run("", "library", "change", "1", "--name", "Films, renamed")
	run("", "library", "change", "1", "--name", "Films, renamed twice")
	tv.sync(t)
	seen := tv.since
	if tv.resets != 0 || tv.epoch != second || tv.libraries[1] != "Films, renamed twice" || seen <= checkpointed {
		t.Fatalf("the app before the kill: %+v, and the sequence was %d when the server started", tv, checkpointed)
	}

	// Killed. And the power cut's part: the log, which held the start of
	// this run and both renames, is gone.
	srv.end(t, syscall.SIGKILL)
	if fi, err := os.Stat(filepath.Join(data, "runnel.db-wal")); err != nil || fi.Size() == 0 {
		t.Fatalf("no write-ahead log was left by the kill: %v", err)
	}
	os.Remove(filepath.Join(data, "runnel.db-wal"))
	os.Remove(filepath.Join(data, "runnel.db-shm"))

	// The same server, with its sequence back where the clean stop left
	// it, and the library under the name it had then. The database is as
	// the first epoch's stop left it: the new epoch carries on from that
	// one, and the second is one this database never held.
	srv = start()
	id, third := serverEpoch(t, addr)
	if id != instance || third == first || third == second {
		t.Fatalf("after the kill: instance %q (was %q), epoch %q (were %q, %q)", id, instance, third, first, second)
	}
	srv.waitFor(t, fmt.Sprintf(`msg="the change feed carries on" epoch=%s from=%s seq=%d`, third, first, checkpointed))
	if now := latest(token); now != checkpointed {
		t.Fatalf("the sequence after the kill and the loss of the log: %d, want %d", now, checkpointed)
	}
	// The sequence passes what the TV saw, with other changes.
	for i := 0; latest(token) <= seen; i++ {
		run("", "library", "change", "1", "--name", fmt.Sprintf("Films, take %d", i))
	}
	// The sequence alone carries the TV on; the epoch tells it to start
	// again.
	if p := changes(t, addr, token, seen, third); p.Reset {
		t.Fatalf("the sequence alone: %+v", p)
	}
	if p := changes(t, addr, token, seen, second); !p.Reset || p.Epoch != third || p.InstanceID != instance {
		t.Fatalf("the TV's sync after: %+v, want a reset in epoch %s", p, third)
	}
	tv.sync(t)
	fresh := &app{addr: addr, token: token, libraries: map[int64]string{}}
	fresh.sync(t)
	if tv.resets != 1 || tv.epoch != third || tv.since != fresh.since || tv.libraries[1] != fresh.libraries[1] ||
		!strings.HasPrefix(tv.libraries[1], "Films, take ") {
		t.Fatalf("the TV after it started again: %+v, and a new copy: %+v", tv, fresh)
	}
	// The phone's copy is of the first epoch, at the value of its stop,
	// which is where the database went back to: it is carried on.
	phone.sync(t)
	if phone.resets != 0 || phone.epoch != third || phone.since != fresh.since || phone.libraries[1] != fresh.libraries[1] {
		t.Fatalf("the phone after: %+v, and a new copy: %+v", phone, fresh)
	}

	// A kill with nothing lost: the database says that the third epoch's
	// server never closed it, and the server cannot tell this from a
	// power cut. Every app starts again.
	srv.end(t, syscall.SIGKILL)
	srv = start()
	srv.waitFor(t, `level=WARN msg="the change feed starts again, and every app fetches its copy of the library again: `+
		`the database holds no record of a clean stop\. [^"]*" epoch=[0-9a-f]{16} seq=\d+`)
	id, fourth := serverEpoch(t, addr)
	if id != instance || fourth == third || fourth == second || fourth == first {
		t.Fatalf("after a second kill: instance %q, epoch %q", id, fourth)
	}
	if now := latest(token); now != fresh.since {
		t.Fatalf("a kill alone lost changes: the sequence is %d, was %d", now, fresh.since)
	}
	for _, a := range []*app{tv, phone} {
		if p := changes(t, addr, token, a.since, a.epoch); !p.Reset || p.Epoch != fourth {
			t.Fatalf("after a second kill, a sync in epoch %s: %+v, want a reset", a.epoch, p)
		}
	}
	srv.end(t, syscall.SIGTERM)
}

// TestASecondBinaryOnTheSameDataDirectory runs the binary on a data
// directory whose server is running. On the first one's address it would
// fail to listen; it must fail sooner, at the lock, with the database, the
// change feed's epoch and the local admin token as they were. Then the
// first server is stopped and started, and its app is carried on: the
// second cost nothing (D73). A killed server leaves no lock behind.
func TestASecondBinaryOnTheSameDataDirectory(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := builtBinary(t)
	addr := freeAddr(t)
	data := filepath.Join(t.TempDir(), "data")
	env := serveEnv(addr, data)
	run := func(stdin string, args ...string) {
		t.Helper()
		c := exec.Command(bin, args...)
		c.Env = env
		c.Stdin = strings.NewReader(stdin)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("runnel %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	root := filepath.Join(t.TempDir(), "films")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	first := serveBinary(t, bin, env)
	first.waitFor(t, `msg=listening addr=`+regexp.QuoteMeta(addr))
	run("correct horse\n", "user", "add", "ada")
	run("", "library", "add", "--name", "Films", "--kind", "movies", "--root", root)
	first.waitFor(t, `msg="items built" library=1 `)
	instance, epoch := serverEpoch(t, addr)
	tv := &app{addr: addr, token: signIn(t, addr, "ada", "correct horse"), libraries: map[int64]string{}}
	// The app's copy is above 0: from there a server that did not vouch
	// for its epoch would tell it to start again.
	if tv.sync(t); tv.since == 0 {
		t.Fatal("the app's copy is at sequence 0")
	}
	token, err := os.ReadFile(filepath.Join(data, "admin.token"))
	if err != nil {
		t.Fatal(err)
	}

	// The second: on the same address, as a service started twice is, and
	// on an address of its own.
	for _, listen := range []string{addr, freeAddr(t)} {
		second := exec.Command(bin, "serve")
		second.Env = serveEnv(listen, data)
		out, err := second.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			t.Fatalf("a second server on %s: %v, want exit status 1\n%s", listen, err, out)
		}
		said := saidBesides(string(out), data)
		if !strings.Contains(said, "another runnel server is running on this data directory") || strings.Contains(said, "listen") ||
			strings.Contains(said, "epoch") || strings.Count(strings.TrimSpace(said), "\n") != 0 {
			t.Fatalf("a second server on %s said:\n%s", listen, out)
		}
	}
	if now, err := os.ReadFile(filepath.Join(data, "admin.token")); err != nil || !bytes.Equal(now, token) {
		t.Fatalf("the local admin token changed under the running server: %v", err)
	}
	run("battery staple\n", "user", "add", "grace")
	if id, now := serverEpoch(t, addr); id != instance || now != epoch {
		t.Fatalf("the first server after: instance %q, epoch %q", id, now)
	}
	tv.sync(t)
	seen := tv.since

	// The first stops cleanly and starts: the feed carries on from its
	// epoch, and the app with it.
	first.end(t, syscall.SIGTERM)
	first = serveBinary(t, bin, env)
	first.waitFor(t, `msg=listening addr=`+regexp.QuoteMeta(addr))
	_, next := serverEpoch(t, addr)
	first.waitFor(t, fmt.Sprintf(`msg="the change feed carries on" epoch=%s from=%s seq=%d`, next, epoch, seen))
	if tv.sync(t); tv.resets != 0 || tv.epoch != next {
		t.Fatalf("the app after the first server was restarted: %+v", tv)
	}

	// A server that is killed takes its lock with it: the next start is
	// not refused.
	first.end(t, syscall.SIGKILL)
	if _, err := os.Stat(filepath.Join(data, lockFile)); err != nil {
		t.Fatalf("the lock's file after a kill: %v", err)
	}
	first = serveBinary(t, bin, env)
	first.waitFor(t, `msg=listening addr=`+regexp.QuoteMeta(addr))
	first.end(t, syscall.SIGTERM)
}

// TestTwoBinariesStartedAtOnce starts two servers on one data directory at
// the same moment, each on an address of its own, round after round. One
// of them serves. The other is refused at the lock, and has written
// nothing: the one that serves carries on from the stop before, every
// round, and an app that syncs in every round never starts again. Without
// the lock both went on, and both took the stop before as their own to
// carry on from (D73).
func TestTwoBinariesStartedAtOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := builtBinary(t)
	data := filepath.Join(t.TempDir(), "data")
	addr := freeAddr(t)
	env := serveEnv(addr, data)
	root := filepath.Join(t.TempDir(), "films")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	first := serveBinary(t, bin, env)
	first.waitFor(t, `msg=listening addr=`+regexp.QuoteMeta(addr))
	for _, c := range [][]string{{"correct horse\n", "user", "add", "ada"}, {"", "library", "add", "--name", "Films", "--kind", "movies", "--root", root}} {
		cmd := exec.Command(bin, c[1:]...)
		cmd.Env = env
		cmd.Stdin = strings.NewReader(c[0])
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("runnel %s: %v\n%s", strings.Join(c[1:], " "), err, out)
		}
	}
	first.waitFor(t, `msg="items built" library=1 `)
	tv := &app{addr: addr, token: signIn(t, addr, "ada", "correct horse"), libraries: map[int64]string{}}
	// The app's copy is above 0: from there a server that did not vouch
	// for its epoch would tell it to start again.
	if tv.sync(t); tv.since == 0 {
		t.Fatal("the app's copy is at sequence 0")
	}
	_, before := serverEpoch(t, addr)
	first.end(t, syscall.SIGTERM)

	listening := regexp.MustCompile(`msg=listening addr=(\S+)`)
	for round := range 8 {
		addrs := freeAddrs(t, 2)
		pair := []*served{serveBinary(t, bin, serveEnv(addrs[0], data)), serveBinary(t, bin, serveEnv(addrs[1], data))}
		// Each of them listens or exits.
		var serving, refused *served
		for deadline := time.Now().Add(20 * time.Second); serving == nil || refused == nil; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("round %d: after 20 seconds, not one serving and one refused:\n%s\n%s", round, pair[0].logs.String(), pair[1].logs.String())
			}
			for _, s := range pair {
				if s == serving || s == refused {
					continue
				}
				select {
				case err := <-s.exited:
					s.done = true
					var exit *exec.ExitError
					if refused != nil || !errors.As(err, &exit) || exit.ExitCode() != 1 ||
						!strings.Contains(s.logs.String(), "another runnel server is running on this data directory") {
						t.Fatalf("round %d: a server exited: %v\n%s\nthe other:\n%s", round, err, pair[0].logs.String(), pair[1].logs.String())
					}
					refused = s
				default:
					if listening.MatchString(s.logs.String()) {
						if serving != nil {
							t.Fatalf("round %d: both servers listen:\n%s\n%s", round, pair[0].logs.String(), pair[1].logs.String())
						}
						serving = s
					}
				}
			}
		}
		if strings.Contains(saidBesides(refused.logs.String(), data), "epoch") {
			t.Fatalf("round %d: the server that was refused made an epoch:\n%s", round, refused.logs.String())
		}
		tv.addr = listening.FindStringSubmatch(serving.logs.String())[1]
		_, epoch := serverEpoch(t, tv.addr)
		serving.waitFor(t, fmt.Sprintf(`msg="the change feed carries on" epoch=%s from=%s `, epoch, before))
		if tv.sync(t); tv.resets != 0 || tv.epoch != epoch {
			t.Fatalf("round %d: the app: %+v, want it carried on into %s", round, tv, epoch)
		}
		before = epoch
		serving.end(t, syscall.SIGTERM)
	}
}
