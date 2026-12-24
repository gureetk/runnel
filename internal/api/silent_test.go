// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"strconv"
	"testing"
	"time"
)

// closeAll lets six minutes pass, with the server's look every 30 seconds.
func (f *progressFixture) closeAll() {
	for range 12 {
		f.advance(30 * time.Second)
		f.closeSilent(context.Background())
	}
}

// The close of a session that went silent is a stop at its last report
// (D64), and it writes only while the film's state is still what that
// session left: what another device or a person did since stays.
func TestTheCloseOfALeftDeviceKeepsWhatCameAfterIt(t *testing.T) {
	type r = map[string]any
	for _, c := range []struct {
		name     string
		left     r // the phone's last report
		then     []r
		played   bool
		position int64
	}{
		{"watched to its end on the TV", r{"position_ms": 5_340_000, "state": "paused"},
			[]r{{"position_ms": 5_340_000}, {"position_ms": 5_400_000}, {"position_ms": 5_460_000, "state": "stopped"}}, true, 0},
		{"watched on, on the TV, and stopped", r{"position_ms": 1_800_000, "state": "paused"},
			[]r{{"position_ms": 1_800_000}, {"position_ms": 1_860_000}, {"position_ms": 1_980_000, "state": "stopped"}}, false, 1_980_000},
		{"a phone that lost its network while it played", r{"position_ms": 1_800_000},
			[]r{{"position_ms": 1_800_000}, {"position_ms": 1_920_000, "state": "stopped"}}, false, 1_920_000},
		// The TV is closed later than the phone, so it is the TV's that counts.
		{"both went silent", r{"position_ms": 1_800_000},
			[]r{{"position_ms": 1_800_000}, {"position_ms": 1_920_000}}, false, 1_920_000},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newProgressFixture(t) // a film of 100 minutes
			say := func(session string, report r) {
				body := r{"session": session}
				for k, v := range report {
					body[k] = v
				}
				f.mustReport(t, body)
			}
			say("phone", r{"position_ms": c.left["position_ms"].(int) - 10_000})
			f.advance(10 * time.Second)
			say("phone", c.left)
			f.advance(20 * time.Second) // to the sofa
			for i, report := range c.then {
				if i > 0 {
					f.advance(time.Minute)
				}
				say("tv", report)
			}
			f.closeAll()
			got := f.state(t, f.token, f.film)
			if got.Played != c.played || got.PositionMS != c.position {
				t.Errorf("after both sessions closed: played %v at %d s, want %v at %d s",
					got.Played, got.PositionMS/1000, c.played, c.position/1000)
			}
		})
	}
}

// A mark made by hand after the player's last report stays.
func TestTheCloseOfASessionKeepsAMarkMadeAfterIt(t *testing.T) {
	for _, c := range []struct {
		name, method string
		played       bool
	}{
		{"marked as played", "PUT", true},
		{"marked as unplayed", "DELETE", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newProgressFixture(t)
			f.mustReport(t, map[string]any{"position_ms": 3_000_000})
			f.advance(10 * time.Second)
			f.mustReport(t, map[string]any{"position_ms": 3_010_000, "state": "paused"})
			f.advance(time.Minute)
			if rec := f.call(t, c.method, "/api/v1/items/"+strconv.FormatInt(f.film, 10)+"/played", f.token, "", nil, nil); rec.Code != 204 {
				t.Fatalf("mark: %d", rec.Code)
			}
			f.closeAll()
			if got := f.state(t, f.token, f.film); got.Played != c.played || got.PositionMS != 0 {
				t.Errorf("after the session closed: %+v", got)
			}
			if _, ok := f.listed(t)["s1"]; ok {
				t.Error("the session is still listed")
			}
		})
	}
}

// What the session played since its last write is still applied: a
// report of steady playing is written only once every ten seconds.
func TestTheCloseAppliesWhatWasNotWritten(t *testing.T) {
	f := newProgressFixture(t)
	f.mustReport(t, map[string]any{"position_ms": 3_000_000})
	f.advance(8 * time.Second)
	f.mustReport(t, map[string]any{"position_ms": 3_008_000})
	f.closeAll()
	if got := f.state(t, f.token, f.film); got.PositionMS != 3_008_000 {
		t.Errorf("after the close: %+v", got)
	}
}
