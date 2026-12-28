// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/play"
)

// Gate is the playback gate. A request that starts a playback holds it,
// and the background queue takes no new work while it is held
// (docs/02-architecture.md, section 5).
type Gate interface {
	Hold() (release func())
	// Open reports whether no playback is starting.
	Open() bool
}

type noGate struct{}

func (noGate) Hold() func() { return func() {} }
func (noGate) Open() bool   { return true }

const (
	// firstByteHold is how long after a response's first byte its
	// playback still counts as starting.
	firstByteHold = 10 * time.Second
	// prepareHold is how long a prepare holds the gate at most: its file's
	// playback, or the token's next prepare, lets it go sooner. Someone
	// who browses prepares each item that takes the focus, and holds the
	// gate no longer than that after the last (docs/02-architecture.md,
	// section 5).
	prepareHold = 5 * time.Second
	// warmLife is how long a transcode's warm-up waits for the request
	// that brings its ticket: as long as the ticket lasts
	// (docs/04-api.md, section 7.5). A direct play's lasts prepareHold.
	warmLife = ticketTTL
	// prepareEvery is how often one token may start a transcode's
	// warm-up. A prepare that comes sooner is answered 429, and starts
	// nothing (docs/04-api.md, section 7.5).
	prepareEvery = 3 * time.Second
	// warmHead and warmTail are what a warm-up for direct play reads
	// (docs/05-playback.md, section 3).
	warmHead = 4 << 20
	warmTail = 1 << 20
)

// warmup is the one warm-up of a token: a direct play's, which reads the
// file's head and tail, or a transcode's, which holds ffmpeg's first
// output for the request that brings its ticket. A transcode's is listed
// from before its ffmpeg starts, so that a playback that needs its slot
// finds it while it starts, and can put it aside (dropTranscodeWarmups).
type warmup struct {
	user    int64
	file    int64
	since   int64 // unix ms
	cancel  context.CancelFunc
	release func() // the gate's hold
	// A transcode's.
	transcode bool
	ticket    string
	target    play.Target
	// fingerprint is the file's as the warm-up was asked for: one that has
	// been replaced since is not the file the warm-up reads.
	fingerprint string
	// started is closed once the start has returned: warm is set then,
	// or the start failed or was put aside and its slot is free.
	started chan struct{}
	warm    *play.Warm // set under warmups.mu, before started is closed
	// hadSlot is a start that returned no warm-up after it may have held a
	// slot, as one put aside does. Set before started is closed.
	hadSlot bool
}

// stop ends a warm-up that nothing claimed, once it is out of the list: a
// transcode's start is put aside, or its ffmpeg killed. Its slot is free
// when it returns, and held says whether it held one.
func (w *warmup) stop() (held bool) {
	w.cancel()
	w.release()
	if !w.transcode {
		return false
	}
	<-w.started
	if w.warm == nil {
		return w.hadSlot
	}
	held = w.warm.Stop()
	// Its buffer was megabytes: give them back (docs/02-architecture.md,
	// section 8).
	go db.FreeMemory()
	return held
}

type warmups struct {
	mu sync.Mutex
	by map[int64]*warmup // token id -> its warm-up
	// last is when each token last started a transcode's warm-up (unix
	// ms), kept for prepareEvery.
	last map[int64]int64
}

// holdForPrepare holds the gate for a prepare: until release, or
// prepareHold. Releasing it also stops the timer, so that a prepare that a
// later one replaces leaves nothing waiting for the rest of prepareHold.
func (s *Server) holdForPrepare() (release func()) {
	hold := s.gate.Hold()
	timer := time.AfterFunc(s.prepareHold, hold)
	return func() {
		timer.Stop()
		hold()
	}
}

// listWarmup makes w the token's warm-up, and puts aside the one it had,
// which is the only one a prepare replaces.
func (s *Server) listWarmup(tokenID int64, w *warmup) {
	s.warm.mu.Lock()
	old := s.warm.by[tokenID]
	s.warm.by[tokenID] = w
	s.warm.mu.Unlock()
	if old != nil {
		old.stop()
	}
}

// expire ends a token's warm-up after life, unless it was claimed, handed
// over or put aside by then.
func (s *Server) expire(tokenID int64, w *warmup, ctx context.Context, life time.Duration) {
	t := time.NewTimer(life)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return // handed over or put aside, by whoever did that
	case <-t.C:
	}
	s.warm.mu.Lock()
	mine := s.warm.by[tokenID] == w
	if mine {
		delete(s.warm.by, tokenID)
	}
	s.warm.mu.Unlock()
	if mine {
		w.stop()
	}
}

