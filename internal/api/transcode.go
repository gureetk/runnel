// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/model"
	"github.com/gureetk/runnel/internal/play"
)

// Transcodes runs the ffmpeg children of transcodes.
type Transcodes interface {
	// Start takes a slot and starts ffmpeg on the first rung of the ladder
	// that produces output (play.Transcoder).
	Start(ctx context.Context, src play.Source, t play.Target) (*play.Child, error)
	// TooLarge reports a target that is too large to be encoded in
	// software within a child's memory limit (docs/05-playback.md,
	// section 4.2).
	TooLarge(src play.Source, t play.Target) bool
	// Warm starts one as Start does, and holds up to limit bytes of its
	// output for the request that claims it.
	Warm(ctx context.Context, src play.Source, t play.Target, limit int) (*play.Warm, error)
	// StartInPlace is Start for a request that has just ended another
	// transcode to free its place: the machine is not judged (D76).
	// WarmInPlace is Warm for a token's warm-up that has just ended its
	// warm-up before.
	StartInPlace(ctx context.Context, src play.Source, t play.Target) (*play.Child, error)
	WarmInPlace(ctx context.Context, src play.Source, t play.Target, limit int) (*play.Warm, error)
	// Running is how many transcodes hold a place now, warm-ups too.
	Running() int
	// Full is why a transcode asked for now would find no place, or ""
	// (play.Full…).
	Full() string
	// Failures lists the rungs of the ladder that transcodes skip now,
	// and ClearFailures forgets them (docs/05-playback.md, section 4.3).
	Failures() []play.Tripped
	ClearFailures()
	// MaxRSS is the memory limit of one ffmpeg child, in bytes.
	MaxRSS() int64
	// Page starts a stream made for a page that needs no video encoder: it
	// takes no slot (docs/05-playback.md, section 13).
	Page(ctx context.Context, src play.Source, ps play.PageStream) (*play.Child, error)
}

// busyRetry is the Retry-After of a transcode refused for want of a
// place, but for one refused while a stream that has just started is
// judged, which may try again once it has been (D76).
const busyRetry = 5 * time.Second

// shortOfEnd is how far before the file's probed length the last Cluster
// of a stream that ended well may begin before the log says so. A whole
// file's last Cluster begins some seconds before its end.
const shortOfEnd = 10 * time.Second

// stallAfter is how long a stream's client takes no byte before the
// stream counts as stalled. A transcode request that finds every slot
// taken ends the stream stalled longest, once it is past this, and takes
// its slot (D63; docs/05-playback.md, section 4.4).
const stallAfter = 60 * time.Second

// transcodeStream is one transcode as it runs, and after, for the
// start-time log.
type transcodeStream struct {
	key     sessionKey // the user and the client's session, which may be empty
	id      string     // the session's id in GET /admin/sessions: the client's, or one of the server's
	child   *play.Child
	tokenID int64
	fileID  int64
	target  play.Target
	encoder string
	warmed  bool
	started time.Time
	// firstByteMS is the time from the request to its first byte sent;
	// -1 until then.
	firstByteMS atomic.Int64
	ended       atomic.Int64 // unix ms; 0 while it runs
	// waiting is when the write under way to the client began, by the
	// server's clock (unix ms), and 0 while none waits: a client that takes
	// no byte holds the write, so the stream has been stalled since then.
	waiting atomic.Int64
	// conn is the client's connection, nil when it is not known.
	conn *net.TCPConn
	// abort ends the request's write in progress, so that a stream that is
	// stopped ends at once also for a client that reads slowly or not at
	// all, which would hold the write until it read on. It resets the
	// connection (resetter).
	abort func()

	// mu keeps abort from a connection that its request has left: once
	// the handler is done with the response, the connection may carry
	// the client's next request.
	mu       sync.Mutex
	finished bool
	end      play.End // why it ended, once it has
	// taken is set by the request that ends this stream to have its slot.
	// A slot is taken over once. transcodeStreams.mu guards it.
	taken bool
	// order is its request's (startingStream).
	order int64
	// page is set for a stream that a page asked for, video.mp4 or
	// audio.mp4, and copy for one of those with no video encoder, which
	// holds no slot and is no transcode.
	page *pageKey
	copy bool

	// tried are the rungs of the ladder that failed for this stream, and for
	// those before it in its playback, and telling is what the playback log
	// was told of that (playfail.go). add sets both.
	tried   []db.TriedRung
	telling *telling
}

// pageKey names the streams of a page that replace one another: a token has
// at most one video and one audio stream for a session, and a new request
// ends the one before it (docs/04-api.md, section 7.9).
type pageKey struct {
	session string
	audio   bool
}

// maxPageStreams is the most streams of pages that one token has at once:
// four playbacks' video and audio. One more ends the oldest, so that a
// client that makes up a session for every request cannot hold any number
// of ffmpeg. A proposal.
const maxPageStreams = 8

