// SPDX-License-Identifier: GPL-3.0-or-later

package jellyfin

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gureetk/runnel/internal/tasks"
)

// holds says which files under dir hold the key.
func holds(t *testing.T, dir, key string) []string {
	t.Helper()
	var out []string
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if bytes.Contains(b, []byte(key)) {
			out = append(out, filepath.Base(p))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestTheKeyIsInMemoryOnly: while an import waits or runs, and after it,
// no file of the data directory and no line of the log holds Jellyfin's
// key. A restart therefore ends the run as failed, with the reason, and the
// next one may start.
func TestTheKeyIsInMemoryOnly(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	var logged bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e.im = NewImporter(e.db, e.dir, e.gate, log)
	e.q = tasks.New(e.db, e.gate, log)
	e.q.Register(e.im.Kind())

	release := e.gate.Hold()
	if err := e.im.Start(ctx, e.request(false)); err != nil {
		t.Fatal(err)
	}
	if in := holds(t, e.dir, e.jf.Key); len(in) != 0 {
		t.Fatalf("the key of a queued import is in %v", in)
	}
	if rows, _ := e.db.Tasks(ctx); len(rows) != 1 || strings.Contains(rows[0].Payload, e.jf.Key) || strings.Contains(rows[0].Payload, e.url) {
		t.Fatalf("the task: %+v", rows)
	}

	// The run is under way when the server stops: the queue keeps the task,
	// as it does any other's.
	stopping, stop := context.WithCancel(ctx)
	started := make(chan struct{})
	e.im.gate = waiting{started}
	release()
	ran := make(chan error)
	go func() { ran <- e.q.Run(stopping) }()
	<-started
	stop()
	<-ran
	if n, _ := e.db.CountTasks(ctx, "import", "queued"); n != 1 {
		t.Fatalf("%d import tasks queued after the stop, want the one that was cut short", n)
	}
	if in := holds(t, e.dir, e.jf.Key); len(in) != 0 {
		t.Fatalf("the key of an import that was cut short is in %v", in)
	}

	// The next start.
	next := NewImporter(e.db, e.dir, e.gate, log)
	if err := next.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	rep, err := next.Report(ctx, false)
	if err != nil || rep.State != "failed" || rep.Error == nil || !strings.Contains(*rep.Error, "start the import again") || rep.DryRun ||
		rep.At == 0 || rep.FinishedAt == nil {
		t.Fatalf("after the restart: %+v %v", rep, err)
	}
	asked := len(e.jf.Requests())
	q := tasks.New(e.db, e.gate, log)
	q.Register(next.Kind())
	if err := q.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(e.jf.Requests()) - asked; n != 0 {
		t.Fatalf("the import went on by itself after a restart, with %d requests", n)
	}
	if err := next.Start(ctx, e.request(false)); err != nil {
		t.Fatalf("an import after one that a restart ended: %v", err)
	}
	if err := q.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if rep, _ := next.Report(ctx, false); rep.State != "done" {
		t.Fatalf("the second import: %+v", rep)
	}
	// A start after an import that ended leaves its report alone.
	if err := next.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if rep, _ := next.Report(ctx, false); rep.State != "done" {
		t.Fatalf("after a start with nothing to end: %+v", rep)
	}
	if in := holds(t, e.dir, e.jf.Key); len(in) != 0 || strings.Contains(logged.String(), e.jf.Key) {
		t.Fatalf("the key is in %v, and the log says\n%s", in, logged.String())
	}
}

// waiting is a gate at which the first wait says so and then lasts until
// the run is stopped.
type waiting struct{ started chan struct{} }

func (w waiting) Wait(ctx context.Context) error {
	close(w.started)
	<-ctx.Done()
	return ctx.Err()
}

// TestATaskOfAnOlderVersionLosesItsKey: a version before this one kept the
// request in the task. Left queued or running, it ends as failed at the
// first start, and its key is in the database's file no more.
func TestATaskOfAnOlderVersionLosesItsKey(t *testing.T) {
	for _, state := range []string{"queued", "running"} {
		t.Run(state, func(t *testing.T) {
			e := newImportEnv(t)
			ctx := context.Background()
			if err := e.db.AddTask(ctx, "import", "jellyfin", 0, fmt.Sprintf(
				`{"url":%q,"api_key":%q,"users":{"ada":"ada"},"paths":null,"dry_run":true}`, e.url, e.jf.Key), 5); err != nil {
				t.Fatal(err)
			}
			if state == "running" {
				if _, ok, err := e.db.ClaimTask(ctx, "import", 10); err != nil || !ok {
					t.Fatal(ok, err)
				}
			}
			if in := holds(t, e.dir, e.jf.Key); len(in) == 0 {
				t.Fatal("the key is in no file: the test proves nothing")
			}
			if err := e.im.Recover(ctx); err != nil {
				t.Fatal(err)
			}
			if rep, err := e.im.Report(ctx, false); err != nil || rep.State != "failed" || !rep.DryRun || rep.Error == nil {
				t.Fatalf("%+v %v", rep, err)
			}
			if rows, _ := e.db.Tasks(ctx); len(rows) != 0 {
				t.Fatalf("left in the queue: %+v", rows)
			}
			if n := len(e.jf.Requests()); n != 0 {
				t.Fatalf("Jellyfin was asked %d times", n)
			}
			// The log beside the database goes when it is closed.
			if err := e.db.Close(); err != nil {
				t.Fatal(err)
			}
			if in := holds(t, e.dir, e.jf.Key); len(in) != 0 {
				t.Fatalf("the key is still in %v", in)
			}
		})
	}
}

// TestACancelledImportIsForgotten: an import that an admin takes out of
// the queue before it began ends, and the next may start.
func TestACancelledImportIsForgotten(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	defer e.gate.Hold()()
	if err := e.im.Start(ctx, e.request(true)); err != nil {
		t.Fatal(err)
	}
	if n, err := e.db.CancelWork(ctx, "import", 0); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if rep, err := e.im.Report(ctx, false); err != nil || rep.State != "failed" || rep.Error == nil || *rep.Error != errCanceled.Error() {
		t.Fatalf("%+v %v", rep, err)
	}
	if e.im.req != nil {
		t.Fatal("the request, and its key, is still in memory")
	}
	if err := e.im.Start(ctx, e.request(true)); err != nil {
		t.Fatalf("the next import: %v", err)
	}
}

// broken is a gate that panics when the run first waits at it.
type broken struct{ key string }

func (b broken) Wait(context.Context) error { panic("an invented fault with " + b.key) }

// TestAPanicEndsTheImport: a run that panics ends as failed, once. Its key
// is forgotten, the queue does not run it again, and the next import starts.
func TestAPanicEndsTheImport(t *testing.T) {
	e := newImportEnv(t)
	ctx := context.Background()
	var logged bytes.Buffer
	e.im.log = slog.New(slog.NewTextHandler(&logged, nil))
	e.im.gate = broken{e.jf.Key}
	if rep := e.run(e.request(false)); rep.State != "failed" || rep.Error == nil || *rep.Error != errBroken.Error() || rep.FinishedAt == nil {
		t.Fatalf("%+v", rep)
	}
	if e.im.req != nil || e.im.current != nil {
		t.Error("the run, and its key, is still in memory")
	}
	if n, err := e.db.CountTasks(ctx, "import", "queued", "running", "failed"); err != nil || n != 0 {
		t.Errorf("%d tasks are left to run again (%v)", n, err)
	}
	if said := logged.String(); !strings.Contains(said, "an invented fault") || !strings.Contains(said, "restart_test.go") || strings.Contains(said, e.jf.Key) {
		t.Errorf("the log:\n%s", said)
	}
	// The next one, with a fault after it has ended: its report stays.
	e.im.gate = e.gate
	e.im.Matched = func(context.Context) { panic("another fault") }
	checkCounts(t, e.run(e.request(false)), 3, 3, 1)
	if !strings.Contains(logged.String(), "another fault") {
		t.Error("the second fault was not met")
	}
}