// startWarmup is a direct play's warm-up: it holds the gate from now until
// the file's playback starts, the token's next prepare replaces it, or
// prepareHold passes, and reads the file's head and tail in the
// background.
func (s *Server) startWarmup(userID, tokenID, fileID int64, path string) {
	ctx, cancel := context.WithCancel(context.Background())
	w := &warmup{user: userID, file: fileID, since: s.now().UnixMilli(), cancel: cancel, release: s.holdForPrepare()}
	s.listWarmup(tokenID, w)
	go readHeadAndTail(ctx, path)
	go s.expire(tokenID, w, ctx, s.prepareHold)
}

// handOver ends a token's warm-up of a file whose playback has started,
// which holds the gate itself from here. A transcode's warm-up that the
// playback did not claim is of no more use, and goes too: it reports
// whether that freed a transcode's place, which the playback may take
// (D76).
func (s *Server) handOver(tokenID, fileID int64) bool {
	s.warm.mu.Lock()
	w := s.warm.by[tokenID]
	if w == nil || w.file != fileID {
		s.warm.mu.Unlock()
		return false
	}
	delete(s.warm.by, tokenID)
	s.warm.mu.Unlock()
	return w.stop()
}

// claim hands a transcode its token's warm-up when the ticket, the file,
// its fingerprint and the target all match, or returns nil
// (docs/04-api.md, section 7.5). The playback holds the gate itself from
// here.
func (s *Server) claim(tokenID int64, ticket string, fileID int64, fingerprint string, target play.Target) *play.Warm {
	s.warm.mu.Lock()
	w := s.warm.by[tokenID]
	if w == nil || w.warm == nil || w.ticket != ticket || w.file != fileID || w.fingerprint != fingerprint || w.target != target {
		// A warm-up that is still starting has given out no ticket.
		s.warm.mu.Unlock()
		return nil
	}
	delete(s.warm.by, tokenID)
	s.warm.mu.Unlock()
	w.cancel()
	w.release()
	return w.warm
}

// dropTranscodeWarmups ends every transcode's warm-up, those that are
// still starting too: a transcode that wants a slot comes before them
// (docs/05-playback.md, section 4.4). It reports whether that freed a slot.
// Their slots are free when it returns.
func (s *Server) dropTranscodeWarmups() (freed bool) {
	s.warm.mu.Lock()
	var drop []*warmup
	for token, w := range s.warm.by {
		if w.transcode {
			drop = append(drop, w)
			delete(s.warm.by, token)
		}
	}
	s.warm.mu.Unlock()
	for _, w := range drop {
		freed = w.stop() || freed
	}
	return freed
}

// readHeadAndTail reads the first warmHead and the last warmTail bytes of
// a file and drops them. That brings the header, the attachments and
// usually the index into the page cache, and wakes a disk that sleeps.
func readHeadAndTail(ctx context.Context, path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return
	}
	buf := make([]byte, 64<<10)
	read := func(off, n int64) {
		for n > 0 && ctx.Err() == nil {
			k, err := f.ReadAt(buf[:min(n, int64(len(buf)))], off)
			if err != nil {
				return
			}
			off, n = off+int64(k), n-int64(k)
		}
	}
	read(0, min(warmHead, fi.Size()))
	if tail := max(warmHead, fi.Size()-warmTail); tail < fi.Size() {
		read(tail, fi.Size()-tail)
	}
}

type prepareRequest struct {
	Mode    string `json:"mode"`
	StartMS *int64 `json:"start_ms"`
	// A transcode's parameters, as GET /files/{id}/transcode.mkv takes
	// them (docs/04-api.md, section 7.3).
	V     string          `json:"v"`
	Depth *int            `json:"depth"`
	MaxH  *int            `json:"max_h"`
	Seek  string          `json:"seek"`
	Audio json.RawMessage `json:"audio"`
	Subs  string          `json:"subs"`
	Fonts *bool           `json:"fonts"`
	// Container is "mp4" for a warm-up of a page's video.mp4 (section
	// 7.9), and Extract starts the pass that writes the file's text
	// subtitle tracks, so that they are ready when Play is pressed.
	Container string `json:"container"`
	Extract   bool   `json:"extract"`
}