// startingStream is a transcode request whose stream is not listed yet:
// it is waiting for ffmpeg's first output, or about to ask for it. It is
// kept from the request's arrival, so that the same device's next request
// finds it, ends it and takes its slot, as it does a stream that runs
// (D63).
type startingStream struct {
	userID  int64
	tokenID int64
	fileID  int64
	// order counts the requests as they arrive: a request ends only those
	// that came before it.
	order int64
	// cancel ends the context the start runs under.
	cancel context.CancelFunc
	// done is closed once the request has given up its start, and its slot.
	done chan struct{}
	once sync.Once
	// taken is set by the request that ends this one, and held by its own
	// handler, before done is closed: whether it held a slot.
	// transcodeStreams.mu guards taken.
	taken bool
	held  bool
	// page and copy are as transcodeStream's.
	page *pageKey
	copy bool
}

// transcodeStreams are the transcodes that run, and the last one of each
// session, kept while its session is (sessionIdle), so that the session's
// first timed report can log the server's side of its start.
type transcodeStreams struct {
	mu       sync.Mutex
	running  map[*transcodeStream]bool
	starting map[*startingStream]bool
	order    int64 // of the last request
	last     map[sessionKey]*transcodeStream
	made     int64 // ids made for streams that have no session of their own
}

// begin lists a token's request whose stream has yet to start, and gives
// the context to start it under, which ends with parent or when a later
// request of the token ends this one. The request calls end when it is
// over, whatever became of it.
func (ss *transcodeStreams) begin(parent context.Context, userID, tokenID, fileID int64, page *pageKey, copy bool) (*startingStream, context.Context) {
	ctx, cancel := context.WithCancel(parent)
	p := &startingStream{userID: userID, tokenID: tokenID, fileID: fileID, cancel: cancel, done: make(chan struct{}), page: page, copy: copy}
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if ss.starting == nil {
		ss.starting = map[*startingStream]bool{}
	}
	ss.order++
	p.order = ss.order
	ss.starting[p] = true
	return p, ctx
}

// end takes a request off the list of those starting. Its slot, if it had
// one, is free by now, or its stream is listed.
func (ss *transcodeStreams) end(p *startingStream) {
	p.once.Do(func() {
		ss.mu.Lock()
		delete(ss.starting, p)
		ss.mu.Unlock()
		p.cancel()
		close(p.done)
	})
}

// add lists the stream that p's start became, and reports whether it did:
// it does not when a later request has ended p meanwhile.
func (ss *transcodeStreams) add(st *transcodeStream, p *startingStream, now int64) bool {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if p.taken {
		return false
	}
	delete(ss.starting, p)
	st.order, st.page, st.copy = p.order, p.page, p.copy
	st.tried, st.telling = triedRungs(st.child.Fell), &telling{}
	for k, v := range ss.last {
		if e := v.ended.Load(); e != 0 && now-e > sessionIdle {
			delete(ss.last, k)
		}
	}
	ss.running[st] = true
	st.id = st.key.id
	if st.id == "" {
		ss.made++
		st.id = "s_" + strconv.FormatInt(ss.made, 10)
	} else if !st.copy {
		// A seek or another track is a stream more of the same playback,
		// which has one row in the playback log, whichever of them fell.
		if before := ss.last[st.key]; before != nil && before.fileID == st.fileID {
			st.tried, st.telling = addRungs(before.tried, st.tried), before.telling
		}
		ss.last[st.key] = st
	}
	return true
}

// list copies the transcodes that run. One that was stopped is left out,
// though its request may not have ended yet.
func (ss *transcodeStreams) list() []*transcodeStream {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	out := make([]*transcodeStream, 0, len(ss.running))
	for st := range ss.running {
		if !st.child.Stopped() {
			out = append(out, st)
		}
	}
	return out
}

// takePage takes the streams of a token's pages that a new request of
// theirs, of order, ends: those of the same session and kind, and the
// oldest beyond maxPageStreams with the new one.
func (ss *transcodeStreams) takePage(tokenID int64, key pageKey, order int64) (running []*transcodeStream, starting []*startingStream) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	type other struct {
		order int64
		take  func()
	}
	var others []other
	for st := range ss.running {
		if st.tokenID != tokenID || st.page == nil || st.order >= order || st.taken {
			continue
		}
		take := func() { st.taken = true; running = append(running, st) }
		if *st.page == key {
			take()
		} else {
			others = append(others, other{st.order, take})
		}
	}
	for p := range ss.starting {
		if p.tokenID != tokenID || p.page == nil || p.order >= order || p.taken {
			continue
		}
		take := func() { p.taken = true; starting = append(starting, p) }
		if *p.page == key {
			take()
		} else {
			others = append(others, other{p.order, take})
		}
	}
	if over := len(others) - (maxPageStreams - 1); over > 0 {
		slices.SortFunc(others, func(a, b other) int { return cmp.Compare(a.order, b.order) })
		for _, o := range others[:over] {
			o.take()
		}
	}
	return running, starting
}

// takeToken takes a token's transcodes that came before the request of
// order, and that no request has taken yet: those that run, the ones being
// stopped among them, since one whose client has just closed it holds its
// place until its ffmpeg has exited, and those that are still starting.
func (ss *transcodeStreams) takeToken(tokenID, order int64) (running []*transcodeStream, starting []*startingStream) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	for st := range ss.running {
		if st.tokenID == tokenID && st.order < order && !st.taken && !st.copy {
			st.taken = true
			running = append(running, st)
		}
	}
	for p := range ss.starting {
		if p.tokenID == tokenID && p.order < order && !p.taken && !p.copy {
			p.taken = true
			starting = append(starting, p)
		}
	}
	return running, starting
}

