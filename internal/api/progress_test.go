// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/model"
)

// progressFixture is a film of 100 minutes and a home video of 20
// seconds, with ada, an admin, signed in. Their files are rows only:
// nothing here reads them.
type progressFixture struct {
	*browse
	film, filmFile int64
	clip, clipFile int64
}

func newProgressFixture(t *testing.T) *progressFixture {
	t.Helper()
	ts := newTestServer(t)
	f := &progressFixture{browse: &browse{testServer: ts}}
	ctx := context.Background()
	for _, l := range []struct {
		name, kind, rel string
		ms              int64
		item, file      *int64
	}{
		{"Films", "movies", "Amber Atlas (1969)/Amber Atlas (1969).mkv", 6_000_000, &f.film, &f.filmFile},
		{"Home videos", "videos", "2019/Summer/Lake Day.mp4", 20_000, &f.clip, &f.clipFile},
	} {
		lib, err := ts.db.CreateLibrary(ctx, l.name, l.kind, "default", []string{"/" + l.kind}, 1)
		if err != nil {
			t.Fatal(err)
		}
		f.applyAndBuild(t, lib, db.ScanChanges{New: []db.SeenFile{{RelPath: l.rel, Kind: "video", Size: 1000, MtimeNS: 1}}}, 0)
		known, err := ts.db.KnownFiles(ctx, lib.Roots[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		k := known[l.rel]
		if _, err := ts.db.SaveProbe(ctx, db.ProbeTarget{FileID: k.ID, Size: k.Size, MtimeNS: k.MtimeNS},
			model.Probe{Container: "matroska", DurationMS: l.ms}, "", 1, 1); err != nil {
			t.Fatal(err)
		}
		items, err := ts.db.LibraryItems(ctx, lib.ID)
		if err != nil || len(items) != 1 {
			t.Fatalf("%s: %d items (%v)", l.name, len(items), err)
		}
		*l.item, *l.file = items[0].ID, k.ID
	}
	f.token = ts.signIn(t, "ada", true, "tv")
	return f
}

// report sends a progress report of the film, with what body changes, and
// answers its status.
func (f *progressFixture) report(t *testing.T, body map[string]any) int {
	t.Helper()
	full := map[string]any{"session": "s1", "item_id": f.film, "file_id": f.filmFile, "state": "playing", "mode": "direct"}
	for k, v := range body {
		full[k] = v
	}
	return f.call(t, "POST", "/api/v1/progress", f.token, "", full, nil).Code
}

// mustReport is report, which must answer 204.
func (f *progressFixture) mustReport(t *testing.T, body map[string]any) {
	t.Helper()
	if code := f.report(t, body); code != 204 {
		t.Fatalf("report %v: %d", body, code)
	}
}

func (f *progressFixture) seq(t *testing.T) int64 {
	t.Helper()
	s, err := f.db.Seq(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// listed reports the sessions GET /admin/sessions lists.
func (f *progressFixture) listed(t *testing.T) map[string]sessionRow {
	t.Helper()
	var page struct{ Sessions []sessionRow }
	if rec := f.call(t, "GET", "/api/v1/admin/sessions", f.token, "", nil, &page); rec.Code != 200 {
		t.Fatalf("sessions: %d", rec.Code)
	}
	out := map[string]sessionRow{}
	for _, r := range page.Sessions {
		out[r.Session] = r
	}
	return out
}

// TestALateReportChangesNothing: a playing report sent just before the
// stop, that arrives after it, leaves the film played (D64). Before, it
// was taken for a new session, and made the film unplayed again.
func TestALateReportChangesNothing(t *testing.T) {
	f := newProgressFixture(t)
	f.mustReport(t, map[string]any{"seq": 1, "position_ms": 5_700_000})
	f.advance(10 * time.Second)
	// The stop arrives before the report sent just before it.
	f.mustReport(t, map[string]any{"seq": 3, "position_ms": 5_821_000, "state": "stopped"})
	at := f.now().UnixMilli()
	played := stateBody{Played: true, PlayCount: 1, LastPlayedAt: &at, FileID: &f.filmFile}
	if s := f.state(t, f.token, f.film); !sameJSON(s, played) {
		t.Fatalf("after the stop: %+v", s)
	}
	seq := f.seq(t)
	f.advance(time.Second)
	f.mustReport(t, map[string]any{"seq": 2, "position_ms": 5_820_000})
	// A stop sent again, as a client does that did not hear the answer,
	// counts no second play.
	f.mustReport(t, map[string]any{"seq": 3, "position_ms": 5_821_000, "state": "stopped"})
	if s := f.state(t, f.token, f.film); !sameJSON(s, played) {
		t.Fatalf("after the late report: %+v, want it played as the stop left it", s)
	}
	if f.seq(t) != seq {
		t.Error("the late reports took a sequence value")
	}
	if _, ok := f.listed(t)["s1"]; ok {
		t.Error("the late report opened the session again")
	}

	// Within a session that plays, an older report changes nothing either.
	f.mustReport(t, map[string]any{"session": "s2", "seq": 7, "position_ms": 600_000, "state": "paused"})
	f.mustReport(t, map[string]any{"session": "s2", "seq": 6, "position_ms": 500_000, "state": "paused"})
	if s := f.state(t, f.token, f.film); s.PositionMS != 600_000 {
		t.Errorf("after an older report: %+v", s)
	}
	if r := f.listed(t)["s2"]; r.PositionMS == nil || *r.PositionMS != 600_000 {
		t.Errorf("the session's row after an older report: %+v", r)
	}

	// A client that sends no seq is served in the order its reports
	// arrive, and its session takes nothing after its stop.
	f.mustReport(t, map[string]any{"session": "s3", "position_ms": 5_900_000, "state": "stopped"})
	f.advance(time.Second)
	f.mustReport(t, map[string]any{"session": "s3", "position_ms": 5_890_000})
	if s := f.state(t, f.token, f.film); !s.Played || s.PlayCount != 2 {
		t.Errorf("a client without seq, after a late report: %+v", s)
	}

	for _, seq := range []any{0, -1, 1.5, "7"} {
		if code := f.report(t, map[string]any{"session": "s4", "seq": seq, "position_ms": 60_000}); code != 400 {
			t.Errorf("seq %v: %d, want 400", seq, code)
		}
	}
}

// TestAShortClipWatchedToItsEndIsPlayed: the 90% rule comes before the
// 30-second rule, so a clip of 20 seconds is played when it is watched to
// its end (D64). Before, its end was below 30 seconds, and it was
// cleared.
func TestAShortClipWatchedToItsEndIsPlayed(t *testing.T) {
	f := newProgressFixture(t)
	clip := map[string]any{"item_id": f.clip, "file_id": f.clipFile}
	with := func(m map[string]any) map[string]any {
		for k, v := range clip {
			m[k] = v
		}
		return m
	}
	f.mustReport(t, with(map[string]any{"seq": 1, "position_ms": 0}))
	f.advance(20 * time.Second)
	f.mustReport(t, with(map[string]any{"seq": 2, "position_ms": 20_000, "state": "stopped"}))
	at := f.now().UnixMilli()
	if s := f.state(t, f.token, f.clip); !sameJSON(s, stateBody{Played: true, PlayCount: 1, LastPlayedAt: &at, FileID: &f.clipFile}) {
		t.Fatalf("a clip watched to its end: %+v", s)
	}
	// Stopped half way, a second viewing counts nothing.
	f.mustReport(t, with(map[string]any{"session": "s2", "seq": 1, "position_ms": 10_000, "state": "stopped"}))
	if s := f.state(t, f.token, f.clip); !s.Played || s.PlayCount != 1 {
		t.Errorf("a clip stopped half way: %+v", s)
	}
}

// TestASilentSessionIsClosed: a session that sends no report for five
// minutes is closed as if it had stopped at its last report (D64). An
// app the system kills sends no stop, and before, a film watched to 97%
// stayed in progress for good.
func TestASilentSessionIsClosed(t *testing.T) {
	f := newProgressFixture(t)
	ctx := context.Background()
	f.mustReport(t, map[string]any{"seq": 1, "position_ms": 5_820_000}) // 97%
	at := f.now().UnixMilli()
	f.advance(4*time.Minute + 59*time.Second)
	f.closeSilent(ctx)
	if s := f.state(t, f.token, f.film); s.Played || s.PositionMS != 5_820_000 {
		t.Fatalf("after 4 min 59 s: %+v", s)
	}
	if _, ok := f.listed(t)["s1"]; !ok {
		t.Fatal("a session that plays is not listed")
	}
	f.advance(time.Second)
	f.closeSilent(ctx)
	if s := f.state(t, f.token, f.film); !sameJSON(s, stateBody{Played: true, PlayCount: 1, LastPlayedAt: &at, FileID: &f.filmFile}) {
		t.Fatalf("five minutes after the last report: %+v, want it played then", s)
	}
	if _, ok := f.listed(t)["s1"]; ok {
		t.Error("a closed session is listed")
	}
	// The device comes back and stops: it is the same playback, which
	// counts one play.
	f.advance(time.Hour / 4)
	f.mustReport(t, map[string]any{"seq": 2, "position_ms": 5_821_000, "state": "stopped"})
	if s := f.state(t, f.token, f.film); !s.Played || s.PlayCount != 1 {
		t.Errorf("a stop after the close: %+v, want one play", s)
	}

	// A player paused half way is closed too, which changes nothing; its
	// next report opens the session again.
	f.mustReport(t, map[string]any{"session": "s2", "seq": 1, "position_ms": 3_000_000, "state": "paused"})
	seq := f.seq(t)
	f.advance(silentAfter * time.Millisecond)
	f.closeSilent(ctx)
	if s := f.state(t, f.token, f.film); s.Played || s.PositionMS != 3_000_000 || s.PlayCount != 1 || f.seq(t) != seq {
		t.Fatalf("a paused player closed: %+v", s)
	}
	if _, ok := f.listed(t)["s2"]; ok {
		t.Error("the paused player's closed session is listed")
	}
	f.advance(time.Minute)
	f.mustReport(t, map[string]any{"session": "s2", "seq": 2, "position_ms": 3_000_000})
	if r, ok := f.listed(t)["s2"]; !ok || *r.State != "playing" {
		t.Errorf("the paused player resumed: %+v %v", r, ok)
	}
	// Played at its close, the film is in progress again when the person
	// plays on, and played again, with one more play, when they finish.
	f.mustReport(t, map[string]any{"session": "s2", "seq": 3, "position_ms": 5_990_000, "state": "stopped"})
	if s := f.state(t, f.token, f.film); !s.Played || s.PlayCount != 2 {
		t.Errorf("the second viewing finished: %+v", s)
	}
}

// TestASeekIsWrittenAtOnce: the ten seconds between writes are for the
// reports of steady playing. A seek is written at once (D64); before, one
// within ten seconds of the last write was dropped.
func TestASeekIsWrittenAtOnce(t *testing.T) {
	f := newProgressFixture(t)
	position := func() int64 { t.Helper(); return f.state(t, f.token, f.film).PositionMS }
	f.mustReport(t, map[string]any{"seq": 1, "position_ms": 600_000})
	f.advance(3 * time.Second)
	f.mustReport(t, map[string]any{"seq": 2, "position_ms": 603_000})
	if p := position(); p != 600_000 {
		t.Fatalf("steady playing 3 s after the last write: %d, want it not written", p)
	}
	f.advance(time.Second)
	f.mustReport(t, map[string]any{"seq": 3, "position_ms": 1_800_000})
	if p := position(); p != 1_800_000 {
		t.Fatalf("a seek 4 s after the last write: %d, want it written", p)
	}
	f.advance(2 * time.Second)
	f.mustReport(t, map[string]any{"seq": 4, "position_ms": 1_802_000})
	f.advance(time.Second)
	f.mustReport(t, map[string]any{"seq": 5, "position_ms": 1_700_000})
	if p := position(); p != 1_700_000 {
		t.Fatalf("a seek back: %d, want it written", p)
	}
	// From a pause, the position stays where it was.
	f.mustReport(t, map[string]any{"seq": 6, "position_ms": 1_700_500, "state": "paused"})
	f.advance(5 * time.Second)
	f.mustReport(t, map[string]any{"seq": 7, "position_ms": 1_700_500})
	f.advance(time.Second)
	f.mustReport(t, map[string]any{"seq": 8, "position_ms": 1_701_500})
	f.advance(time.Second)
	f.mustReport(t, map[string]any{"seq": 9, "position_ms": 2_400_000})
	if p := position(); p != 2_400_000 {
		t.Fatalf("a seek after a resume: %d, want it written", p)
	}
}

// TestTheStopsStatsReplaceTheFirst: the stop's figures replace those of
// the session's first report in the start-time log. A count of dropped
// frames taken as playback starts is near zero (D64).
func TestTheStopsStatsReplaceTheFirst(t *testing.T) {
	f := newProgressFixture(t)
	f.mustReport(t, map[string]any{"seq": 1, "position_ms": 60_000,
		"timings": map[string]any{"pressed_to_loaded_ms": 310, "pressed_to_playing_ms": 640},
		"stats":   map[string]any{"decoder": "mediacodec", "hardware": true, "dropped_frames": 0, "warmed": true}})
	f.advance(10 * time.Second)
	f.mustReport(t, map[string]any{"seq": 2, "position_ms": 70_000, "stats": map[string]any{"dropped_frames": 3}})
	f.advance(20 * time.Minute)
	f.mustReport(t, map[string]any{"seq": 3, "position_ms": 1_270_000, "state": "stopped",
		"stats": map[string]any{"dropped_frames": 412, "hardware": false}})
	type row struct {
		Warmed          bool    `json:"warmed"`
		ClientLoadedMS  *int64  `json:"client_loaded_ms"`
		ClientPlayingMS *int64  `json:"client_playing_ms"`
		Decoder         *string `json:"decoder"`
		Hardware        *bool   `json:"hardware"`
		DroppedFrames   *int64  `json:"dropped_frames"`
	}
	var page struct{ Rows []row }
	if rec := f.call(t, "GET", "/api/v1/admin/playlog", f.token, "", nil, &page); rec.Code != 200 || len(page.Rows) != 1 {
		t.Fatalf("playlog %d %+v", rec.Code, page)
	}
	r := page.Rows[0]
	if !r.Warmed || *r.ClientLoadedMS != 310 || *r.ClientPlayingMS != 640 || *r.Decoder != "mediacodec" || *r.Hardware ||
		*r.DroppedFrames != 412 {
		t.Errorf("the row after the stop %+v, want the stop's dropped frames and hardware, and the start's timings and decoder", r)
	}

	// A stop that is the first report with figures makes the row.
	f.mustReport(t, map[string]any{"session": "s2", "seq": 1, "position_ms": 60_000, "state": "stopped",
		"stats": map[string]any{"decoder": "libdav1d", "dropped_frames": 5}})
	page.Rows = nil
	f.call(t, "GET", "/api/v1/admin/playlog", f.token, "", nil, &page)
	if len(page.Rows) != 2 || *page.Rows[0].Decoder != "libdav1d" || *page.Rows[0].DroppedFrames != 5 {
		t.Errorf("rows %+v", page.Rows)
	}
}

// TestAReportOfAnUnknownItemRecordsNoSession: a report's ids are checked
// before its session is recorded (D64). Before, a report within ten
// seconds of the last write was not checked, and its ids went into the
// session that GET /admin/sessions lists.
func TestAReportOfAnUnknownItemRecordsNoSession(t *testing.T) {
	f := newProgressFixture(t)
	if code := f.report(t, map[string]any{"seq": 1, "item_id": 99_999, "position_ms": 60_000}); code != 404 {
		t.Fatalf("an item that does not exist: %d", code)
	}
	if code := f.report(t, map[string]any{"session": "s2", "seq": 1, "file_id": f.clipFile, "position_ms": 60_000}); code != 400 {
		t.Fatalf("a file of another item: %d", code)
	}
	if got := f.listed(t); len(got) != 0 {
		t.Fatalf("sessions recorded for reports that were refused: %+v", got)
	}

	// Within ten seconds of a write, another item is checked too, and the
	// session keeps what it had.
	f.mustReport(t, map[string]any{"seq": 1, "position_ms": 60_000})
	f.advance(2 * time.Second)
	if code := f.report(t, map[string]any{"seq": 2, "item_id": 99_999, "position_ms": 62_000}); code != 404 {
		t.Fatalf("an item that does not exist, 2 s after a write: %d", code)
	}
	if r := f.listed(t)["s1"]; r.Item == nil || r.Item.ID != f.film || *r.PositionMS != 60_000 {
		t.Errorf("the session after a refused report: %+v", r)
	}
	// The refused report took no place in the session.
	f.advance(time.Second)
	f.mustReport(t, map[string]any{"seq": 2, "position_ms": 63_000, "state": "paused"})
	if s := f.state(t, f.token, f.film); s.PositionMS != 63_000 {
		t.Errorf("the next report: %+v", s)
	}
}

// TestReportsOfOneSessionAreAppliedInOrder: reports of a session that
// arrive at once are applied one at a time, so the newest wins, whatever
// order they come in.
func TestReportsOfOneSessionAreAppliedInOrder(t *testing.T) {
	f := newProgressFixture(t)
	const n = 40
	order := rand.Perm(n)
	var wg sync.WaitGroup
	for _, i := range order {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if code := f.report(t, map[string]any{"seq": i + 1, "position_ms": 60_000 + int64(i)*1000, "state": "paused"}); code != 204 {
				t.Errorf("report %d: %d", i+1, code)
			}
		}()
	}
	wg.Wait()
	if s := f.state(t, f.token, f.film); s.PositionMS != 60_000+(n-1)*1000 {
		t.Errorf("after %d reports at once: %+v, want the newest's position", n, s)
	}
}

// TestACloseAndAStopAtOnce: the server's close of a silent session and
// the session's own stop, arriving at the same moment, count one play
// between them, whichever is applied first.
func TestACloseAndAStopAtOnce(t *testing.T) {
	f := newProgressFixture(t)
	ctx := context.Background()
	for i := range 20 {
		session := "c" + idStr(int64(i))
		f.mustReport(t, map[string]any{"session": session, "seq": 1, "position_ms": 5_820_000})
		f.advance(silentAfter * time.Millisecond)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); f.closeSilent(ctx) }()
		go func() {
			defer wg.Done()
			if code := f.report(t, map[string]any{"session": session, "seq": 2, "position_ms": 5_821_000, "state": "stopped"}); code != 204 {
				t.Errorf("the stop: %d", code)
			}
		}()
		wg.Wait()
		if s := f.state(t, f.token, f.film); !s.Played || s.PlayCount != i+1 {
			t.Fatalf("playback %d: %+v, want played %d times", i+1, s, i+1)
		}
	}
	if got := f.listed(t); len(got) != 0 {
		t.Errorf("sessions listed after their ends: %+v", got)
	}
}

// TestThePlaybacksOfOneSessionAreKeptToACap: a signed-in device that reports
// with a new session each time does not make the server's table grow. The
// ones that ended go first, and then the ones heard from longest ago; a
// session that a report holds is not taken from it.
func TestThePlaybacksOfOneSessionAreKeptToACap(t *testing.T) {
	f := newProgressFixture(t)
	for i := 0; i < 3*maxSessionsOf; i++ {
		f.advance(time.Second)
		f.mustReport(t, map[string]any{"session": fmt.Sprintf("flood-%d", i), "seq": 1, "position_ms": 0})
	}
	f.sessions.mu.Lock()
	n := len(f.sessions.by) // only ada has reported
	f.sessions.mu.Unlock()
	if n > maxSessionsOf {
		t.Fatalf("%d sessions of one person are kept, at most %d", n, maxSessionsOf)
	}
	// What is kept is the newest.
	f.sessions.mu.Lock()
	_, newest := f.sessions.by[sessionKey{user: 1, id: fmt.Sprintf("flood-%d", 3*maxSessionsOf-1)}]
	_, oldest := f.sessions.by[sessionKey{user: 1, id: "flood-0"}]
	f.sessions.mu.Unlock()
	if !newest || oldest {
		t.Errorf("the newest is kept: %v, the oldest is: %v", newest, oldest)
	}

	// The table as a whole is capped too, whoever's they are, and a session
	// that is held stays.
	ss := &sessions{by: map[sessionKey]*session{}}
	held := ss.hold(sessionKey{user: 1000, id: "held"}, 1)
	for i := 0; i < 3*maxSessions; i++ {
		se := ss.hold(sessionKey{user: int64(i % 100), id: fmt.Sprint(i)}, int64(i)+2)
		ss.mu.Lock()
		se.taken, se.seen = true, int64(i)+2
		if i%2 == 0 {
			se.ended = stoppedByClient
		}
		ss.mu.Unlock()
		ss.release(sessionKey{user: int64(i % 100), id: fmt.Sprint(i)}, se)
	}
	ss.mu.Lock()
	total, stays := len(ss.by), ss.by[sessionKey{user: 1000, id: "held"}] == held
	ss.mu.Unlock()
	if total > maxSessions || !stays {
		t.Errorf("%d sessions are kept, at most %d; the held one stays: %v", total, maxSessions, stays)
	}
}

// TestTheSilentLookSweepsWhatIsForgotten: nothing sweeps a table that
// nothing reports to, but the look for sessions that went silent.
func TestTheSilentLookSweepsWhatIsForgotten(t *testing.T) {
	f := newProgressFixture(t)
	f.mustReport(t, map[string]any{"seq": 1, "position_ms": 0, "state": "stopped"})
	f.advance(sessionIdle*time.Millisecond - time.Minute)
	f.closeSilent(context.Background())
	f.sessions.mu.Lock()
	n := len(f.sessions.by)
	f.sessions.mu.Unlock()
	if n != 1 {
		t.Fatalf("a session that ended is forgotten after %d sessions in 29 minutes", n)
	}
	f.advance(2 * time.Minute)
	f.closeSilent(context.Background())
	f.sessions.mu.Lock()
	n = len(f.sessions.by)
	f.sessions.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d sessions are kept past sessionIdle with nothing reporting", n)
	}
}