// query is a transcode prepare's parameters as a transcode request has
// them, so that both are read and given their defaults the same way. A
// message means a parameter that is not of its type.
func (p prepareRequest) query() (url.Values, string) {
	q := url.Values{}
	set := func(k string, n *int) {
		if n != nil {
			q.Set(k, strconv.Itoa(*n))
		}
	}
	q.Set("v", p.V)
	set("depth", p.Depth)
	set("max_h", p.MaxH)
	if p.Fonts != nil {
		q.Set("fonts", strconv.FormatBool(*p.Fonts))
	}
	if p.StartMS != nil {
		q.Set("start_ms", strconv.FormatInt(*p.StartMS, 10))
	}
	for k, v := range map[string]string{"seek": p.Seek, "subs": p.Subs} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if len(p.Audio) > 0 {
		var name string
		var index int
		switch {
		case json.Unmarshal(p.Audio, &name) == nil:
			q.Set("audio", name)
		case json.Unmarshal(p.Audio, &index) == nil:
			q.Set("audio", strconv.Itoa(index))
		default:
			return nil, `audio is "all", "none" or a stream index`
		}
	}
	return q, ""
}

// ticketTTL is how long a transcode's warm-up waits for its request, as
// the answer's expires_in_ms says it (docs/04-api.md, section 7.5).
const ticketTTL = 30 * time.Second

// newTicket is a warm-up's ticket: p_ and 48 random bits in hex.
func newTicket() string {
	var b [6]byte
	rand.Read(b[:])
	return "p_" + hex.EncodeToString(b[:])
}

// handlePrepare is POST /files/{id}/prepare (docs/04-api.md, section 7.5).
// For direct play it answers at once and reads the file's head and tail in
// the background. For a transcode it starts ffmpeg, holds its first output
// for the request that brings the ticket, and answers once that output
// has come.
func (s *Server) handlePrepare(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, r, http.StatusNotFound, "not_found", "no such file")
		return
	}
	var req prepareRequest
	if !s.decode(w, r, &req) {
		return
	}
	if req.Container != "" && req.Container != "mp4" {
		s.fail(w, r, http.StatusBadRequest, "bad_request", `container is "mp4"`)
		return
	}
	switch req.Mode {
	case "direct":
	case "transcode":
		s.prepareTranscode(w, r, id, req)
		return
	default:
		s.fail(w, r, http.StatusBadRequest, "bad_request", `mode is "direct" or "transcode"`)
		return
	}
	f, err := s.db.RawFileOf(r.Context(), id, callerOf(r.Context()).access)
	switch {
	case errors.Is(err, db.ErrNotFound) || errors.Is(err, db.ErrOutsideRoot):
		s.fail(w, r, http.StatusNotFound, "not_found", "no such file")
		return
	case err != nil:
		s.internal(w, r, err)
		return
	}
	if !f.Available {
		s.fail(w, r, http.StatusServiceUnavailable, "unavailable", "the file is missing or its disk is away")
		return
	}
	if req.Extract {
		s.startExtract(r.Context(), id)
	}
	c := callerOf(r.Context())
	s.startWarmup(c.user.ID, c.tokenID, id, f.Path)
	w.WriteHeader(http.StatusNoContent)
}

