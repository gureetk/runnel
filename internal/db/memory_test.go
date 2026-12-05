// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"database/sql"
	"fmt"
	"os"
	osexec "os/exec"
	"regexp"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// glibcOnly skips a test where the C library is not glibc, as in the
// release, which is linked against musl: there is no arena to count.
func glibcOnly(t *testing.T) {
	t.Helper()
	if arenas() < 0 {
		t.Skip("the C library is not glibc")
	}
}

// fromThreads has n goroutines, each on an OS thread of its own and all
// holding theirs at once, use SQLite: each opens a database in memory and
// writes to it. Without a limit, glibc gives each of those threads an
// arena.
func fromThreads(t *testing.T, n int) {
	t.Helper()
	var ready, done sync.WaitGroup
	start := make(chan struct{})
	errs := make(chan error, n)
	ready.Add(n)
	done.Add(n)
	for i := 0; i < n; i++ {
		go func() {
			defer done.Done()
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			ready.Done()
			<-start
			d, err := sql.Open("sqlite3", ":memory:")
			if err != nil {
				errs <- err
				return
			}
			defer d.Close()
			d.SetMaxOpenConns(1)
			_, err = d.Exec(`CREATE TABLE t (b BLOB);
				WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 200)
				INSERT INTO t SELECT randomblob(1000) FROM n`)
			errs <- err
		}()
	}
	ready.Wait()
	close(start)
	done.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestOneArena: SQLite used from eight threads at once leaves glibc's
// malloc with one arena, since the limit is set before the Go runtime
// starts its first thread (D74).
func TestOneArena(t *testing.T) {
	glibcOnly(t)
	if os.Getenv("MALLOC_ARENA_MAX") != "" || strings.Contains(os.Getenv("GLIBC_TUNABLES"), "glibc.malloc.arena_max") {
		t.Skip("the environment sets glibc's limit on arenas")
	}
	fromThreads(t, 8)
	if n := arenas(); n != 1 {
		t.Fatalf("malloc has %d arenas, want 1", n)
	}
}

// TestArenasFromTheEnvironment: a limit that the environment sets wins. In
// a process of its own, with MALLOC_ARENA_MAX=4, the same eight threads
// leave more than one arena and at most four.
func TestArenasFromTheEnvironment(t *testing.T) {
	glibcOnly(t)
	if os.Getenv("RUNNEL_TEST_ARENAS") == "1" {
		fromThreads(t, 8)
		fmt.Printf("arenas=%d\n", arenas())
		return
	}
	cmd := osexec.Command(os.Args[0], "-test.run=^TestArenasFromTheEnvironment$", "-test.v")
	cmd.Env = append(os.Environ(), "RUNNEL_TEST_ARENAS=1", "MALLOC_ARENA_MAX=4")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	m := regexp.MustCompile(`(?m)^arenas=(-?\d+)$`).FindSubmatch(out)
	if m == nil {
		t.Fatalf("no count of arenas in\n%s", out)
	}
	n, _ := strconv.Atoi(string(m[1]))
	if n < 2 || n > 4 {
		t.Fatalf("with MALLOC_ARENA_MAX=4, malloc has %d arenas, want 2 to 4", n)
	}
}

// resident is the process's resident memory, in bytes.
func resident(t *testing.T) int64 {
	t.Helper()
	b, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		t.Skip("no /proc/self/statm:", err)
	}
	f := strings.Fields(string(b))
	pages, err := strconv.ParseInt(f[1], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return pages * int64(os.Getpagesize())
}

// TestFreeMemoryHandsBackWhatSQLiteFreed: 16 MB of pages that SQLite has
// freed, below memory it still uses, stay resident until FreeMemory hands
// them back.
func TestFreeMemoryHandsBackWhatSQLiteFreed(t *testing.T) {
	glibcOnly(t)
	fill := func(rows int) *sql.DB {
		d, err := sql.Open("sqlite3", ":memory:")
		if err != nil {
			t.Fatal(err)
		}
		d.SetMaxOpenConns(1)
		if _, err := d.Exec(`CREATE TABLE t (b BLOB);
			WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
			INSERT INTO t SELECT randomblob(1000) FROM n`, rows); err != nil {
			t.Fatal(err)
		}
		return d
	}
	// A database in memory keeps every page. The second is made after the
	// first, so that its pages lie above the first's in the heap, and the
	// first's, once freed, cannot go back by the heap's shrinking.
	first := fill(16000)
	second := fill(1000)
	defer second.Close()
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	debug.FreeOSMemory() // Go's part, so that what follows is the C library's
	before := resident(t)
	FreeMemory()
	after := resident(t)
	t.Logf("resident: %.1f MiB, then %.1f MiB", float64(before)/(1<<20), float64(after)/(1<<20))
	if before-after < 8<<20 {
		t.Fatalf("FreeMemory handed back %d bytes of the 16 MB SQLite freed, want 8 MiB or more", before-after)
	}
}