// takeStalled takes the stream whose client has taken no byte for longest,
// when that is atLeast or more and no request has taken it yet, and says
// for how long it has stalled. It is nil when there is none.
func (ss *transcodeStreams) takeStalled(now int64, atLeast time.Duration) (*transcodeStream, int64) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	var stalled *transcodeStream
	var longest int64
	for st := range ss.running {
		if st.taken || st.child.Stopped() || st.child.Slotless() {
			continue
		}
		if d := st.stalledFor(now); d >= atLeast.Milliseconds() && d > longest {
			stalled, longest = st, d
		}
	}
	if stalled != nil {
		stalled.taken = true
	}
	return stalled, longest
}

// stop ends a stream for a reason: its ffmpeg, its slot, and its
// request's write in progress. The client sees its connection reset.
func (st *transcodeStream) stop(why play.End) {
	st.child.StopFor(why)
	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.finished && st.abort != nil {
		st.abort()
	}
}

// finish records why the stream ended, before its handler ends the
// response. stop leaves the connection alone from then on.
func (st *transcodeStream) finish(why play.End) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.finished, st.end = true, why
}

// stalledFor is how long the stream's client has taken no byte, in
// milliseconds at now: 0 while it reads, or while the stream waits on
// ffmpeg.
func (st *transcodeStream) stalledFor(now int64) int64 {
	if w := st.waiting.Load(); w != 0 && now > w {
		return now - w
	}
	return 0
}

// stallWriter marks the stream as waiting on its client from the start of
// each write; the flush that follows the write clears it.
type stallWriter struct {
	w   io.Writer
	st  *transcodeStream
	now func() time.Time
}

func (sw stallWriter) Write(p []byte) (int, error) {
	sw.st.waiting.Store(sw.now().UnixMilli())
	return sw.w.Write(p)
}

// endedFor is why the stream ended, or "" while it runs.
func (st *transcodeStream) endedFor() play.End {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.end
}

func (ss *transcodeStreams) drop(st *transcodeStream, now int64) {
	st.ended.Store(now)
	ss.mu.Lock()
	delete(ss.running, st)
	ss.mu.Unlock()
}

// of is the last stream of a session, or nil.
func (ss *transcodeStreams) of(key sessionKey) *transcodeStream {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	return ss.last[key]
}

// transcodeTarget reads a transcode's parameters (docs/04-api.md, section
// 7.3) and gives them their defaults. A message means a bad parameter.
func transcodeTarget(q url.Values, video play.Source, audio map[int]bool) (play.Target, string) {
	t := play.Target{Audio: play.AllAudio, Subs: true, Fonts: true}
	switch t.V = q.Get("v"); {
	case t.V == "":
		return t, "v is needed: hevc, h264, vp9 or av1"
	case !slices.Contains(play.Codecs, t.V):
		return t, "v is hevc, h264, vp9 or av1"
	}
	switch q.Get("depth") {
	case "":
		t.Depth = 8
		if play.TenBit(t.V) && video.Depth >= 10 {
			t.Depth = 10
		}
	case "8":
		t.Depth = 8
	case "10":
		t.Depth = 10
	default:
		return t, "depth is 8 or 10"
	}
	if v := q.Get("max_h"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 2 || n > 8640 {
			return t, "max_h is a height from 2 to 8640"
		}
		t.MaxH = n &^ 1 // the encoders take an even height
	}
	if v := q.Get("start_ms"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			return t, "start_ms is a number of milliseconds, not negative"
		}
		t.StartMS = n
	}
	switch q.Get("seek") {
	case "", "key":
	case "exact":
		t.Exact = true
	default:
		return t, "seek is key or exact"
	}
	switch v := q.Get("audio"); v {
	case "", "all":
	case "none":
		t.Audio = play.NoAudio
	default:
		n, err := strconv.Atoi(v)
		carried, there := audio[n]
		if err != nil || !there {
			return t, "audio is all, none, or the index of one of the file's audio streams"
		}
		if !carried {
			return t, "a transcode cannot carry that audio track: its in_transcode is false"
		}
		t.Audio = n
	}
	switch q.Get("subs") {
	case "", "all":
	case "none":
		t.Subs = false
	default:
		return t, "subs is all or none"
	}
	switch fonts, present, ok := flag(q, "fonts"); {
	case !ok:
		return t, "fonts is true or false"
	case present:
		t.Fonts = fonts
	}
	if len(q.Get("session")) > 64 {
		return t, "session is at most 64 characters"
	}
	return t, ""
}

// unsupported answers 409 for a target this server cannot encode, with
// what it can (docs/04-api.md, section 7.3).
func (s *Server) unsupported(w http.ResponseWriter, message string) {
	s.unsupportedAbove(w, message, 0)
}

// unsupportedAbove is unsupported for a codec that the server encodes, and
// not at this size: maxH, when not 0, is the max_h to ask with instead.
func (s *Server) unsupportedAbove(w http.ResponseWriter, message string, maxH int) {
	s.unsupportedFor(w, message, maxH, "")
}

// unmappedDolbyVision is the reason of an unsupported for a file that no
// other codec, depth or size would change (docs/04-api.md, section 7.3).
const unmappedDolbyVision = "dolby_vision"