// prepareTranscode warms a transcode (docs/05-playback.md, section 6). A
// token starts one every prepareEvery at most. The warm-up is listed
// before its ffmpeg starts, in place of the token's warm-up before it,
// which goes. One transcode's warm-up is held at a time, so while another
// device's is listed the answer is busy: a warm-up is replaced only by
// its own token's next one, and put aside only by a playback.
func (s *Server) prepareTranscode(w http.ResponseWriter, r *http.Request, id int64, req prepareRequest) {
	q, bad := req.query()
	if bad != "" {
		s.fail(w, r, http.StatusBadRequest, "bad_request", bad)
		return
	}
	src, t, ok := s.transcodeRequest(w, r, id, q, req.Container == "mp4")
	if !ok {
		return
	}
	if req.Extract {
		s.startExtract(r.Context(), id)
	}
	// A warm-up never carries the file's fonts, whatever the request says:
	// a warmed start is for a client that has them (D67). So its ticket is
	// claimed by a request with fonts=false, and one with fonts=true starts
	// fresh.
	t.Fonts = false
	c := callerOf(r.Context())
	token := c.tokenID
	now := s.now().UnixMilli()
	ctx, cancel := context.WithCancel(context.Background())
	wu := &warmup{user: c.user.ID, file: id, since: now, cancel: cancel, transcode: true, ticket: newTicket(), target: t,
		fingerprint: src.Fingerprint, started: make(chan struct{})}
	s.warm.mu.Lock()
	if wait := s.warm.last[token] + prepareEvery.Milliseconds() - now; wait > 0 {
		s.warm.mu.Unlock()
		cancel()
		w.Header().Set("Retry-After", strconv.FormatInt((wait+999)/1000, 10))
		s.fail(w, r, http.StatusTooManyRequests, "too_many", "a transcode's warm-up was asked for less than 3 seconds ago")
		return
	}
	for other, o := range s.warm.by {
		if other != token && o.transcode {
			s.warm.mu.Unlock()
			cancel()
			s.busy(w, r, &play.BusyError{Reason: play.FullWarmup})
			return
		}
	}
	for k, at := range s.warm.last {
		if now-at >= prepareEvery.Milliseconds() {
			delete(s.warm.last, k)
		}
	}
	s.warm.last[token] = now
	wu.release = s.holdForPrepare()
	old := s.warm.by[token]
	s.warm.by[token] = wu
	s.warm.mu.Unlock()
	// The token's warm-up before this one gives way, and this one takes
	// its place, unjudged, as a device's own stream does (D76).
	inPlace := old != nil && old.stop()

	// The start ends early when the warm-up is put aside, or its request
	// goes. It holds the header and media up to play.WarmBuffer, whatever
	// the file's attachments.
	start, stop := context.WithCancel(r.Context())
	defer stop()
	defer context.AfterFunc(ctx, stop)()
	// A warm-up whose start does not return, as after a panic, is taken off
	// the list all the same: listed for good, it would refuse every other
	// device's, and hold up whoever waits for it.
	started := false
	defer func() {
		if started {
			return
		}
		s.warm.mu.Lock()
		if s.warm.by[token] == wu {
			delete(s.warm.by, token)
		}
		s.warm.mu.Unlock()
		close(wu.started)
		wu.stop()
	}()
	var warm *play.Warm
	err := ctx.Err()
	asked := err == nil
	switch {
	case !asked:
	case inPlace:
		warm, err = s.transcodes.WarmInPlace(start, src, t, play.WarmBuffer)
	default:
		warm, err = s.transcodes.Warm(start, src, t, play.WarmBuffer)
	}
	// Refused for want of a slot, or of an encoder, it never held one.
	wu.hadSlot = asked && warm == nil && !errors.Is(err, play.ErrNoSlot) && !errors.Is(err, play.ErrUnsupported)
	s.warm.mu.Lock()
	mine := s.warm.by[token] == wu
	if mine && err != nil {
		delete(s.warm.by, token)
	}
	// A start that was refused a slot ran nothing, so it does not count
	// against the token's next (docs/04-api.md, section 7.5).
	if errors.Is(err, play.ErrNoSlot) && s.warm.last[token] == now {
		delete(s.warm.last, token)
	}
	wu.warm = warm
	s.warm.mu.Unlock()
	started = true
	close(wu.started)
	switch {
	case mine && err != nil:
		wu.stop()
		s.startFailed(w, r, id, t, src.Path, err)
	case !mine:
		// Put aside while it started, by a playback or by the token's next
		// prepare, which stopped it or stops it now: its place is taken.
		s.busy(w, r, &play.BusyError{Reason: play.FullSlots})
	default:
		go s.expire(token, wu, ctx, s.warmLife)
		writeJSON(w, http.StatusOK, map[string]any{"ticket": wu.ticket, "expires_in_ms": ticketTTL.Milliseconds(), "sidecar": map[string]bool{"ready": false}})
	}
}

// gateWriter calls first when the first byte of a file goes out: of a
// response that is 200 or 206. What answers a request that is refused, a
// range past the end of the file (416) or a header that says it is not
// changed (304), is not a playback starting, and holds the gate no longer
// than the request. It passes ReadFrom through, so that a file still goes
// from disk to socket in the kernel, and Unwrap, for
// http.ResponseController.
type gateWriter struct {
	http.ResponseWriter
	once   sync.Once
	first  func()
	status int
}

func (w *gateWriter) WriteHeader(code int) {
	if w.status == 0 && code >= 200 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

// sending notes that bytes are going out, and calls first if they are a
// file's.
func (w *gateWriter) sending() {
	if w.status == 0 || w.status == http.StatusOK || w.status == http.StatusPartialContent {
		w.once.Do(w.first)
	}
}

func (w *gateWriter) Write(p []byte) (int, error) {
	w.sending()
	return w.ResponseWriter.Write(p)
}

func (w *gateWriter) ReadFrom(r io.Reader) (int64, error) {
	w.sending()
	if rf, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		return rf.ReadFrom(r)
	}
	return io.Copy(writerOnly{w.ResponseWriter}, r)
}

func (w *gateWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// handleFile is GET /files/{id}: the file as a detail's files[] has it
// (docs/04-api.md, section 7.2).
func (s *Server) handleFile(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, r, http.StatusNotFound, "not_found", "no such file")
		return
	}
	f, err := s.db.FileDetailOf(r.Context(), id, callerOf(r.Context()).access)
	if errors.Is(err, db.ErrNotFound) {
		s.fail(w, r, http.StatusNotFound, "not_found", "no such file, or it is not offered for playback")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, fileJSON(f))
}
