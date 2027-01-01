// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/gureetk/runnel/internal/db"
)

const (
	// writeEvery is how often a playing session's position is written
	// (docs/04-api.md, section 7.6).
	writeEvery = 10_000 // ms
	// seekSlack is how far a playing report's position may be from where
	// steady playing since the session's last report puts it before the
	// report is taken for a seek, which is written at once (D64).
	seekSlack = 3_000 // ms
	// silentAfter is how long a session goes without a report before the
	// server closes it as if it had stopped (D64), and closeEvery how
	// often it looks for one.
	silentAfter = 5 * 60_000 // ms
	closeEvery  = 30 * time.Second
	// sessionIdle is how long a session is remembered after its last
	// report: after its stop or its close too, so that a late report of
	// it is known for one.
	sessionIdle = 30 * 60_000 // ms
	// maxSessions is how many sessions the server remembers, and
	// maxSessionsOf how many of them one person's. A session is a few
	// hundred bytes, and a house plays a handful at once; what a person's
	// device does not need goes first (docs/04-api.md, section 7.6).
	maxSessions   = 512
	maxSessionsOf = 32
	// maxMarked is how many ids one request marks, and maxRestored how many
	// states one Undo writes (docs/04-api.md, section 7.7).
	maxMarked   = 1000
	maxRestored = 2000
)

// stateBody is a user's watch state of a film, an episode or a home
// video (docs/04-api.md, section 2.1), with the file a playback last saved
// it from, or null.
type stateBody struct {
	PositionMS   int64  `json:"position_ms"`
	Played       bool   `json:"played"`
	PlayCount    int    `json:"play_count"`
	LastPlayedAt *int64 `json:"last_played_at"`
	FileID       *int64 `json:"file_id"`
}

func stateJSON(s db.State) *stateBody {
	return &stateBody{PositionMS: s.PositionMS, Played: s.Played, PlayCount: s.PlayCount, LastPlayedAt: int64OrNil(s.LastPlayedAt),
		FileID: int64OrNil(s.FileID)}
}

// personal is what belongs to the signed-in user on a set of cards: the
// state of films and episodes, the unplayed count of series and seasons,
// and when films and series went on My list.
type personal struct {
	states   map[int64]db.State
	unplayed map[int64]int
	listed   map[int64]int64
}

// personalOf reads the signed-in user's parts of some cards.
func (s *Server) personalOf(ctx context.Context, cards []db.Card) (personal, error) {
	c := callerOf(ctx)
	user := c.user.ID
	var items, series, seasons, listable []int64
	for _, card := range cards {
		switch card.Type {
		case "movie", "episode", "video":
			items = append(items, card.ID)
		case "series":
			series = append(series, card.ID)
		case "season":
			seasons = append(seasons, card.ID)
		}
		if card.Type == "movie" || card.Type == "series" || card.Type == "video" {
			listable = append(listable, card.ID)
		}
	}
	var p personal
	var err error
	if p.states, err = s.db.StatesOf(ctx, user, items, c.access); err != nil {
		return personal{}, err
	}
	if p.unplayed, err = s.db.Unplayed(ctx, user, series, seasons, c.access); err != nil {
		return personal{}, err
	}
	if p.listed, err = s.db.ListedOf(ctx, user, listable, c.access); err != nil {
		return personal{}, err
	}
	return p, nil
}

// state is the signed-in user's state of a film or an episode, also when
// it was never started.
func (p personal) state(id int64) *stateBody {
	if s, ok := p.states[id]; ok {
		return stateJSON(s)
	}
	return stateJSON(db.State{ItemID: id})
}

// sessions remembers each playback that reports progress
// (docs/04-api.md, section 7.6): what its last report said, when its
// position was last written, the highest seq it took, and whether it
// ended. One that ended is remembered too, for sessionIdle, so that a
// report that arrives after its stop is known for a late one (D64).
type sessions struct {
	mu        sync.Mutex
	by        map[sessionKey]*session
	lastSweep int64
}

type sessionKey struct {
	user int64
	id   string
}

// How a session ended.
const (
	stoppedByClient = "stopped" // its report said stopped
	closedSilent    = "closed"  // the server closed it after silentAfter without a report
)

