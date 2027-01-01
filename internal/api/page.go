// SPDX-License-Identifier: GPL-3.0-or-later

package api

// The streams a page plays through Media Source Extensions: the video, and
// one audio track, each as fragmented MP4 from its own ffmpeg
// (docs/04-api.md, section 7.9; D39). A re-encode of the video is a
// transcode (transcode.go); what needs no video encoder is here.

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gureetk/runnel/internal/model"
	"github.com/gureetk/runnel/internal/play"
)

// pageOffsetHeader says how far the times of a page's stream are moved, in
// milliseconds: the page takes it off again (play.BrowserOffset).
const pageOffsetHeader = "X-Runnel-Offset-Ms"

// pageHeader sets the headers of a stream made for a page: its media type,
// what it holds, as addSourceBuffer is asked with it, and how far its times
// are moved. unread names it when its header cannot be read.
func pageHeader(h http.Header, media string, child *play.Child, unread string) {
	codecs := child.Codecs()
	if codecs == "" {
		codecs = unread
	}
	h.Set("Content-Type", media)
	h.Set("X-Runnel-Codecs", codecs)
	h.Set(pageOffsetHeader, strconv.FormatInt(play.BrowserOffset.Milliseconds(), 10))
}

// encodedCodecs names what a re-encode to t holds, for a stream whose
// header cannot be read.
func encodedCodecs(t play.Target, src play.Source) string {
	st := model.Stream{Kind: "video", Codec: t.V, BitDepth: t.Depth, Width: src.Width, Height: src.Height,
		Profile: map[string]string{"h264": "High", "hevc": "Main", "vp9": "Profile 0", "av1": "Main"}[t.V]}
	if t.Depth == 10 {
		switch t.V {
		case "hevc":
			st.Profile = "Main 10"
		case "vp9":
			st.Profile = "Profile 2"
		}
	}
	return play.MP4Codecs(st)
}

// endPageStreams ends the streams that a page's new request replaces, and
// reports whether one of them held a transcode slot, which is free when it
// returns.
func (s *Server) endPageStreams(tokenID int64, key pageKey, order int64) (freed bool) {
	running, starting := s.streams.takePage(tokenID, key, order)
	for _, p := range starting {
		p.cancel()
	}
	for _, st := range running {
		st.stop(play.EndReplaced)
		freed = freed || !st.child.Slotless()
	}
	for _, p := range starting {
		<-p.done
		freed = freed || p.held
	}
	return freed
}

// handleVideo is GET /files/{id}/video.mp4: the file's video alone, as
// fragmented MP4, copied or re-encoded (docs/04-api.md, section 7.9).
func (s *Server) handleVideo(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Query().Get("v") {
	case "copy":
		s.serveCopy(w, r, false)
	case "":
		s.fail(w, r, http.StatusBadRequest, "bad_request", "v is needed: copy, h264, hevc, vp9 or av1")
	default:
		s.serveTranscode(w, r, true)
	}
}

// handleAudio is GET /files/{id}/audio.mp4: one of the file's audio tracks,
// as fragmented MP4, copied or encoded again as AAC.
func (s *Server) handleAudio(w http.ResponseWriter, r *http.Request) {
	s.serveCopy(w, r, true)
}

