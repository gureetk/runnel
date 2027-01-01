// SPDX-License-Identifier: GPL-3.0-or-later

package away

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// short is a context whose time is over soon.
func short(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	t.Cleanup(cancel)
	return ctx
}

// TestDo: an answer and an error come back as they were given, and a client
// that left is not told that there was no room.
func TestDo(t *testing.T) {
	f := New()
	if n, err := Do(context.Background(), f, "a", func(context.Context) (int, error) { return 7, nil }); n != 7 || err != nil {
		t.Errorf("%d, %v", n, err)
	}
	bad := errors.New("bad")
	if _, err := Do(context.Background(), f, "a", func(context.Context) (int, error) { return 7, bad }); err != bad {
		t.Errorf("%v", err)
	}
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Do(gone, f, "b", func(ctx context.Context) (int, error) { return 7, nil }); !errors.Is(err, context.Canceled) {
		t.Errorf("a client that left: %v", err)
	}
}

// TestOneOfAKind: those who ask for the same while it runs share it, and its
// context ends when the last of them leaves, not the first. Who comes after
// that gets an answer of their own once the folder answers.
func TestOneOfAKind(t *testing.T) {
	f := New()
	var ran atomic.Int32
	back, over := make(chan struct{}), make(chan struct{})
	hang := func(ctx context.Context) (int, error) {
		n := ran.Add(1)
		if n == 1 {
			<-ctx.Done()
			close(over)
			<-back
			return 0, ctx.Err()
		}
		return int(n), nil
	}
	long, leave := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() {
		if _, err := Do(long, f, "a", hang); !errors.Is(err, context.Canceled) {
			t.Errorf("the one who stayed: %v", err)
		}
	})
	for ran.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	for range 5 {
		if _, err := Do(short(t), f, "a", hang); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("one who did not wait: %v", err)
		}
	}
	select {
	case <-over:
		t.Error("the work was ended while one waited")
	default:
	}
	leave()
	wg.Wait()
	<-over
	if n := ran.Load(); n != 1 {
		t.Errorf("it ran %d times", n)
	}
	time.AfterFunc(20*time.Millisecond, func() { close(back) })
	if n, err := Do(context.Background(), f, "a", hang); n != 2 || err != nil {
		t.Errorf("one who came after: %d, %v", n, err)
	}
}

// TestAMountThatIsReplaced: a call that hangs for good, as on a mount that
// another took the place of, does not answer for the folder for ever. But no
// more than a few hang for one folder.
func TestAMountThatIsReplaced(t *testing.T) {
	f := New()
	f.again = 0
	var ran atomic.Int32
	hang := make(chan struct{})
	defer close(hang)
	dead := func(context.Context) (int, error) { ran.Add(1); <-hang; return 0, nil }
	for range 5 {
		if _, err := Do(short(t), f, "a", dead); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("a dead folder: %v", err)
		}
	}
	if n := ran.Load(); n != attempts {
		t.Errorf("%d calls hang, want %d", n, attempts)
	}
	f = New()
	f.again = 0
	if _, err := Do(short(t), f, "a", dead); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a dead folder: %v", err)
	}
	if n, err := Do(short(t), f, "a", func(context.Context) (int, error) { return 7, nil }); n != 7 || err != nil {
		t.Errorf("the folder that took its place: %d, %v", n, err)
	}
}

// TestFull: no more than Most run at once. Who finds no room in their time is
// told so, and leaves nothing behind.
func TestFull(t *testing.T) {
	f := New()
	var running atomic.Int32
	back := make(chan struct{})
	hang := func(context.Context) (int, error) { running.Add(1); <-back; return 1, nil }
	ctx := short(t)
	var wg sync.WaitGroup
	for i := range Most {
		wg.Go(func() {
			if _, err := Do(ctx, f, strconv.Itoa(i), hang); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("%d: %v", i, err)
			}
		})
	}
	wg.Wait()
	if n := running.Load(); n != Most {
		t.Fatalf("%d run, want %d", n, Most)
	}
	if _, err := Do(short(t), f, "one more", hang); err != ErrFull {
		t.Errorf("with no room: %v", err)
	}
	close(back)
	if n, err := Do(context.Background(), f, "one more", hang); n != 1 || err != nil {
		t.Errorf("once there is room: %d, %v", n, err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		f.mu.Lock()
		kept := len(f.by)
		f.mu.Unlock()
		if kept == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d are kept", kept)
		}
	}
}