type session struct {
	// turn is held while a report of the session, or its close, is
	// applied: one at a time, each judged by what the one before it left.
	turn sync.Mutex

	// The rest is guarded by sessions.mu.
	holders int    // reports and closes that hold it now: it is not forgotten while one does
	taken   bool   // it took a report; until then it is not listed, and it goes if its first is refused
	written int64  // when its position was last written; 0 never
	wrote   int64  // the change sequence value of the item's state after that write; 0 it had none
	seen    int64  // when it took its last report
	since   int64  // when it took its first report
	newest  int64  // the highest seq it took; 0 none
	ended   string // "" while it plays, or how it ended
	logID   int64  // its row of the start-time log; 0 none
	counted bool   // a stop or a close of it counted a play
	last    sessionReport
}

// sessionReport is what a progress report says about its playback.
type sessionReport struct {
	tokenID        int64
	itemID, fileID int64
	positionMS     int64
	state, mode    string
	seq            int64  // its place in its session; 0 when the client sent none
	playingMS      *int64 // Play pressed to the first frame, from the report that had timings
}

// hold finds a session, or makes one that is not listed until it takes a
// report, and keeps it from being forgotten until release.
func (ss *sessions) hold(key sessionKey, now int64) *session {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if now-ss.lastSweep > 60_000 {
		ss.sweepLocked(now)
	}
	se := ss.by[key]
	if se == nil {
		ss.makeRoomLocked(key.user)
		se = &session{}
		ss.by[key] = se
	}
	se.holders++
	return se
}

// sweep forgets the sessions that nothing holds and that took no report for
// sessionIdle.
func (ss *sessions) sweep(now int64) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	ss.sweepLocked(now)
}

func (ss *sessions) sweepLocked(now int64) {
	for k, v := range ss.by {
		if v.holders == 0 && now-v.seen > sessionIdle {
			delete(ss.by, k)
		}
	}
	ss.lastSweep = now
}

// makeRoomLocked forgets sessions until a new one of user's fits: the one
// that ended first, and of those the one heard from longest ago. A session
// that a report or a close holds is never forgotten, so the table may
// pass its caps by what is held at once.
func (ss *sessions) makeRoomLocked(user int64) {
	for {
		mine := 0
		for k := range ss.by {
			if k.user == user {
				mine++
			}
		}
		full := mine >= maxSessionsOf
		if !full && len(ss.by) < maxSessions {
			return
		}
		var victim sessionKey
		var worst *session
		for k, v := range ss.by {
			switch {
			case v.holders > 0, full && k.user != user:
			case worst == nil, (v.ended != "") && (worst.ended == ""),
				(v.ended != "") == (worst.ended != "") && v.seen < worst.seen:
				victim, worst = k, v
			}
		}
		if worst == nil {
			return
		}
		delete(ss.by, victim)
	}
}

// release lets go of a session that hold returned. One that took no
// report is forgotten: its first report was refused, and its ids are not
// recorded.
func (ss *sessions) release(key sessionKey, se *session) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	se.holders--
	if se.holders == 0 && !se.taken && ss.by[key] == se {
		delete(ss.by, key)
	}
}

// verdict is what to do with one report of a session.
type verdict struct {
	take    bool  // it is newer than what the session holds; false: it changes nothing
	write   bool  // its position is written now
	log     bool  // it makes the session's row of the start-time log
	restat  int64 // the row of the start-time log whose stats it replaces; 0 none
	counted bool  // the session counted a play already
	fresh   bool  // it names another item than the session's last report: a new playback in the same session
}

// judge decides what to do at now with a report of a session whose turn
// the caller holds (docs/04-api.md, section 7.6; D64). timed is a report
// that carries timings or stats, and stats one that carries stats.
func (ss *sessions) judge(se *session, rep sessionReport, timed, stats bool, now int64) verdict {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if se.taken {
		switch {
		case rep.seq != 0 && rep.seq <= se.newest:
			// Older than one it took, as a report that crossed the stop on
			// its way, or the same one again.
			return verdict{}
		case rep.seq == 0 && se.ended == stoppedByClient:
			// Without a seq a late report cannot be told from a new one, and
			// a playback that stopped sends no new one.
			return verdict{}
		}
	}
	// A report of steady playing is written once every writeEvery. Any
	// other is written at once: the first, a pause, a stop, a seek, one
	// that names another item or file, whose ids are checked so, and one
	// that opens a session that was closed.
	steady := rep.state == "playing" && se.taken && se.ended == "" &&
		rep.itemID == se.last.itemID && rep.fileID == se.last.fileID && !se.seek(rep, now)
	// A report of another item than the report before it is a playback of
	// its own, whatever its session says: it counts a play, and it makes a
	// row of the start-time log, as the first report of a session does.
	fresh := se.taken && rep.itemID != se.last.itemID
	v := verdict{take: true, write: !steady || now-se.written >= writeEvery, counted: se.counted && !fresh, fresh: fresh}
	v.log = timed && (se.logID == 0 || fresh)
	if rep.state == "stopped" && stats && se.logID != 0 && !fresh {
		v.restat = se.logID
	}
	return v
}

