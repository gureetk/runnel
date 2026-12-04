// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

package main

import (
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

// TestAnUncleanStopGivesTheFeedANewEpoch kills the binary that ships and
// takes away what a power cut can take, the commits that are only in the
// write-ahead log, which SQLite does not sync as they are made. The
// database is then the same server's, with its sequence further back. The
// start that follows cannot know what was lost, only that the server never
// closed its database, and makes a new epoch: an app that synced before is
// told to start again, though the sequence has passed what it saw (D60).
func TestAnUncleanStopGivesTheFeedANewEpoch(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := builtBinary(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	data := filepath.Join(t.TempDir(), "data")
	root := filepath.Join(t.TempDir(), "films")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "RUNNEL_LISTEN="+addr, "RUNNEL_DATA="+data, "RUNNEL_LOG=info", "RUNNEL_UPDATE_CHECK=off", "RUNNEL_NIGHTLY_BACKUP=off")

	var serve *exec.Cmd
	var exited chan error
	var logs *logBuffer
	start := func() {
		t.Helper()
		logs = &logBuffer{}
		serve = exec.Command(bin, "serve")
		serve.Env = env
		serve.Stdout, serve.Stderr = logs, logs
		if err := serve.Start(); err != nil {
			t.Fatal(err)
		}
		exited = make(chan error, 1)
		go func(c *exec.Cmd, done chan error) { done <- c.Wait() }(serve, exited)
		(&running{addr: addr, data: data, logs: logs}).waitFor(t, `msg=listening addr=`+regexp.QuoteMeta(addr))
	}
	stop := func(sig syscall.Signal) {
		t.Helper()
		serve.Process.Signal(sig)
		select {
		case err := <-exited:
			var exit *exec.ExitError
			if sig == syscall.SIGTERM && err != nil || sig == syscall.SIGKILL && !errors.As(err, &exit) {
				t.Fatalf("serve after %v: %v\n%s", sig, err, logs.String())
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("serve did not stop on %v:\n%s", sig, logs.String())
		}
		serve = nil
	}
	t.Cleanup(func() {
		if serve != nil {
			serve.Process.Kill()
			<-exited
		}
	})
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

	// A server with a person and a library, stopped cleanly once, so that
	// they are in runnel.db itself and not only in the log.
	start()
	run("correct horse\n", "user", "add", "ada")
	run("", "library", "add", "--name", "Films", "--kind", "movies", "--root", root)
	(&running{logs: logs}).waitFor(t, `msg="items built" library=1 `)
	tv := &app{addr: addr, token: signIn(t, addr, "ada", "correct horse"), libraries: map[int64]string{}}
	instance, first := serverEpoch(t, addr)
	stop(syscall.SIGTERM)
	if st := readState(t, data); st.Epoch != first || st.State != "stopped" {
		t.Fatalf("the record after SIGTERM: %+v", st)
	}
	for _, gone := range []string{"runnel.db-wal", "runnel.db-shm"} {
		if _, err := os.Stat(filepath.Join(data, gone)); err == nil {
			t.Fatalf("%s is still there after a clean stop", gone)
		}
	}

	// It starts in the same epoch. An app copies the library, the library
	// is renamed, and the app syncs: this is what it saw.
	start()
	if id, epoch := serverEpoch(t, addr); id != instance || epoch != first {
		t.Fatalf("after SIGTERM: instance %q, epoch %q, were %q and %q", id, epoch, instance, first)
	}
	checkpointed := latest(tv.token)
	tv.sync(t)
	run("", "library", "change", "1", "--name", "Films, renamed")
	run("", "library", "change", "1", "--name", "Films, renamed twice")
	tv.sync(t)
	seen := tv.since
	if tv.resets != 0 || tv.epoch != first || tv.libraries[1] != "Films, renamed twice" || seen <= checkpointed {
		t.Fatalf("the app before the kill: %+v, and the sequence was %d when the server started", tv, checkpointed)
	}

	// Killed. The record still says that a server is running.
	stop(syscall.SIGKILL)
	if st := readState(t, data); st.Epoch != first || st.State != "running" {
		t.Fatalf("the record after SIGKILL: %+v", st)
	}
	// And the power cut's part: the log, which held both renames, is gone.
	if fi, err := os.Stat(filepath.Join(data, "runnel.db-wal")); err != nil || fi.Size() == 0 {
		t.Fatalf("no write-ahead log was left by the kill: %v", err)
	}
	os.Remove(filepath.Join(data, "runnel.db-wal"))
	os.Remove(filepath.Join(data, "runnel.db-shm"))

	start()
	(&running{logs: logs}).waitFor(t, `level=WARN msg="the change feed has a new epoch, and every app fetches its copy of the library again: `+
		`the server was not stopped cleanly, and its last changes may be lost" epoch=[0-9a-f]{16} seq=\d+`)
	id, second := serverEpoch(t, addr)
	if id != instance || second == first {
		t.Fatalf("after the kill: instance %q (was %q), epoch %q (was %q)", id, instance, second, first)
	}
	// The same server, with its sequence back where the clean stop left
	// it, and the library under the name it had then.
	if now := latest(tv.token); now != checkpointed {
		t.Fatalf("the sequence after the kill and the loss of the log: %d, want %d", now, checkpointed)
	}
	// The sequence passes what the app saw, with other changes.
	for i := 0; latest(tv.token) <= seen; i++ {
		run("", "library", "change", "1", "--name", fmt.Sprintf("Films, take %d", i))
	}
	// The sequence alone carries the app on; the epoch tells it to start
	// again.
	if p := changes(t, addr, tv.token, seen, second); p.Reset {
		t.Fatalf("the sequence alone: %+v", p)
	}
	if p := changes(t, addr, tv.token, seen, first); !p.Reset || p.Epoch != second || p.InstanceID != instance {
		t.Fatalf("the app's sync after: %+v, want a reset in epoch %s", p, second)
	}
	tv.sync(t)
	fresh := &app{addr: addr, token: tv.token, libraries: map[int64]string{}}
	fresh.sync(t)
	if tv.resets != 1 || tv.epoch != second || tv.since != fresh.since || tv.libraries[1] != fresh.libraries[1] ||
		!strings.HasPrefix(tv.libraries[1], "Films, take ") {
		t.Fatalf("the app after it started again: %+v, and a new copy: %+v", tv, fresh)
	}

	// A kill with nothing lost is a new epoch too: the server cannot tell
	// the two apart.
	stop(syscall.SIGKILL)
	start()
	if id, third := serverEpoch(t, addr); id != instance || third == second || third == first {
		t.Fatalf("after a second kill: instance %q, epoch %q", id, third)
	}
	if now := latest(tv.token); now != fresh.since {
		t.Fatalf("a kill alone lost changes: the sequence is %d, was %d", now, fresh.since)
	}
	stop(syscall.SIGTERM)
}
