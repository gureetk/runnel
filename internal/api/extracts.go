// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/model"
	"github.com/gureetk/runnel/internal/play"
)

// Extracts copies a file's attachments and text subtitle tracks out of it,
// once, into a cache on disk (play.Extracts).
type Extracts interface {
	// Attachment is the path of one of the file's attachments, byte for
	// byte as the file holds it.
	Attachment(ctx context.Context, f play.Extractable, idx int) (string, error)
	// Subtitle is the path of one of the file's text subtitle tracks,
	// written as ASS.
	Subtitle(ctx context.Context, f play.Extractable, idx int) (string, error)
	// Convert reads a subtitle file beside a video as ASS.
	Convert(ctx context.Context, path, format string) ([]byte, error)
}

// extractedCache is how what is extracted may be kept: for a year, by the
// client alone, since it was fetched with a token. Its address carries the
// file's fingerprint, so it never changes under that address.
const extractedCache = "private, max-age=31536000, immutable"

// fontTypes are the media types an attachment's own may be for a font,
// and the one it is served with. Any other attachment is served as bytes,
// whatever it says it is: its type is the file's text, and a page must
// never take it for something to run or show.
var fontTypes = map[string]string{
	"font/ttf": "font/ttf", "font/otf": "font/otf", "font/sfnt": "font/sfnt", "font/collection": "font/collection",
	"font/woff": "font/woff", "font/woff2": "font/woff2",
	"application/x-truetype-font": "font/ttf", "application/x-font-ttf": "font/ttf", "application/x-font-truetype": "font/ttf",
	"application/vnd.ms-opentype": "font/otf", "application/x-font-otf": "font/otf", "application/x-font-opentype": "font/otf",
	"application/font-sfnt": "font/sfnt", "application/font-woff": "font/woff",
}

// fontExtensions are the font types of an attachment whose type says
// nothing that fontTypes knows, by its name's extension.
var fontExtensions = map[string]string{
	".ttf": "font/ttf", ".otf": "font/otf", ".ttc": "font/collection", ".woff": "font/woff", ".woff2": "font/woff2",
}

// fontType is the media type an attachment is served with.
func fontType(mime, filename string) string {
	if t, ok := fontTypes[strings.ToLower(strings.TrimSpace(mime))]; ok {
		return t
	}
	if t, ok := fontExtensions[strings.ToLower(filepath.Ext(filename))]; ok {
		return t
	}
	return "application/octet-stream"
}

// extractable finds the file of a request for what is extracted from it,
// and checks the fingerprint its address carries (docs/04-api.md, section
// 7.9). It answers the request itself, and returns false, when there is
// nothing to extract.
func (s *Server) extractable(w http.ResponseWriter, r *http.Request) (play.Extractable, db.FileDetail, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, r, http.StatusNotFound, "not_found", "no such file")
		return play.Extractable{}, db.FileDetail{}, false
	}
	fp := r.URL.Query().Get("fp")
	if fp == "" {
		s.fail(w, r, http.StatusBadRequest, "bad_request", "fp is needed: the file's fingerprint, from files[]")
		return play.Extractable{}, db.FileDetail{}, false
	}
	acc := callerOf(r.Context()).access
	raw, err := s.db.RawFileOf(r.Context(), id, acc)
	switch {
	case errors.Is(err, db.ErrNotFound) || errors.Is(err, db.ErrOutsideRoot):
		s.fail(w, r, http.StatusNotFound, "not_found", "no such file")
		return play.Extractable{}, db.FileDetail{}, false
	case err != nil:
		s.internal(w, r, err)
		return play.Extractable{}, db.FileDetail{}, false
	}
	d, err := s.db.FileDetailOf(r.Context(), id, acc)
	switch {
	case errors.Is(err, db.ErrNotFound):
		s.fail(w, r, http.StatusNotFound, "not_found", "no such file, or it is not offered for playback")
		return play.Extractable{}, db.FileDetail{}, false
	case err != nil:
		s.internal(w, r, err)
		return play.Extractable{}, db.FileDetail{}, false
	}
	if d.Fingerprint == "" || fp != d.Fingerprint {
		s.fail(w, r, http.StatusNotFound, "not_found", "the file has changed: its detail has the new address")
		return play.Extractable{}, db.FileDetail{}, false
	}
	if !raw.Available {
		s.fail(w, r, http.StatusServiceUnavailable, "unavailable", "the file is missing or its disk is away")
		return play.Extractable{}, db.FileDetail{}, false
	}
	return extractableOf(id, raw.Path, d), d, true
}