// seek reports whether a playing report's position is away from where
// steady playing since the session's last report puts it: a seek.
func (se *session) seek(rep sessionReport, now int64) bool {
	want := se.last.positionMS
	if se.last.state == "playing" {
		want += now - se.seen
	}
	return rep.positionMS > want+seekSlack || rep.positionMS < want-seekSlack
}

// took records a report that was applied at now. A stop ends the session.
func (ss *sessions) took(se *session, rep sessionReport, v verdict, saved db.Saved, now int64) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if !se.taken || v.fresh {
		se.taken, se.since = true, now
		if v.fresh {
			se.counted, se.logID = false, 0
		}
	}
	se.seen = now
	if v.write {
		se.written, se.wrote = now, saved.Seq
	}
	se.newest = max(se.newest, rep.seq)
	if rep.playingMS == nil {
		rep.playingMS = se.last.playingMS
	}
	se.last = rep
	se.counted = se.counted || saved.Counted
	se.ended = ""
	if rep.state == "stopped" {
		se.ended = stoppedByClient
	}
}

// logged records a session's row of the start-time log.
func (ss *sessions) logged(se *session, id int64) {
	ss.mu.Lock()
	se.logID = id
	ss.mu.Unlock()
}

// hasRow reports whether the start of the playback that a session last
// reported has its row of the playback log, where that is one of fileID.
func (ss *sessions) hasRow(key sessionKey, fileID int64) bool {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	se := ss.by[key]
	return se != nil && se.logID != 0 && se.last.fileID == fileID
}

// liveSession is a session that plays, as GET /admin/sessions lists it.
type liveSession struct {
	key         sessionKey
	since, seen int64
	last        sessionReport
}

// live copies the sessions that report progress and have not ended.
func (ss *sessions) live() []liveSession {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	var out []liveSession
	for k, v := range ss.by {
		if v.taken && v.ended == "" {
			out = append(out, liveSession{key: k, since: v.since, seen: v.seen, last: v.last})
		}
	}
	return out
}

type heldSession struct {
	key sessionKey
	se  *session
}

// silent holds the sessions that play and have taken no report for
// silentAfter at now. The caller releases each.
func (ss *sessions) silent(now int64) []heldSession {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	var out []heldSession
	for k, v := range ss.by {
		if v.taken && v.ended == "" && now-v.seen >= silentAfter {
			v.holders++
			out = append(out, heldSession{k, v})
		}
	}
	// In the order of their last reports, not the map's.
	slices.SortFunc(out, func(a, b heldSession) int { return cmp.Compare(a.se.seen, b.se.seen) })
	return out
}

// closing is what the close of a silent session applies: its last
// report, when that came, whether it counted a play, and what its last
// write left the item's state at.
type closing struct {
	last      sessionReport
	at, wrote int64
	counted   bool
}

// toClose is what to close a silent session with. False when it took a
// report meanwhile, or ended. The caller holds its turn.
func (ss *sessions) toClose(se *session, now int64) (c closing, ok bool) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if !se.taken || se.ended != "" || now-se.seen < silentAfter {
		return closing{}, false
	}
	return closing{last: se.last, at: se.seen, wrote: se.wrote, counted: se.counted}, true
}

// closed records the close of a silent session.
func (ss *sessions) closed(se *session, saved db.Saved) {
	ss.mu.Lock()
	se.ended = closedSilent
	se.counted = se.counted || saved.Counted
	ss.mu.Unlock()
}

// CloseSilent closes, every closeEvery until ctx ends, the sessions that
// have taken no report for five minutes, each as if it had stopped at its
// last report (D64): an app that the system killed, or a device that lost
// its power or its network, sends no stop.
func (s *Server) CloseSilent(ctx context.Context) {
	// Said so that a test can tell that the server started this.
	s.log.Debug("closing silent playbacks", "every", closeEvery)
	tick := time.NewTicker(closeEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.closeSilent(ctx)
		}
	}
}