// unsupportedFor is unsupported with a reason, when not "".
func (s *Server) unsupportedFor(w http.ResponseWriter, message string, maxH int, reason string) {
	video, depth10 := s.lastEncoders().Video()
	var b struct {
		errorBody
		Supported struct {
			Video   []string `json:"video"`
			Depth10 []string `json:"depth10"`
		} `json:"supported"`
		MaxH   int    `json:"max_h,omitempty"`
		Reason string `json:"reason,omitempty"`
	}
	b.Error.Code, b.Error.Message = "unsupported", message
	b.Supported.Video, b.Supported.Depth10 = video, depth10
	b.MaxH, b.Reason = maxH, reason
	writeJSON(w, http.StatusConflict, b)
}

// handleTranscode is GET /files/{id}/transcode.mkv: the file with its
// video encoded again and everything else copied, as ffmpeg writes it
// (docs/04-api.md, section 7.3; docs/05-playback.md, section 4). It has no
// write deadline, and ffmpeg is killed the moment the client goes. The
// body ends cleanly only at the file's end; a stream that ends for any
// other reason resets its connection, so that the client sees an error.
//
// Like a raw request, it holds the playback gate from its arrival until
// firstByteHold after its first byte.
func (s *Server) handleTranscode(w http.ResponseWriter, r *http.Request) {
	s.serveTranscode(w, r, false)
}

// serveTranscode is handleTranscode, and with page GET /files/{id}/video.mp4
// for a codec to re-encode to: the video alone, as fragmented MP4
// (docs/04-api.md, section 7.9).
func (s *Server) serveTranscode(w http.ResponseWriter, r *http.Request, page bool) {
	if r.Method == http.MethodHead {
		s.headTranscode(w, r, page)
		return
	}
	arrived := time.Now()
	release := s.gate.Hold()
	var sending bool
	defer func() {
		if !sending {
			release()
		}
	}()

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, r, http.StatusNotFound, "not_found", "no such file")
		return
	}
	c := callerOf(r.Context())
	// Listed as starting from here, so that the device's next request finds
	// this one before its stream does.
	q := r.URL.Query()
	var key *pageKey
	if page {
		key = &pageKey{session: q.Get("session")}
	}
	pending, ctx := s.streams.begin(r.Context(), c.user.ID, c.tokenID, id, key, false)
	defer s.streams.end(pending)
	src, t, ok := s.transcodeRequest(w, r, id, q, page)
	if !ok {
		s.handOver(c.tokenID, id)
		return
	}
	// A page's new video stream ends its session's one before, and takes
	// its slot.
	inPlace := page && s.endPageStreams(c.tokenID, *key, pending.order)
	// A later request of the device has ended this one while it started.
	replaced := func() bool { return ctx.Err() != nil && r.Context().Err() == nil }

	// The token's warm-up, when the ticket matches; otherwise one of the
	// same file is of no more use.
	var child *play.Child
	warmed := false
	if tk := q.Get("ticket"); tk != "" {
		if wu := s.claim(c.tokenID, tk, id, src.Fingerprint, t); wu != nil {
			child, warmed = wu.Claim(), true
		}
	}
	handed := s.handOver(c.tokenID, id)
	if child == nil {
		if inPlace {
			child, err = s.transcodes.StartInPlace(ctx, src, t)
		} else {
			child, err = s.transcodes.Start(ctx, src, t)
		}
		// A device's new request, a seek or a change of track, comes
		// before its own stream, which it is leaving and which may not have
		// noticed yet, or may not have started yet; a playback comes before
		// a warm-up; and someone who waits comes before a stream whose
		// client has taken nothing for a minute (D63). A stream that is
		// being read is never ended for another's sake. What is ended, the
		// request takes the place of, unjudged: it does what the one ended
		// would have done. A warm-up or a stalled stream is ended only when
		// it holds what was lacking, a place, memory or its share of the
		// processors, and never for a stream that is behind or one that is
		// starting (D76). The device's own warm-up of the file, put aside
		// above, counts as its own stream: the request does what claiming it
		// would have done.
		if errors.Is(err, play.ErrNoSlot) && !replaced() {
			if ended := s.stopStreamsOf(c.tokenID, pending.order); ended || handed {
				child, err = s.transcodes.StartInPlace(ctx, src, t)
			}
		}
		if freedByEnding(err) && !replaced() && s.dropTranscodeWarmups() {
			child, err = s.transcodes.StartInPlace(ctx, src, t)
		}
		if freedByEnding(err) && !replaced() && s.evictStalled() {
			child, err = s.transcodes.StartInPlace(ctx, src, t)
		}
	}
	// What a request that ends this one is told: whether its slot is free
	// because this one had it.
	held := child != nil || !errors.Is(err, play.ErrNoSlot) && !errors.Is(err, play.ErrUnsupported)
	// gaveUp frees the slot and lets go whoever ended this request.
	gaveUp := func() {
		if child != nil {
			child.Stop()
		}
		pending.held = held
		s.streams.end(pending)
	}
	if replaced() {
		gaveUp()
		s.busy(w, r, &play.BusyError{Reason: play.FullSlots})
		return
	}
	if err != nil {
		gaveUp()
	}
	if s.startFailed(w, r, id, t, src.Path, err) {
		s.logNoStart(r, id, "transcode", err)
		return
	}
	st := &transcodeStream{key: sessionKey{user: c.user.ID, id: q.Get("session")}, child: child, tokenID: c.tokenID, fileID: id,
		target: t, encoder: child.Encoder, warmed: warmed, started: arrived}
	header := func(h http.Header) {
		h.Set("Content-Type", "video/x-matroska")
		if page {
			pageHeader(h, "video/mp4", child, encodedCodecs(t, src))
		}
		h.Set("X-Runnel-Encoder", child.Encoder)
		h.Set("X-Runnel-Warmed", strconv.FormatBool(warmed))
	}
	if !s.relayStream(w, r, st, pending, src, header, func() {
		sending = true
		time.AfterFunc(s.firstByteHold, release)
	}) {
		// Ended between its start and here.
		gaveUp()
		s.busy(w, r, &play.BusyError{Reason: play.FullSlots})
	}
}