// extractableOf is what the passes over a file take from its probe.
func extractableOf(id int64, path string, d db.FileDetail) play.Extractable {
	x := play.Extractable{ID: id, Path: path, Fingerprint: d.Fingerprint, Packets: -1,
		Attachments: map[int]int64{}, Texts: map[int]string{}}
	audio := -1
	for _, st := range d.Streams {
		switch st.Kind {
		case "video":
			if x.Packets < 0 {
				x.Packets = st.Index
			}
		case "audio":
			if audio < 0 {
				audio = st.Index
			}
		case "attachment":
			x.Attachments[st.Index] = st.Size
		case "subtitle":
			if play.TextSubtitle(st.Codec) {
				x.Texts[st.Index] = st.Codec
			}
		}
	}
	if x.Packets < 0 {
		x.Packets = audio
	}
	return x
}

// startExtract starts the pass that writes a file's text subtitle tracks,
// for a prepare that asks for it, and does not wait for it. A file with no
// such track, or one that cannot be read, starts nothing.
func (s *Server) startExtract(ctx context.Context, id int64) {
	if s.extracts == nil {
		return
	}
	acc := callerOf(ctx).access
	raw, err := s.db.RawFileOf(ctx, id, acc)
	if err != nil || !raw.Available {
		return
	}
	d, err := s.db.FileDetailOf(ctx, id, acc)
	if err != nil || d.Fingerprint == "" {
		return
	}
	x := extractableOf(id, raw.Path, d)
	for idx := range x.Texts {
		// One pass writes every track, and goes on when whoever waits for
		// it goes: a context already over starts it and waits for nothing.
		over, cancel := context.WithCancel(context.Background())
		cancel()
		_, _ = s.extracts.Subtitle(over, x, idx)
		return
	}
}

// streamOf is a file's stream of a kind, by its index.
func streamOf(d db.FileDetail, kind string, idx int) (model.Stream, bool) {
	for _, st := range d.Streams {
		if st.Kind == kind && st.Index == idx {
			return st, true
		}
	}
	return model.Stream{}, false
}

// handleAttachment is GET /files/{id}/attachments/{idx}: one of a file's
// attachments, a font as a rule, byte for byte as the file holds it
// (docs/04-api.md, section 7.9; D67).
func (s *Server) handleAttachment(w http.ResponseWriter, r *http.Request) {
	x, d, ok := s.extractable(w, r)
	if !ok {
		return
	}
	idx, err := strconv.Atoi(r.PathValue("idx"))
	st, found := streamOf(d, "attachment", idx)
	if err != nil || !found || st.Size <= 0 {
		s.fail(w, r, http.StatusNotFound, "not_found", "no such attachment in this file")
		return
	}
	if x.Packets < 0 {
		s.fail(w, r, http.StatusInternalServerError, "extract_failed", "the file has no video or audio stream to read its attachments with")
		return
	}
	if s.extracts == nil {
		s.fail(w, r, http.StatusInternalServerError, "extract_failed", "this server extracts nothing")
		return
	}
	path, err := s.extracts.Attachment(r.Context(), x, idx)
	if s.extractFailed(w, r, x, err) {
		return
	}
	s.serveExtracted(w, r, path, fontType(st.MIME, st.Filename))
}

// handleSubtitle is GET /files/{id}/subs/{idx}.ass: one of a file's text
// subtitle tracks as an ASS file (docs/04-api.md, section 7.9; D67). A
// pattern cannot end a wildcard in .ass, so the name is read here.
func (s *Server) handleSubtitle(w http.ResponseWriter, r *http.Request) {
	name, ok := strings.CutSuffix(r.PathValue("name"), ".ass")
	idx, err := strconv.Atoi(name)
	if !ok || err != nil {
		s.fail(w, r, http.StatusNotFound, "not_found", "no such subtitle track: its address is /subs/{idx}.ass")
		return
	}
	x, d, ok := s.extractable(w, r)
	if !ok {
		return
	}
	st, found := streamOf(d, "subtitle", idx)
	switch {
	case !found:
		s.fail(w, r, http.StatusNotFound, "not_found", "no such subtitle track in this file")
		return
	case !play.TextSubtitle(st.Codec):
		s.fail(w, r, http.StatusConflict, "unsupported", "a subtitle track of pictures ("+st.Codec+") cannot be given as text")
		return
	case s.extracts == nil:
		s.fail(w, r, http.StatusInternalServerError, "extract_failed", "this server extracts nothing")
		return
	}
	path, err := s.extracts.Subtitle(r.Context(), x, idx)
	if s.extractFailed(w, r, x, err) {
		return
	}
	s.serveExtracted(w, r, path, "text/x-ssa; charset=utf-8")
}