// closeSilent closes the sessions that are silent now.
func (s *Server) closeSilent(ctx context.Context) {
	now := s.now().UnixMilli()
	for _, h := range s.sessions.silent(now) {
		s.closeSession(ctx, h.key, h.se, now)
		s.sessions.release(h.key, h.se)
	}
	// A server nobody reports to would keep what it holds for good, since
	// a report is what sweeps.
	s.sessions.sweep(now)
}

// closeSession judges a silent session as a stop at its last report. A
// report that came meanwhile keeps it open. When anything else wrote the
// item's state since the session did, as a playback on another device or a
// mark made by hand, the session is closed and the state is left as it is.
// When the write fails it stays open, and the next look tries again.
func (s *Server) closeSession(ctx context.Context, key sessionKey, se *session, now int64) {
	se.turn.Lock()
	defer se.turn.Unlock()
	c, ok := s.sessions.toClose(se, now)
	if !ok {
		return
	}
	saved, err := s.db.SaveProgress(ctx, key.user, db.Progress{ItemID: c.last.itemID, FileID: c.last.fileID,
		PositionMS: c.last.positionMS, Stopped: true, Counted: c.counted, At: c.at, IfSeq: &c.wrote}, db.AllAccess())
	switch {
	case errors.Is(err, db.ErrNotFound), errors.Is(err, db.ErrNoState), errors.Is(err, db.ErrWrongFile):
		// Its item or its file went since: there is nothing to judge.
	case err != nil:
		if ctx.Err() == nil && !errors.Is(err, db.ErrClosed) {
			s.log.Warn("could not close a playback that sent no report", "err", err)
		}
		return
	}
	s.sessions.closed(se, saved)
}

type progressBody struct {
	Session    string `json:"session"`
	Seq        *int64 `json:"seq"`
	ItemID     *int64 `json:"item_id"`
	FileID     *int64 `json:"file_id"`
	PositionMS *int64 `json:"position_ms"`
	State      string `json:"state"`
	Mode       string `json:"mode"`
	AudioIdx   *int   `json:"audio_idx"`
	SubIdx     *int   `json:"sub_idx"`
	Timings    *struct {
		Loaded  *int64 `json:"pressed_to_loaded_ms"`
		Playing *int64 `json:"pressed_to_playing_ms"`
	} `json:"timings"`
	Stats *struct {
		Decoder       *string `json:"decoder"`
		Hardware      *bool   `json:"hardware"`
		DroppedFrames *int64  `json:"dropped_frames"`
		Warmed        *bool   `json:"warmed"`
	} `json:"stats"`
}

var progressModes = map[string]bool{"direct": true, "transcode": true, "sidecar": true, "remux": true}

func negative(ns ...*int64) bool {
	for _, n := range ns {
		if n != nil && *n < 0 {
			return true
		}
	}
	return false
}