// TestAnotherItemInOneSessionIsAPlaybackOfItsOwn: a client that keeps its
// session id across two items, as one that plays on to the next without a
// new id does, gets a play and a row of the start-time log for each. Before,
// the second item's stats replaced the first's row, and a play counted for
// the first kept the second from counting.
func TestAnotherItemInOneSessionIsAPlaybackOfItsOwn(t *testing.T) {
	f := newProgressFixture(t)
	f.mustReport(t, map[string]any{"seq": 1, "position_ms": 60_000, "stats": map[string]any{"decoder": "first", "dropped_frames": 1}})
	f.mustReport(t, map[string]any{"seq": 2, "position_ms": 5_990_000, "state": "stopped"})
	if s := f.state(t, f.token, f.film); !s.Played || s.PlayCount != 1 {
		t.Fatalf("the film: %+v", s)
	}
	clip := map[string]any{"item_id": f.clip, "file_id": f.clipFile}
	next := func(seq int, position int, state string, stats map[string]any) {
		t.Helper()
		body := map[string]any{"seq": seq, "position_ms": position, "state": state}
		for k, v := range clip {
			body[k] = v
		}
		if stats != nil {
			body["stats"] = stats
		}
		f.mustReport(t, body)
	}
	next(3, 0, "playing", map[string]any{"decoder": "second", "dropped_frames": 2})
	next(4, 19_500, "stopped", map[string]any{"dropped_frames": 99})
	if s := f.state(t, f.token, f.clip); !s.Played || s.PlayCount != 1 {
		t.Errorf("the clip played to its end after a film that counted: %+v, want one play", s)
	}
	type row struct {
		ItemID        int64   `json:"item_id"`
		Decoder       *string `json:"decoder"`
		DroppedFrames *int64  `json:"dropped_frames"`
	}
	var page struct{ Rows []row }
	if rec := f.call(t, "GET", "/api/v1/admin/playlog", f.token, "", nil, &page); rec.Code != 200 || len(page.Rows) != 2 {
		t.Fatalf("the log: %d %+v, want a row for each item", rec.Code, page)
	}
	for _, r := range page.Rows {
		switch r.ItemID {
		case f.film:
			if *r.Decoder != "first" || *r.DroppedFrames != 1 {
				t.Errorf("the film's row was written over: %+v", r)
			}
		case f.clip:
			if *r.Decoder != "second" || *r.DroppedFrames != 99 {
				t.Errorf("the clip's row: %+v", r)
			}
		}
	}
}