// relayStream sends a stream that has started to its client, under the
// headers header sets, and ends the response: cleanly at the file's end,
// and otherwise with its connection reset. It calls sending with the first
// byte. It reports false, with nothing sent, for a stream that a later
// request of its token ended before it was listed.
func (s *Server) relayStream(w http.ResponseWriter, r *http.Request, st *transcodeStream, pending *startingStream,
	src play.Source, header func(http.Header), sending func()) bool {
	child := st.child
	rc := http.NewResponseController(w)
	conn := connOf(r)
	reset := resetter(conn)
	abort := reset
	if abort == nil {
		abort = func() { _ = rc.SetWriteDeadline(time.Now()) }
	}
	st.conn, st.abort = conn, abort
	st.firstByteMS.Store(-1)
	if !s.streams.add(st, pending, s.now().UnixMilli()) {
		return false
	}
	// Last of all, when its slot is free. Nothing waits for it: the stream's
	// last chunk goes out when the handler returns.
	var err error
	defer func() { s.logEnd(r, st, err) }()
	defer child.Stop()
	// The client's going ends the stream at once, wherever it is.
	stopWhenGone := context.AfterFunc(r.Context(), func() { child.StopFor(play.EndClient) })
	defer stopWhenGone()

	// Listed until its slot is free, so that the device's next request
	// can always find what holds it.
	defer func() {
		child.Stop()
		s.streams.drop(st, s.now().UnixMilli())
	}()

	_ = rc.SetWriteDeadline(time.Time{})
	// A client that no longer acknowledges what it is sent is taken for
	// gone, and one that is paused and answers is not (watchPeer).
	if conn != nil {
		defer watchPeer(conn, peerTimeout, peerEvery)()
	}
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	header(h)
	w.WriteHeader(http.StatusOK)
	first := true
	err = child.Relay(stallWriter{w, st, s.now}, func() error {
		if err := rc.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
		st.waiting.Store(0)
		if first {
			first = false
			st.firstByteMS.Store(time.Since(st.started).Milliseconds())
			sending()
		}
		return nil
	})
	why := play.EndOf(err)
	st.finish(why)
	if st.warmed {
		// The warm-up's buffer was megabytes: give them back
		// (docs/02-architecture.md, section 8).
		defer db.FreeMemory()
	}
	if why == play.EndEOF {
		// ffmpeg ends well also where a file breaks off before its end, so
		// a stream that stopped far short of the file's length is said.
		if at, ok := child.Reached(); ok && src.DurationMS-at > shortOfEnd.Milliseconds() {
			s.log.Warn("a transcode ended well short of the file's length; the file may be cut off or damaged",
				"file", st.fileID, "reached_ms", at, "duration_ms", src.DurationMS)
		}
		// net/http ends the body with its last chunk.
		s.log.Debug("a transcode reached the file's end", "file", st.fileID, "encoder", child.Encoder, "warmed", st.warmed)
		return true
	}
	level := slog.LevelInfo
	switch why {
	case play.EndFailed, play.EndMemory:
		level = slog.LevelWarn
	case play.EndClient:
		level = slog.LevelDebug
	case play.EndReplaced:
		if st.copy {
			// A page's seek or change of track.
			level = slog.LevelDebug
		}
	}
	s.log.Log(r.Context(), level, "a transcode ended before the file's end; its connection is reset", "file", st.fileID,
		"encoder", child.Encoder, "end", why, "err", err)
	if reset == nil {
		// No connection to reset: net/http ends it without the body's
		// end, which some clients read as the end all the same.
		panic(http.ErrAbortHandler)
	}
	reset()
	return true
}

// headTranscode answers a HEAD of a transcode's address: with the errors a
// GET would give for the address and the file, and otherwise the headers
// that are known without ffmpeg. Nothing is started, no slot is taken and
// a warm-up is left held. net/http discards what is written to a HEAD's
// response, so a transcode for one would encode the whole file for no one.
func (s *Server) headTranscode(w http.ResponseWriter, r *http.Request, page bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, r, http.StatusNotFound, "not_found", "no such file")
		return
	}
	if _, _, ok := s.transcodeRequest(w, r, id, r.URL.Query(), page); !ok {
		return
	}
	media := "video/x-matroska"
	if page {
		media = "video/mp4"
	}
	w.Header().Set("Content-Type", media)
	w.Header().Set("Cache-Control", "no-store")
}