// pageRequest reads a request for a page's stream that needs no video
// encoder. It answers the request itself, and returns false, when there is
// no such stream to make. unread names what the stream holds when its header
// cannot be read.
func (s *Server) pageRequest(w http.ResponseWriter, r *http.Request, id int64, audio bool) (src play.Source, ps play.PageStream, unread string, ok bool) {
	q := r.URL.Query()
	bad := func(message string) {
		s.fail(w, r, http.StatusBadRequest, "bad_request", message)
	}
	ps.Audio = audio
	if v := q.Get("start_ms"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			bad("start_ms is a number of milliseconds, not negative")
			return src, ps, "", false
		}
		ps.StartMS = n
	}
	if len(q.Get("session")) > 64 {
		bad("session is at most 64 characters")
		return src, ps, "", false
	}
	track := -1
	if audio {
		n, err := strconv.Atoi(q.Get("track"))
		if err != nil {
			bad("track is needed: the index of one of the file's audio streams")
			return src, ps, "", false
		}
		track, ps.Track = n, n
		switch q.Get("a") {
		case "", "copy":
		case "aac":
			ps.AAC = true
		default:
			bad("a is copy or aac")
			return src, ps, "", false
		}
	}
	p, found := s.playSource(w, r, id)
	if !found {
		return src, ps, "", false
	}
	var stream model.Stream
	if audio {
		stream, found = streamOf(p.detail, "audio", track)
		if !found {
			bad("track is the index of one of the file's audio streams")
			return src, ps, "", false
		}
	} else if p.hasVideo {
		stream, _ = streamOf(p.detail, "video", p.src.Video)
	}
	unread = play.MP4Codecs(stream)
	switch {
	case p.src.DurationMS > 0 && ps.StartMS >= p.src.DurationMS:
		bad("start_ms is not before the file's end")
	case !audio && !p.hasVideo:
		s.fail(w, r, http.StatusConflict, "unsupported", "the file has no video")
	case !ps.AAC && unread == "":
		s.fail(w, r, http.StatusConflict, "unsupported", "this stream cannot be copied into MP4: its mp4_codecs is null")
	case ps.AAC && !play.AudioInTranscode(stream.Codec, p.src.Container):
		s.fail(w, r, http.StatusConflict, "unsupported", "this server cannot decode that audio track")
	case s.transcodes == nil:
		s.fail(w, r, http.StatusConflict, "unsupported", "this server makes no streams")
	case !p.available:
		s.fail(w, r, http.StatusServiceUnavailable, "unavailable", "the file is missing or its disk is away")
	default:
		if ps.AAC {
			unread = "mp4a.40.2"
		}
		return p.src, ps, unread, true
	}
	return src, ps, "", false
}

// serveCopy is a page's stream with no video encoder: the video copied, or
// an audio track. It takes no transcode slot, and ends as a transcode's
// does: cleanly only at the file's end, and otherwise with its connection
// reset. Like every stream that starts a playback it holds the playback
// gate until firstByteHold after its first byte.
func (s *Server) serveCopy(w http.ResponseWriter, r *http.Request, audio bool) {
	media := "video/mp4"
	if audio {
		media = "audio/mp4"
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, r, http.StatusNotFound, "not_found", "no such file")
		return
	}
	if r.Method == http.MethodHead {
		if _, _, _, ok := s.pageRequest(w, r, id, audio); ok {
			w.Header().Set("Content-Type", media)
			w.Header().Set("Cache-Control", "no-store")
		}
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

	c := callerOf(r.Context())
	q := r.URL.Query()
	key := pageKey{session: q.Get("session"), audio: audio}
	pending, ctx := s.streams.begin(r.Context(), c.user.ID, c.tokenID, id, &key, true)
	defer s.streams.end(pending)
	src, ps, unread, ok := s.pageRequest(w, r, id, audio)
	if !ok {
		s.handOver(c.tokenID, id)
		return
	}
	s.endPageStreams(c.tokenID, key, pending.order)
	s.handOver(c.tokenID, id)
	child, err := s.transcodes.Page(ctx, src, ps)
	// A newer request of the same session has ended this one.
	replaced := func() {
		if child != nil {
			child.Stop()
		}
		s.fail(w, r, http.StatusConflict, "conflict", "a newer request of this session took this one's place")
	}
	if ctx.Err() != nil && r.Context().Err() == nil {
		replaced()
		return
	}
	if err != nil {
		s.streams.end(pending)
		if errors.Is(err, play.ErrUnsupported) {
			s.fail(w, r, http.StatusConflict, "unsupported", "this server makes no streams")
			return
		}
		s.startFailed(w, r, id, play.Target{V: play.CopyEncoder}, src.Path, err)
		s.logNoStart(r, id, "remux", err)
		return
	}
	st := &transcodeStream{key: sessionKey{user: c.user.ID, id: key.session}, child: child, tokenID: c.tokenID, fileID: id,
		encoder: child.Encoder, started: arrived}
	header := func(h http.Header) { pageHeader(h, media, child, unread) }
	if !s.relayStream(w, r, st, pending, src, header, func() {
		sending = true
		time.AfterFunc(s.firstByteHold, release)
	}) {
		replaced()
	}
}
