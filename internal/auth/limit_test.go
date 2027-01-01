// SPDX-License-Identifier: GPL-3.0-or-later

package auth

import (
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	l := NewLimiter(5, time.Minute, func() time.Time { return now })
	for i := range 5 {
		if _, _, ok := l.Take("192.0.2.1"); !ok {
			t.Fatalf("refused after %d tries", i)
		}
		now = now.Add(time.Second)
	}
	// A refused try does not count, so asking again makes no one wait longer.
	for range 3 {
		if _, wait, ok := l.Take("192.0.2.1"); ok || wait != 55*time.Second {
			t.Fatalf("after five tries: ok %v, wait %v", ok, wait)
		}
	}
	if _, _, ok := l.Take("192.0.2.2"); !ok {
		t.Fatal("another address is refused")
	}
	now = now.Add(55 * time.Second)
	if _, _, ok := l.Take("192.0.2.1"); !ok {
		t.Fatal("still refused once the first try left the window")
	}
}

// TestLimiterTakesAtOnce: of many tries at the same moment, as many as are
// allowed are taken, and no more.
func TestLimiterTakesAtOnce(t *testing.T) {
	l := NewLimiter(5, time.Minute, time.Now)
	var taken atomic.Int32
	var wg sync.WaitGroup
	for range 200 {
		wg.Go(func() {
			if _, _, ok := l.Take("192.0.2.1"); ok {
				taken.Add(1)
			}
		})
	}
	wg.Wait()
	if n := taken.Load(); n != 5 {
		t.Fatalf("%d tries taken at once, want 5", n)
	}
}

// TestLimiterGivesBack: a try given back is out of the count, and it is that
// try and not another; one that left the window takes no other with it.
func TestLimiterGivesBack(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	l := NewLimiter(2, time.Minute, func() time.Time { return now })
	first, _, _ := l.Take("a")
	now = now.Add(10 * time.Second)
	l.Take("a")
	l.GiveBack("a", first)
	if _, _, ok := l.Take("a"); !ok {
		t.Fatal("refused, though a try was given back")
	}
	// What is left are two tries at 10 s, and not the one at 0.
	if _, wait, ok := l.Take("a"); ok || wait != time.Minute {
		t.Fatalf("ok %v, wait %v, want a minute", ok, wait)
	}
	l.GiveBack("a", first)
	if _, _, ok := l.Take("a"); ok {
		t.Fatal("a try given back twice took another with it")
	}
	// The last one given back leaves nothing behind.
	only, _, _ := l.Take("b")
	l.GiveBack("b", only)
	if _, ok := l.tries["b"]; ok {
		t.Fatal("a key without tries is kept")
	}
}

// TestLimiterIsBounded: a flood of keys takes no more than maxKeys places,
// and those whose tries left the window go first.
func TestLimiterIsBounded(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	l := NewLimiter(1, time.Minute, func() time.Time { return now })
	for i := range maxKeys - 1 {
		l.Take(strconv.Itoa(i))
	}
	now = now.Add(time.Minute)
	l.Take("new")
	l.Take("newer")
	if len(l.tries) != 2 {
		t.Fatalf("%d keys, want the two inside the window", len(l.tries))
	}
	for i := range maxKeys + 500 {
		l.Take(strconv.Itoa(i))
	}
	if len(l.tries) != maxKeys {
		t.Fatalf("%d keys, want %d", len(l.tries), maxKeys)
	}
}

func TestNameKey(t *testing.T) {
	for _, same := range [][2]string{{"ada", "ADA"}, {"Noor É", "nOOR É"}} {
		if NameKey(same[0]) != NameKey(same[1]) {
			t.Errorf("%q and %q are one name to the login", same[0], same[1])
		}
	}
	// The last is the Kelvin sign, which Unicode's lower case makes a k.
	for _, other := range [][2]string{{"ada", "adan"}, {"ada", "ada "}, {"é", "É"}, {"kai", "\u212aai"}} {
		if NameKey(other[0]) == NameKey(other[1]) {
			t.Errorf("%q and %q are two names to the login", other[0], other[1])
		}
	}
	if n := len(NameKey(strings.Repeat("x", 4000))); n != 32 {
		t.Errorf("a long name's key has %d bytes", n)
	}
}