// connKey keeps a request's connection in its context.
type connKey struct{}

// ConnContext is for the http.Server's ConnContext. It keeps each
// connection with its requests, so that a transcode that ends before the
// file's end can reset its connection (docs/04-api.md, section 7.3).
func ConnContext(ctx context.Context, c net.Conn) context.Context {
	return context.WithValue(ctx, connKey{}, c)
}

// connOf is a request's TCP connection, or nil when it is not known or not
// TCP.
func connOf(r *http.Request) *net.TCPConn {
	tc, _ := r.Context().Value(connKey{}).(*net.TCPConn)
	return tc
}

// resetter is how a transcode's response is cut so that its client sees
// an error, not the end of the body (docs/04-api.md, section 7.3): its TCP
// connection is reset, from any goroutine, also while a write to a client
// that reads slowly is under way. Neither a chunked body without its last
// chunk nor an orderly close will do: ffmpeg's HTTP client, which players
// use, read both as the end in a development sandbox, and a body that ends
// with its connection, as HTTP/1.0's does, has no other way to say it.
// A write's deadline cannot cut a write under way for it: net/http closes
// a connection whose write failed, in order, before the handler can reset
// it. nil for a connection that is not known.
func resetter(tc *net.TCPConn) func() {
	if tc == nil {
		return nil
	}
	return func() {
		_ = tc.SetLinger(0) // a reset, not an orderly close
		_ = tc.Close()
	}
}

// EndStreams ends every transcode's stream at once, for the server's
// shutdown, as an admin's stop does: its ffmpeg, its slot, and its
// connection, which is reset also where a write to a client that reads
// slowly is under way (docs/05-playback.md, section 5).
func (s *Server) EndStreams() {
	for _, st := range s.streams.list() {
		st.stop(play.EndShutdown)
	}
}

// freedByEnding reports whether err is a refusal for something that a
// warm-up or a stalled stream holds, and that ending it gives back: a
// place, memory, or the share of the processors it keeps (D76).
func freedByEnding(err error) bool {
	var b *play.BusyError
	if !errors.As(err, &b) {
		return false
	}
	switch b.Reason {
	case play.FullSlots, play.FullMemory, play.FullCPU:
		return true
	}
	return false
}

// stopStreamsOf ends a token's transcodes that came before the request of
// order, and reports whether there was one that held a slot. Their slots
// are free when it returns. One that is already being stopped counts, and
// is waited for: a client that closes its stream and asks again at once
// takes its place as one that asks first does. One that another request of
// the token has taken does not count.
func (s *Server) stopStreamsOf(tokenID, order int64) bool {
	running, starting := s.streams.takeToken(tokenID, order)
	for _, p := range starting {
		p.cancel()
	}
	stopped := false
	for _, st := range running {
		st.stop(play.EndReplaced)
		stopped = stopped || !st.child.Slotless()
	}
	for _, p := range starting {
		<-p.done
		stopped = stopped || p.held
	}
	return stopped
}

// evictStalled ends the stream whose client has taken no byte for longest,
// when that is stallAfter or more, and reports whether it ended one. Its
// slot is free when it returns. The stream ends with an error, so that its
// player asks again when it is wanted (D63).
func (s *Server) evictStalled() bool {
	stalled, longest := s.streams.takeStalled(s.now().UnixMilli(), stallAfter)
	if stalled == nil {
		return false
	}
	s.log.Info("a stalled transcode gave its slot to another request", "session", stalled.id, "file", stalled.fileID,
		"stalled_s", longest/1000)
	stalled.stop(play.EndEvicted)
	return true
}

// holders are the streams that hold a slot: one whose ffmpeg failed or
// was killed holds none, though its request has not ended.
func (ss *transcodeStreams) holders() []*transcodeStream {
	return slices.DeleteFunc(ss.list(), func(st *transcodeStream) bool { return st.child.Slotless() })
}

// holderBody is who holds a transcode slot, in the body of 503 busy: the
// person and the device, never what plays (docs/04-api.md, section 7.3).
type holderBody struct {
	User      *string `json:"user"`
	Device    *string `json:"device"`
	StalledMS int64   `json:"stalled_ms"`
}

// busy answers 503 busy for a transcode that found no place, with why and
// who holds the places, so that a client can say who is watching where
// (docs/04-api.md, section 7.3).
func (s *Server) busy(w http.ResponseWriter, r *http.Request, why *play.BusyError) {
	now := s.now().UnixMilli()
	streams := s.streams.holders()
	slices.SortFunc(streams, func(a, b *transcodeStream) int { return a.started.Compare(b.started) })
	holders := make([]holderBody, 0, len(streams))
	for _, st := range streams {
		h := holderBody{StalledMS: st.stalledFor(now)}
		who, err := s.db.WhoOf(r.Context(), st.tokenID)
		if err != nil {
			// The answer is still busy: the holder is not known.
			s.log.Warn("who holds a transcode slot could not be read", "err", err)
		}
		if who.User != "" {
			h.User = &who.User
		}
		if who.Device != "" {
			h.Device = &who.Device
		}
		holders = append(holders, h)
	}
	var b struct {
		errorBody
		Reason  string       `json:"reason"`
		Holders []holderBody `json:"holders"`
	}
	b.Error.Code, b.Error.Message = "busy", why.Error()
	b.Reason, b.Holders = why.Reason, holders
	retry := busyRetry
	if why.Reason == play.FullStarting && why.RetryAfter > 0 {
		retry = why.RetryAfter
	}
	w.Header().Set("Retry-After", strconv.FormatInt(int64((retry+time.Second-1)/time.Second), 10))
	writeJSON(w, http.StatusServiceUnavailable, b)
	if why.Reason != play.FullSlots && why.Reason != play.FullWarmup {
		s.log.Info("a transcode was refused: the machine is full", "reason", why.Reason, "running", len(streams),
			"retry_after", retry)
	}
}