// handleProgress is POST /progress (docs/04-api.md, section 7.6).
func (s *Server) handleProgress(w http.ResponseWriter, r *http.Request) {
	var b progressBody
	if !s.decode(w, r, &b) {
		return
	}
	switch {
	case b.Session == "" || len(b.Session) > 64:
		s.fail(w, r, http.StatusBadRequest, "bad_request", "session is 1 to 64 characters")
		return
	case b.Seq != nil && *b.Seq < 1:
		s.fail(w, r, http.StatusBadRequest, "bad_request", "seq is a whole number from 1")
		return
	case b.ItemID == nil || b.FileID == nil || b.PositionMS == nil:
		s.fail(w, r, http.StatusBadRequest, "bad_request", "item_id, file_id and position_ms are needed")
		return
	case *b.PositionMS < 0:
		s.fail(w, r, http.StatusBadRequest, "bad_request", "position_ms is not negative")
		return
	case b.State != "playing" && b.State != "paused" && b.State != "stopped":
		s.fail(w, r, http.StatusBadRequest, "bad_request", `state is "playing", "paused" or "stopped"`)
		return
	case !progressModes[b.Mode]:
		s.fail(w, r, http.StatusBadRequest, "bad_request", `mode is "direct", "transcode", "sidecar" or "remux"`)
		return
	case b.Timings != nil && negative(b.Timings.Loaded, b.Timings.Playing),
		b.Stats != nil && negative(b.Stats.DroppedFrames):
		s.fail(w, r, http.StatusBadRequest, "bad_request", "timings and counts are not negative")
		return
	}
	c := callerOf(r.Context())
	key := sessionKey{user: c.user.ID, id: b.Session}
	rep := sessionReport{tokenID: c.tokenID, itemID: *b.ItemID, fileID: *b.FileID, positionMS: *b.PositionMS, state: b.State, mode: b.Mode}
	if b.Seq != nil {
		rep.seq = *b.Seq
	}
	if b.Timings != nil {
		rep.playingMS = b.Timings.Playing
	}
	// The session's reports are applied one at a time, and its ids are
	// checked before it is recorded.
	se := s.sessions.hold(key, s.now().UnixMilli())
	defer s.sessions.release(key, se)
	se.turn.Lock()
	defer se.turn.Unlock()
	now := s.now().UnixMilli()
	v := s.sessions.judge(se, rep, b.Timings != nil || b.Stats != nil, b.Stats != nil, now)
	if !v.take {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var saved db.Saved
	if v.write {
		var err error
		saved, err = s.db.SaveProgress(r.Context(), c.user.ID, db.Progress{ItemID: *b.ItemID, FileID: *b.FileID,
			PositionMS: *b.PositionMS, Stopped: b.State == "stopped", Counted: v.counted, At: now}, c.access)
		switch {
		case errors.Is(err, db.ErrNotFound):
			s.fail(w, r, http.StatusNotFound, "not_found", "no such item")
			return
		case errors.Is(err, db.ErrNoState):
			s.fail(w, r, http.StatusBadRequest, "bad_request", "progress is for films and episodes")
			return
		case errors.Is(err, db.ErrWrongFile):
			s.fail(w, r, http.StatusBadRequest, "bad_request", "file_id is not one of the item's files")
			return
		case err != nil:
			s.internal(w, r, err)
			return
		}
	} else if !c.access.All() {
		if _, err := s.db.Item(r.Context(), *b.ItemID, c.access); errors.Is(err, db.ErrNotFound) {
			s.fail(w, r, http.StatusNotFound, "not_found", "no such item")
			return
		} else if err != nil {
			s.internal(w, r, err)
			return
		}
	}
	s.sessions.took(se, rep, v, saved, now)
	if v.log {
		start := db.PlayStart{At: now, UserID: c.user.ID, TokenID: c.tokenID, ItemID: *b.ItemID, FileID: *b.FileID, Mode: b.Mode}
		if t := b.Timings; t != nil {
			start.LoadedMS, start.PlayingMS = t.Loaded, t.Playing
		}
		if st := b.Stats; st != nil {
			if st.Decoder != nil {
				start.Decoder = *st.Decoder
			}
			start.Hardware, start.DroppedFrames = st.Hardware, st.DroppedFrames
			start.Warmed = st.Warmed != nil && *st.Warmed
		}
		// A session's last stream may be of a playback before this one: of
		// another file, or of the same before it was played as it is.
		t := s.streams.of(key)
		if t != nil && t.fileID != *b.FileID {
			t = nil
		}
		// The server's side of a transcode's start: its first byte, its
		// encoder, and whether it claimed a warm-up.
		if t != nil && (b.Mode == "transcode" || b.Mode == "sidecar") {
			if ms := t.firstByteMS.Load(); ms >= 0 {
				start.ServerFirstByteMS = &ms
			}
			start.Encoder = t.encoder
			start.Warmed = start.Warmed || t.warmed
		}
		// A fall down the ladder is told in the start's row, once, and the
		// row that told of it before goes (playfail.go). The player may have
		// gone on to play the file as it is.
		if t != nil {
			t.telling.mu.Lock()
			defer t.telling.mu.Unlock()
			if !t.telling.told {
				start.Tried, start.InPlaceOf = t.tried, t.telling.row
			}
		}
		id, err := s.db.LogPlay(r.Context(), start)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		s.sessions.logged(se, id)
		if t != nil {
			t.telling.told = true
		}
	}
	// The stop's figures replace the start's: a count of dropped frames
	// taken as playback starts is near zero (D64).
	if v.restat != 0 {
		st := db.PlayStats{Hardware: b.Stats.Hardware, DroppedFrames: b.Stats.DroppedFrames}
		if b.Stats.Decoder != nil {
			st.Decoder = *b.Stats.Decoder
		}
		if err := s.db.SetPlayStats(r.Context(), v.restat, st); err != nil {
			s.internal(w, r, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

type previousEntry struct {
	ItemID int64 `json:"item_id"`
	stateBody
}

// marked answers a request that marked items: 204, or with
// ?return=previous 200, the states replaced and the sequence value that
// Undo gives back as if_seq (docs/04-api.md, section 7.7).
func (s *Server) marked(w http.ResponseWriter, m db.Marked, wantPrevious bool) {
	if !wantPrevious {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	out := make([]previousEntry, 0, len(m.Previous))
	for _, p := range m.Previous {
		out = append(out, previousEntry{ItemID: p.ItemID, stateBody: *stateJSON(p)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"previous": out, "seq": m.Seq})
}

// wantsPrevious reads ?return=, or answers 400.
func (s *Server) wantsPrevious(w http.ResponseWriter, r *http.Request) (want, ok bool) {
	switch v := r.URL.Query().Get("return"); v {
	case "":
		return false, true
	case "previous":
		return true, true
	default:
		s.fail(w, r, http.StatusBadRequest, "bad_request", `return is "previous"`)
		return false, false
	}
}

// handlePlayed is PUT and DELETE /items/{id}/played.
func (s *Server) handlePlayed(played bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		want, ok := s.wantsPrevious(w, r)
		if !ok {
			return
		}
		c := callerOf(r.Context())
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		_, gerr := s.db.Item(r.Context(), id, c.access)
		switch {
		case err != nil || errors.Is(gerr, db.ErrNotFound):
			s.fail(w, r, http.StatusNotFound, "not_found", "no such item")
			return
		case gerr != nil:
			s.internal(w, r, gerr)
			return
		}
		m, err := s.db.MarkPlayed(r.Context(), c.user.ID, []int64{id}, played, s.now().UnixMilli(), c.access)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		s.marked(w, m, want)
	}
}

// handlePlayedMany is PUT /items/played: the items of ids marked played, or
// unplayed with "played": false. A DELETE has no body, so there is no
// second route for the other way.
func (s *Server) handlePlayedMany(w http.ResponseWriter, r *http.Request) {
	want, ok := s.wantsPrevious(w, r)
	if !ok {
		return
	}
	var b struct {
		IDs    []int64 `json:"ids"`
		Played *bool   `json:"played"`
	}
	if !s.decode(w, r, &b) {
		return
	}
	if len(b.IDs) > maxMarked {
		s.fail(w, r, http.StatusBadRequest, "bad_request", "at most 1000 ids")
		return
	}
	c := callerOf(r.Context())
	m, err := s.db.MarkPlayed(r.Context(), c.user.ID, b.IDs, b.Played == nil || *b.Played, s.now().UnixMilli(), c.access)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.marked(w, m, want)
}

// handleRestore is PUT /items/state: Undo (docs/04-api.md, section 7.7).
func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	var b struct {
		IfSeq  *int64 `json:"if_seq"`
		States []struct {
			ItemID       *int64 `json:"item_id"`
			PositionMS   int64  `json:"position_ms"`
			Played       bool   `json:"played"`
			PlayCount    int    `json:"play_count"`
			LastPlayedAt *int64 `json:"last_played_at"`
			FileID       *int64 `json:"file_id"`
		} `json:"states"`
	}
	if !s.decodeUpTo(w, r, &b, bodyLimitUndo) {
		return
	}
	if len(b.States) > maxRestored {
		s.fail(w, r, http.StatusBadRequest, "bad_request", "at most 2000 states")
		return
	}
	if b.IfSeq != nil && *b.IfSeq < 0 {
		s.fail(w, r, http.StatusBadRequest, "bad_request", "if_seq is a sequence value, not negative")
		return
	}
	states := make([]db.State, 0, len(b.States))
	for _, e := range b.States {
		switch {
		case e.ItemID == nil:
			s.fail(w, r, http.StatusBadRequest, "bad_request", "every state has an item_id")
			return
		case e.PositionMS < 0 || e.PlayCount < 0 || negative(e.LastPlayedAt, e.FileID):
			s.fail(w, r, http.StatusBadRequest, "bad_request", "positions, counts, times and files are not negative")
			return
		case e.Played && e.PositionMS != 0:
			s.fail(w, r, http.StatusBadRequest, "bad_request", "a played item has no position")
			return
		}
		st := db.State{ItemID: *e.ItemID, PositionMS: e.PositionMS, Played: e.Played, PlayCount: e.PlayCount}
		if e.LastPlayedAt != nil {
			st.LastPlayedAt = *e.LastPlayedAt
		}
		if e.FileID != nil {
			st.FileID = *e.FileID
		}
		states = append(states, st)
	}
	c := callerOf(r.Context())
	skipped, err := s.db.RestoreStates(r.Context(), c.user.ID, states, b.IfSeq, c.access)
	switch {
	case errors.Is(err, db.ErrNoState):
		s.fail(w, r, http.StatusBadRequest, "bad_request", "watch state is for films, episodes and home videos")
		return
	case err != nil:
		s.internal(w, r, err)
		return
	case b.IfSeq == nil:
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if skipped == nil {
		skipped = []int64{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"skipped": skipped})
}

// prefsBody is a track choice (docs/04-api.md, section 7.8). Besides the
// languages it holds what the chosen tracks looked like: the audio track's
// title and channels and the subtitle track's title and forced flag, each
// null when it was not recorded.
type prefsBody struct {
	AudioLang     *string `json:"audio_lang"`
	AudioTitle    *string `json:"audio_title"`
	AudioChannels *int    `json:"audio_channels"`
	SubLang       *string `json:"sub_lang"`
	SubTitle      *string `json:"sub_title"`
	SubForced     *bool   `json:"sub_forced"`
	SubMode       *string `json:"sub_mode"`
}

func prefsJSON(p db.Prefs) prefsBody {
	var channels *int
	if p.AudioChannels > 0 {
		channels = &p.AudioChannels
	}
	var forced *bool
	if p.SubForced.Valid {
		forced = &p.SubForced.Bool
	}
	return prefsBody{AudioLang: strOrNil(p.AudioLang), AudioTitle: strOrNil(p.AudioTitle), AudioChannels: channels,
		SubLang: strOrNil(p.SubLang), SubTitle: strOrNil(p.SubTitle), SubForced: forced, SubMode: strOrNil(p.SubMode)}
}

const (
	// maxTitle is the longest title of a track that a choice keeps, in
	// bytes of UTF-8 (docs/04-api.md, section 7.8).
	maxTitle = 200
	// maxChannels is the most channels a choice names.
	maxChannels = 255
)

var subModes = map[string]bool{"off": true, "forced": true, "auto": true, "on": true}

// validLang reports whether a language is one a track can carry: at most
// 16 letters, digits and hyphens.
func validLang(l string) bool {
	if l == "" || len(l) > 16 {
		return false
	}
	for _, c := range l {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// readPrefs reads a track choice from a request, or answers 400.
func (s *Server) readPrefs(w http.ResponseWriter, r *http.Request) (db.Prefs, bool) {
	var b prefsBody
	if !s.decode(w, r, &b) {
		return db.Prefs{}, false
	}
	if b.SubMode == nil || !subModes[*b.SubMode] {
		s.fail(w, r, http.StatusBadRequest, "bad_request", `sub_mode is "off", "forced", "auto" or "on"`)
		return db.Prefs{}, false
	}
	p := db.Prefs{SubMode: *b.SubMode}
	if b.SubForced != nil {
		p.SubForced = sql.NullBool{Bool: *b.SubForced, Valid: true}
	}
	for _, l := range []struct {
		in  *string
		out *string
	}{{b.AudioLang, &p.AudioLang}, {b.SubLang, &p.SubLang}} {
		if l.in == nil {
			continue
		}
		if !validLang(*l.in) {
			s.fail(w, r, http.StatusBadRequest, "bad_request", "a language is at most 16 letters, digits and hyphens, or null")
			return db.Prefs{}, false
		}
		*l.out = *l.in
	}
	for _, t := range []struct {
		in  *string
		out *string
	}{{b.AudioTitle, &p.AudioTitle}, {b.SubTitle, &p.SubTitle}} {
		if t.in == nil {
			continue
		}
		if *t.in == "" || len(*t.in) > maxTitle {
			s.fail(w, r, http.StatusBadRequest, "bad_request", "a title is 1 to 200 bytes of text, or null")
			return db.Prefs{}, false
		}
		*t.out = *t.in
	}
	if b.AudioChannels != nil {
		if *b.AudioChannels < 1 || *b.AudioChannels > maxChannels {
			s.fail(w, r, http.StatusBadRequest, "bad_request", "audio_channels is a whole number from 1 to 255, or null")
			return db.Prefs{}, false
		}
		p.AudioChannels = *b.AudioChannels
	}
	return p, true
}

// levelPrefsBody is a track choice and the level it was made at: "season",
// "series", "library" or "general" (docs/04-api.md, section 2.2).
type levelPrefsBody struct {
	Level string `json:"level"`
	prefsBody
}

// handleItemPrefs is PUT /items/{id}/prefs, for an id that is a series or
// a season, and with reset DELETE (docs/04-api.md, section 7.8; D110).
func (s *Server) handleItemPrefs(reset bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		set, what := s.db.SetItemPrefs, "no such series or season"
		if !reset {
			switch v := r.URL.Query()["season_only"]; {
			case len(v) == 0, len(v) == 1 && v[0] == "false":
			case len(v) == 1 && v[0] == "true":
				set, what = s.db.SetSeasonOnlyPrefs, "no such season"
			default:
				s.fail(w, r, http.StatusBadRequest, "bad_request", "season_only is true or false")
				return
			}
		}
		s.writePrefs(w, r, reset, set, what)
	}
}

// handleLibraryPrefs is PUT /libraries/{id}/prefs, the user's default for
// a library, and with reset DELETE.
func (s *Server) handleLibraryPrefs(reset bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.writePrefs(w, r, reset, s.db.SetLibraryPrefs, "no such library")
	}
}

// writePrefs writes the track choice of a request's body with set, or an
// empty one for a reset, for the thing the path names.
func (s *Server) writePrefs(w http.ResponseWriter, r *http.Request, reset bool,
	set func(ctx context.Context, userID, id int64, p db.Prefs, acc db.Access) error, missing string) {
	var p db.Prefs
	if !reset {
		var ok bool
		if p, ok = s.readPrefs(w, r); !ok {
			return
		}
	}
	id, perr := strconv.ParseInt(r.PathValue("id"), 10, 64)
	err := db.ErrNotFound
	if perr == nil {
		c := callerOf(r.Context())
		err = set(r.Context(), c.user.ID, id, p, c.access)
	}
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, db.ErrNotFound):
		s.fail(w, r, http.StatusNotFound, "not_found", missing)
	default:
		s.internal(w, r, err)
	}
}

// handleSetMyPrefs is PUT /auth/me/prefs: the user's track defaults.
func (s *Server) handleSetMyPrefs(w http.ResponseWriter, r *http.Request) {
	p, ok := s.readPrefs(w, r)
	if !ok {
		return
	}
	if err := s.db.SetDefaultPrefs(r.Context(), callerOf(r.Context()).user.ID, p); err != nil {
		s.internal(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type seriesPrefsBody struct {
	SeriesID int64  `json:"series_id"`
	Title    string `json:"title"`
	prefsBody
}

type seasonPrefsBody struct {
	SeasonID    int64  `json:"season_id"`
	SeriesID    int64  `json:"series_id"`
	SeriesTitle string `json:"series_title"`
	Season      int    `json:"season"`
	Title       string `json:"title"`
	prefsBody
}

type libraryPrefsBody struct {
	LibraryID int64  `json:"library_id"`
	Name      string `json:"name"`
	prefsBody
}

type myPrefsBody struct {
	Defaults  prefsBody          `json:"defaults"`
	Libraries []libraryPrefsBody `json:"libraries"`
	Series    []seriesPrefsBody  `json:"series"`
	Seasons   []seasonPrefsBody  `json:"seasons"`
}

// handleMyPrefs is GET /auth/me/prefs: the defaults, and every visible
// library, series and season with a choice of its own.
func (s *Server) handleMyPrefs(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r.Context())
	all, err := s.db.AllPrefs(r.Context(), c.user.ID, c.access)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	out := myPrefsBody{Defaults: prefsJSON(all.Defaults), Libraries: []libraryPrefsBody{}, Series: []seriesPrefsBody{}, Seasons: []seasonPrefsBody{}}
	for _, p := range all.Libraries {
		out.Libraries = append(out.Libraries, libraryPrefsBody{LibraryID: p.LibraryID, Name: p.Name, prefsBody: prefsJSON(p.Prefs)})
	}
	for _, p := range all.Series {
		out.Series = append(out.Series, seriesPrefsBody{SeriesID: p.SeriesID, Title: p.Title, prefsBody: prefsJSON(p.Prefs)})
	}
	for _, p := range all.Seasons {
		out.Seasons = append(out.Seasons, seasonPrefsBody{SeasonID: p.SeasonID, SeriesID: p.SeriesID, SeriesTitle: p.SeriesTitle,
			Season: p.Season, Title: p.Title, prefsBody: prefsJSON(p.Prefs)})
	}
	writeJSON(w, http.StatusOK, out)
}