// extractFailed answers an extraction that failed, and reports whether
// there was such an error.
func (s *Server) extractFailed(w http.ResponseWriter, r *http.Request, x play.Extractable, err error) bool {
	var failed *play.ExtractError
	switch {
	case err == nil:
		return false
	case errors.Is(err, play.ErrWaited):
		w.Header().Set("Retry-After", strconv.Itoa(int(busyRetry/time.Second)))
		s.fail(w, r, http.StatusServiceUnavailable, "busy", "playbacks are starting, or other files are being extracted: ask again")
	case errors.Is(err, play.ErrChanged):
		s.fail(w, r, http.StatusNotFound, "not_found", "the file on disk is not the one that was scanned: the next scan reads it again")
	case errors.Is(err, play.ErrGone):
		s.fail(w, r, http.StatusServiceUnavailable, "unavailable", "the file cannot be opened")
	case errors.Is(err, play.ErrClosed):
		s.fail(w, r, http.StatusServiceUnavailable, "unavailable", "the server is stopping")
	case errors.As(err, &failed):
		s.log.Warn("a file's attachments or subtitle tracks could not be extracted", "file", x.ID, "err", failed.Message)
		s.fail(w, r, http.StatusInternalServerError, "extract_failed", withoutPath(failed.Message, x.Path))
	case r.Context().Err() != nil:
		// The client went while it waited.
	default:
		s.internal(w, r, err)
	}
	return true
}

// serveExtracted sends a file from the cache, by range, to be kept by the
// client under its address.
func (s *Server) serveExtracted(w http.ResponseWriter, r *http.Request, path, mediaType string) {
	f, err := os.Open(path)
	if err != nil {
		// Removed for the cache's cap since it was found: the next
		// request extracts it again.
		s.fail(w, r, http.StatusServiceUnavailable, "unavailable", "the extracted file was removed: ask again")
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		s.internal(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", mediaType)
	h.Set("Cache-Control", extractedCache)
	h.Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

// handleExternalASS is GET /files/{id}/external/{external_id}.ass: a text
// subtitle file beside the video as ASS, which a page draws (docs/04-api.md,
// section 7.9). An .ass or .ssa file is sent as it is.
func (s *Server) handleExternalASS(w http.ResponseWriter, r *http.Request, id, track int64) {
	t, ok := s.trackFile(w, r, id, track)
	if !ok {
		return
	}
	var format string
	switch strings.ToLower(filepath.Ext(t.Path)) {
	case ".ass", ".ssa":
	case ".srt":
		format = "srt"
	case ".vtt":
		format = "webvtt"
	default:
		s.fail(w, r, http.StatusConflict, "unsupported", "this track is not text that can be given as ASS")
		return
	}
	if s.extracts == nil {
		s.fail(w, r, http.StatusInternalServerError, "extract_failed", "this server extracts nothing")
		return
	}
	fi, err := os.Stat(t.Path)
	if err != nil || !fi.Mode().IsRegular() {
		s.fail(w, r, http.StatusServiceUnavailable, "unavailable", "the track cannot be read")
		return
	}
	// Kept by the client, and asked about again each time: the address
	// does not change when the file does.
	h := w.Header()
	h.Set("Content-Type", "text/x-ssa; charset=utf-8")
	h.Set("Cache-Control", "private, no-cache")
	h.Set("X-Content-Type-Options", "nosniff")
	etag := `"` + strconv.FormatInt(fi.ModTime().UnixNano(), 36) + "-" + strconv.FormatInt(fi.Size(), 36) + `"`
	h.Set("ETag", etag)
	if format == "" {
		f, err := os.Open(t.Path)
		if err != nil {
			s.fail(w, r, http.StatusServiceUnavailable, "unavailable", "the track cannot be opened")
			return
		}
		defer f.Close()
		http.ServeContent(w, r, "", fi.ModTime(), f)
		return
	}
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	text, err := s.extracts.Convert(r.Context(), t.Path, format)
	var failed *play.ExtractError
	switch {
	case err == nil:
		http.ServeContent(w, r, "", fi.ModTime(), bytes.NewReader(text))
	case errors.Is(err, play.ErrGone):
		s.fail(w, r, http.StatusServiceUnavailable, "unavailable", "the track cannot be opened")
	case errors.As(err, &failed):
		s.log.Warn("a subtitle file could not be read as ASS", "file", id, "track", track, "err", failed.Message)
		s.fail(w, r, http.StatusInternalServerError, "extract_failed", withoutPath(failed.Message, t.Path))
	case r.Context().Err() != nil:
	default:
		s.internal(w, r, err)
	}
}