// withoutPath is what ffmpeg said with the file's name in place of its
// path: paths are for admins (docs/04-api.md, section 5), and whoever plays
// reads this. The log keeps the whole.
func withoutPath(message, path string) string {
	if path == "" {
		return message
	}
	return strings.ReplaceAll(message, path, filepath.Base(path))
}

// playable is a file as its streams are made from it.
type playable struct {
	src    play.Source
	detail db.FileDetail
	// audio is, for each audio stream's index, whether a transcode
	// carries it.
	audio               map[int]bool
	available, hasVideo bool
	dolbyVision         *model.DolbyVision // the video's, or nil
}

// playSource reads a file to make a stream from. It answers the request
// itself, and returns false, when there is no such file to play.
func (s *Server) playSource(w http.ResponseWriter, r *http.Request, id int64) (playable, bool) {
	acc := callerOf(r.Context()).access
	f, err := s.db.RawFileOf(r.Context(), id, acc)
	switch {
	case errors.Is(err, db.ErrNotFound) || errors.Is(err, db.ErrOutsideRoot):
		s.fail(w, r, http.StatusNotFound, "not_found", "no such file")
		return playable{}, false
	case err != nil:
		s.internal(w, r, err)
		return playable{}, false
	}
	d, err := s.db.FileDetailOf(r.Context(), id, acc)
	switch {
	case errors.Is(err, db.ErrNotFound):
		s.fail(w, r, http.StatusNotFound, "not_found", "no such file, or it is not offered for playback")
		return playable{}, false
	case err != nil:
		s.internal(w, r, err)
		return playable{}, false
	}
	p := playable{src: play.Source{Path: f.Path, DurationMS: d.DurationMS, Fingerprint: d.Fingerprint, Container: d.Container},
		detail: d, audio: map[int]bool{}, available: f.Available}
	src := &p.src
	for _, st := range d.Streams {
		switch {
		case st.Kind == "video" && !p.hasVideo:
			// The probe's first video stream, which is never a cover's
			// picture, with what the command does to it: its turn and its
			// deinterlacing (docs/05-playback.md, section 4.1).
			p.hasVideo, p.dolbyVision = true, st.DolbyVision
			src.Video, src.Codec, src.Profile, src.Depth = st.Index, st.Codec, st.Profile, st.BitDepth
			src.Width, src.Height, src.Rotation, src.Interlaced = st.Width, st.Height, st.Rotation, st.FieldOrder != ""
		case st.Kind == "audio":
			p.audio[st.Index] = play.AudioInTranscode(st.Codec, d.Container)
			src.Audio = append(src.Audio, play.Sound{Index: st.Index, Codec: st.Codec, Channels: st.Channels})
		case st.Kind == "subtitle":
			src.Subs = append(src.Subs, play.Sub{Index: st.Index, Codec: st.Codec})
		}
	}
	return p, true
}

// transcodeRequest finds a transcode's file and reads its parameters, for
// GET /files/{id}/transcode.mkv and, with page, video.mp4 and a warm-up's
// prepare. It answers the request itself, and returns false, when the
// transcode cannot be.
func (s *Server) transcodeRequest(w http.ResponseWriter, r *http.Request, id int64, q url.Values, page bool) (play.Source, play.Target, bool) {
	p, ok := s.playSource(w, r, id)
	if !ok {
		return play.Source{}, play.Target{}, false
	}
	src := p.src
	t, bad := transcodeTarget(q, src, p.audio)
	if page {
		// The video alone: sound is a stream of its own, and subtitles
		// and fonts are files (docs/04-api.md, section 7.9).
		t.MP4, t.Audio, t.Subs, t.Fonts = true, play.NoAudio, false, false
	}
	switch hw, sw := s.lastEncoders().Can(t.V, t.Depth); {
	case bad != "":
		s.fail(w, r, http.StatusBadRequest, "bad_request", bad)
	case src.DurationMS > 0 && t.StartMS >= src.DurationMS:
		// ffmpeg would send the last group of pictures over, or, with
		// seek=exact, sound with no picture.
		s.fail(w, r, http.StatusBadRequest, "bad_request", "start_ms is not before the file's end")
	case !p.hasVideo:
		s.unsupported(w, "the file has no video to encode")
	case p.dolbyVision.Unmapped():
		// What ffmpeg decodes is not a picture to re-encode: every client
		// would show it in wrong colours (D117).
		s.unsupportedFor(w, fmt.Sprintf("this is Dolby Vision profile %d without a compatible base layer: the server cannot map its colours, so it is not re-encoded",
			p.dolbyVision.Profile), 0, unmappedDolbyVision)
	case s.transcodes == nil || !hw && !sw:
		s.unsupported(w, "this server cannot encode "+t.V+" at "+strconv.Itoa(t.Depth)+" bits")
	case !hw && s.transcodes.TooLarge(src, t):
		s.unsupportedAbove(w, "this server encodes "+t.V+" in software up to 1080p only: ask for max_h=1080, or raise RUNNEL_FFMPEG_MAX_RSS_MB to 2048", 1080)
	case !p.available:
		s.fail(w, r, http.StatusServiceUnavailable, "unavailable", "the file is missing or its disk is away")
	default:
		return src, t, true
	}
	return play.Source{}, play.Target{}, false
}

// startFailed answers a transcode, or a warm-up, that could not start, and
// reports whether there was such an error.
func (s *Server) startFailed(w http.ResponseWriter, r *http.Request, id int64, t play.Target, path string, err error) bool {
	var failed *play.FailedError
	var input *play.InputError
	switch {
	case err == nil:
		return false
	case errors.Is(err, play.ErrNoSlot):
		why := &play.BusyError{Reason: play.FullSlots}
		errors.As(err, &why)
		s.busy(w, r, why)
	case errors.Is(err, play.ErrUnsupported):
		s.unsupported(w, "this server cannot encode "+t.V+" at "+strconv.Itoa(t.Depth)+" bits")
	case errors.Is(err, play.ErrClosed):
		s.fail(w, r, http.StatusServiceUnavailable, "unavailable", "the server is stopping")
	case errors.As(err, &input) && input.Missing:
		// As a direct play's (docs/04-api.md, section 7.2): the next scan
		// marks it missing.
		s.fail(w, r, http.StatusServiceUnavailable, "unavailable", "the file cannot be opened")
	case errors.As(err, &input):
		s.log.Warn("a transcode could not open its file", "file", id, "err", input.Message)
		s.fail(w, r, http.StatusInternalServerError, "encode_failed", withoutPath(input.Message, path))
	case errors.As(err, &failed):
		s.log.Warn("a transcode could not start", "file", id, "v", t.V, "depth", t.Depth, "err", failed.Message)
		s.fail(w, r, http.StatusInternalServerError, "encode_failed", withoutPath(failed.Message, path))
	case r.Context().Err() != nil:
		// The client went before the first output.
	default:
		s.internal(w, r, err)
	}
	return true
}

// stopDisallowedStreams stops any running or starting transcodes, stream copies
// and warm-ups belonging to userID for files in libraries they can no longer see
// (docs/04-api.md, section 8.6; D99).
func (s *Server) stopDisallowedStreams(ctx context.Context, userID int64) {
	acc, err := s.db.UserAccess(ctx, userID)
	if err != nil || acc.All() {
		return
	}
	cache := map[int64]bool{}
	allowed := func(fileID int64) bool {
		if ok, seen := cache[fileID]; seen {
			return ok
		}
		libID, err := s.db.FileLibrary(ctx, fileID)
		ok := err == nil && acc.Allows(libID)
		cache[fileID] = ok
		return ok
	}

	// 1. Stop disallowed warm-ups first so no starting request can claim them.
	type warmEntry struct {
		tokenID int64
		w       *warmup
	}
	s.warm.mu.Lock()
	var warmCand []warmEntry
	for tok, w := range s.warm.by {
		if w.user == userID {
			warmCand = append(warmCand, warmEntry{tok, w})
		}
	}
	s.warm.mu.Unlock()
	var dropWarm []*warmup
	for _, e := range warmCand {
		if !allowed(e.w.file) {
			s.warm.mu.Lock()
			if s.warm.by[e.tokenID] == e.w {
				delete(s.warm.by, e.tokenID)
				dropWarm = append(dropWarm, e.w)
			}
			s.warm.mu.Unlock()
		}
	}
	for _, w := range dropWarm {
		w.stop()
	}

	// 2. Cancel disallowed starting streams and wait for them to give up.
	s.streams.mu.Lock()
	var startCand []*startingStream
	for p := range s.streams.starting {
		if p.userID == userID {
			startCand = append(startCand, p)
		}
	}
	s.streams.mu.Unlock()
	var stopStart []*startingStream
	for _, p := range startCand {
		if !allowed(p.fileID) {
			s.streams.mu.Lock()
			if s.streams.starting[p] && !p.taken {
				p.taken = true
				stopStart = append(stopStart, p)
			}
			s.streams.mu.Unlock()
		}
	}
	for _, p := range stopStart {
		p.cancel()
	}
	for _, p := range stopStart {
		<-p.done
	}

	// 3. Stop disallowed running streams (transcodes and page stream copies).
	// Snapshotted after step 2 so anything that raced into running is caught too.
	s.streams.mu.Lock()
	var runCand []*transcodeStream
	for st := range s.streams.running {
		if st.key.user == userID {
			runCand = append(runCand, st)
		}
	}
	s.streams.mu.Unlock()
	for _, st := range runCand {
		if !allowed(st.fileID) {
			st.stop(play.EndStopped)
		}
	}
}
