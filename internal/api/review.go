// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"path"
	"slices"
	"strconv"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/library"
	"github.com/gureetk/runnel/internal/meta"
	"github.com/gureetk/runnel/internal/meta/tmdb"
)

// Matches searches the provider for an item's candidates
// (docs/06-library-and-metadata.md, section 6.2), and reads a series'
// seasons for the preview of its match (section 6.7 there).
type Matches interface {
	Search(ctx context.Context, typ, title string, year int, age time.Duration) ([]meta.Candidate, error)
	SeasonCounts(ctx context.Context, tmdbID string, age time.Duration) (db.SeasonCounts, bool, error)
	EpisodeTitles(ctx context.Context, tmdbID string, season int, age time.Duration) (map[int]string, error)
	// Known reports whether TMDB has a film, or a series, of an id.
	Known(ctx context.Context, typ, tmdbID string) (bool, error)
	// QueueAnime queues a search, the anime files first, for everything
	// without a match in a library with the anime profile.
	QueueAnime(ctx context.Context, libraryID int64) (int, error)
}

// candidatesAge is how old a search's answer may be for the dialog: as
// the matcher's, so that the dialog shows what the matcher saw.
const candidatesAge = meta.Every

// posterSize is the size of TMDB's poster that a candidate links to.
const posterSize = "w154"

type reviewItemBody struct {
	ID          int64           `json:"id"`
	Type        string          `json:"type"`
	LibraryID   int64           `json:"library_id"`
	Library     string          `json:"library"`
	Title       string          `json:"title"`
	Year        *int            `json:"year"`
	Path        string          `json:"path"`
	State       string          `json:"state"`
	Confidence  *float64        `json:"confidence"`
	Why         json.RawMessage `json:"why"`
	SeriesID    int64           `json:"series_id,omitempty"`
	SeriesTitle string          `json:"series_title,omitempty"`
	Season      *int            `json:"season,omitempty"`
}

type reviewCursor struct {
	L int64  `json:"l"`
	S string `json:"s"`
	I int64  `json:"i"`
}

// why is what the review list says of why an item is on it: the note
// without what only the matcher reads, or the reason a note cannot give.
func why(it db.ReviewItem) json.RawMessage {
	if it.Type == "episode" {
		return json.RawMessage(`{"reason":"unnumbered"}`)
	}
	if it.Matched {
		it.Note = unlistedNote(it)
	}
	var n map[string]any
	if it.Note == "" || json.Unmarshal([]byte(it.Note), &n) != nil || n == nil {
		n = map[string]any{"reason": "not_searched"}
		switch {
		case it.SameID != 0:
			n["reason"] = "same_series"
		case it.Stray:
			n["reason"] = "stray"
		}
	}
	delete(n, "title")
	delete(n, "year")
	delete(n, "at")
	// A title whose folder fits no rule of its grouping folder (D59) says
	// so beside the matcher's reason, and as the reason when it has none.
	if it.Stray {
		n["stray"] = true
		if _, ok := n["reason"]; !ok {
			n["reason"] = "stray"
		}
	}
	// The other series of its library that shares a provider's id with it
	// (D121): the two often have one title, so its folder is told too.
	if it.SameID != 0 {
		n["same_as"] = map[string]any{"id": it.SameID, "title": it.SameTitle, "path": it.SamePath}
	}
	b, _ := json.Marshal(n)
	return b
}

// unlistedNote is the note of a matched series with episodes that the
// provider does not list (docs/06-library-and-metadata.md, section 6.8):
// how many, without those an admin has left as they are. Files of one
// running count, and only those, are unmapped, as the build's own note
// says before the series is fetched. It is empty for a series that is on
// the list for its folder alone.
func unlistedNote(it db.ReviewItem) string {
	switch {
	case it.Unlisted > it.Running:
		return `{"reason":"unlisted","episodes":` + strconv.Itoa(it.Unlisted) + `}`
	case it.Unlisted > 0:
		return `{"reason":"unmapped","files":` + strconv.Itoa(it.Unlisted) + `}`
	case it.Left > 0:
		return ""
	}
	return it.Note
}

// handleReview is GET /admin/review (docs/04-api.md, section 8.4).
func (s *Server) handleReview(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	unmatched, review := true, true
	switch q.Get("state") {
	case "":
	case "unmatched":
		review = false
	case "review":
		unmatched = false
	default:
		s.fail(w, r, http.StatusBadRequest, "bad_request", "state is unmatched or review")
		return
	}
	limit := 50
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 200 {
			s.fail(w, r, http.StatusBadRequest, "bad_request", "limit is 1 to 200")
			return
		}
		limit = n
	}
	var after *db.ReviewAfter
	if c := q.Get("cursor"); c != "" {
		var rc reviewCursor
		if !decodeCursor(c, &rc) {
			s.fail(w, r, http.StatusBadRequest, "bad_request", "the cursor is not one this server gave")
			return
		}
		after = &db.ReviewAfter{Library: rc.L, Sort: rc.S, ID: rc.I}
	}
	items, err := s.db.Review(r.Context(), unmatched, review, after, limit)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	nu, nr, err := s.db.ReviewCounts(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	var next *string
	if len(items) > limit {
		items = items[:limit]
		last := items[limit-1]
		c := encodeCursor(reviewCursor{L: last.LibraryID, S: last.SortTitle, I: last.ID})
		next = &c
	}
	body := struct {
		Items  []reviewItemBody `json:"items"`
		Counts map[string]int   `json:"counts"`
		Next   *string          `json:"next"`
	}{Items: []reviewItemBody{}, Counts: map[string]int{"unmatched": nu, "review": nr}, Next: next}
	for _, it := range items {
		b := reviewItemBody{ID: it.ID, Type: it.Type, LibraryID: it.LibraryID, Library: it.Library, Title: it.Title,
			Path: it.Path, State: it.State, Why: why(it), SeriesID: it.SeriesID, SeriesTitle: it.SeriesTitle}
		if it.Year > 0 {
			b.Year = &it.Year
		}
		if it.Confidence > 0 && it.Type != "episode" {
			b.Confidence = &it.Confidence
		}
		if it.Type == "episode" {
			b.Season = &it.Season
		}
		body.Items = append(body.Items, b)
	}
	writeJSON(w, http.StatusOK, body)
}

type candidateBody struct {
	Provider      string  `json:"provider"`
	ID            string  `json:"id"`
	Title         string  `json:"title"`
	OriginalTitle string  `json:"original_title"`
	Year          *int    `json:"year"`
	Poster        *string `json:"poster"`
	Score         float64 `json:"score"`
}

// handleCandidates is GET /admin/items/{id}/candidates (docs/04-api.md,
// section 8.4): the provider searched for a film or a series, by its own
// title and year or by q and year, its answers scored as the matcher
// scores them. It waits for the provider.
func (s *Server) handleCandidates(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r, "item")
	if !ok {
		return
	}
	c, err := s.db.Item(r.Context(), id, db.AllAccess())
	if errors.Is(err, db.ErrNotFound) {
		s.fail(w, r, http.StatusNotFound, "not_found", "no such item")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if c.Type != "movie" && c.Type != "series" {
		s.fail(w, r, http.StatusBadRequest, "bad_request", "candidates are searched for a film or a series")
		return
	}
	q := r.URL.Query()
	if p := q.Get("provider"); p != "" && p != "tmdb" {
		s.fail(w, r, http.StatusBadRequest, "bad_request", "provider is tmdb")
		return
	}
	title, year := c.Title, c.Year
	if v := q.Get("q"); v != "" {
		title = v
		if len(title) > 200 {
			s.fail(w, r, http.StatusBadRequest, "bad_request", "q is at most 200 characters")
			return
		}
	}
	if q.Has("year") {
		year = 0
		if v := q.Get("year"); v != "" {
			if year, err = strconv.Atoi(v); err != nil || year < 1000 || year > 9999 {
				s.fail(w, r, http.StatusBadRequest, "bad_request", "year is four digits, or empty for none")
				return
			}
		}
	}
	if !s.hasKey(w, r) {
		return
	}
	if s.matches == nil {
		s.fail(w, r, http.StatusBadGateway, "upstream", "this server has no metadata provider")
		return
	}
	ctx, cancel := s.providerContext(r.Context())
	defer cancel()
	cands, err := s.matches.Search(ctx, c.Type, title, year, candidatesAge)
	if err != nil {
		s.providerFailed(w, r, err)
		return
	}
	body := struct {
		Query      string          `json:"query"`
		Year       *int            `json:"year"`
		Candidates []candidateBody `json:"candidates"`
	}{Query: title, Candidates: []candidateBody{}}
	if year > 0 {
		body.Year = &year
	}
	for _, k := range cands {
		b := candidateBody{Provider: k.Provider, ID: k.ID, Title: k.Title, OriginalTitle: k.OriginalTitle, Score: k.Score}
		if k.Year > 0 {
			b.Year = &k.Year
		}
		if meta.ImagePath(k.PosterPath) {
			u := s.posters + posterSize + k.PosterPath
			b.Poster = &u
		}
		body.Candidates = append(body.Candidates, b)
	}
	writeJSON(w, http.StatusOK, body)
}

// providerFailed answers a request that waited on the provider and did
// not get an answer it can use.
func (s *Server) providerFailed(w http.ResponseWriter, r *http.Request, err error) {
	var busy *tmdb.Busy
	var up *tmdb.UpstreamError
	switch {
	case errors.Is(err, tmdb.ErrNoKey):
		s.fail(w, r, http.StatusConflict, "no_key", "no metadata key is set: set one in the settings")
	case errors.Is(err, tmdb.ErrBadKey):
		s.fail(w, r, http.StatusBadGateway, "upstream", "TMDB refuses the metadata key: set another in the settings")
	case errors.As(err, &busy):
		s.fail(w, r, http.StatusBadGateway, "upstream", "TMDB has asked the server to wait; try again after "+busy.Until.UTC().Format(time.RFC3339))
	case errors.As(err, &up):
		s.fail(w, r, http.StatusBadGateway, "upstream", "TMDB cannot be reached: "+up.Msg)
	case errors.Is(err, context.DeadlineExceeded) && r.Context().Err() == nil:
		s.fail(w, r, http.StatusBadGateway, "upstream", "TMDB did not answer in time")
	case r.Context().Err() == nil:
		s.internal(w, r, err)
	}
}

type matchRequest struct {
	Provider      string `json:"provider"`
	Value         string `json:"value"`
	SeasonOffset  int    `json:"season_offset"`
	EpisodeOffset int    `json:"episode_offset"`
	Numbering     string `json:"numbering"`
}

// matchNowBody is a film's or a series' match as it is, for a dialog that
// changes it: what it is matched to, as the page shows it, and for a
// series the numbering and the offsets kept with it.
type matchNowBody struct {
	Match       matchBody         `json:"match"`
	ExternalIDs map[string]string `json:"external_ids"`
	Title       string            `json:"title"`
	Year        *int              `json:"year"`
	Poster      *db.CardImage     `json:"poster"`
	// Provider is tmdb, none for an item left unmatched, or null for one
	// that has no TMDB id.
	Provider      *string `json:"provider"`
	Value         *string `json:"value"`
	SeasonOffset  int     `json:"season_offset"`
	EpisodeOffset int     `json:"episode_offset"`
	Numbering     *string `json:"numbering"`
	// AnimeLists are the offsets that Anime-Lists numbers the series by,
	// or null.
	AnimeLists *animeListsBody `json:"anime_lists"`
}

type animeListsBody struct {
	SeasonOffset  int `json:"season_offset"`
	EpisodeOffset int `json:"episode_offset"`
}

// handleMatchNow is GET /admin/items/{id}/match (docs/04-api.md, section
// 8.4): a film's or a series' match, with what was given with it.
func (s *Server) handleMatchNow(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r, "item")
	if !ok {
		return
	}
	c, err := s.db.Item(r.Context(), id, db.AllAccess())
	if err == nil && c.Type != "movie" && c.Type != "series" {
		s.fail(w, r, http.StatusBadRequest, "bad_request", "a film or a series has a match")
		return
	}
	var now db.MatchNow
	var m db.Match
	if err == nil {
		now, err = s.db.MatchNow(r.Context(), id)
	}
	if err == nil {
		m, err = s.db.MatchOf(r.Context(), id, db.AllAccess())
	}
	if errors.Is(err, db.ErrNotFound) {
		s.fail(w, r, http.StatusNotFound, "not_found", "no such item")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	b := matchNowBody{Match: matchJSON(m), ExternalIDs: m.ExternalIDs, Title: c.Title, Provider: strOrNil(now.Provider), Value: strOrNil(now.Value),
		SeasonOffset: now.SeasonOffset, EpisodeOffset: now.EpisodeOffset, Numbering: strOrNil(now.Numbering)}
	if c.Year > 0 {
		b.Year = &c.Year
	}
	if p, ok := c.Images["poster"]; ok {
		b.Poster = &p
	}
	if now.Anime.Numbering != "" {
		b.AnimeLists = &animeListsBody{now.Anime.SeasonOffset, now.Anime.EpisodeOffset}
	}
	writeJSON(w, http.StatusOK, b)
}

type unlistedBody struct {
	ID         int64  `json:"id"`
	Season     int    `json:"season"`
	Episode    int    `json:"episode"`
	EpisodeEnd *int   `json:"episode_end"`
	Absolute   *int   `json:"absolute"`
	Title      string `json:"title"`
	Path       string `json:"path"`
	Left       bool   `json:"left"`
}

// seriesOf reads the series a path names, and answers for it where there
// is none or it is no series.
func (s *Server) seriesOf(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, ok := s.pathID(w, r, "item")
	if !ok {
		return 0, false
	}
	c, err := s.db.Item(r.Context(), id, db.AllAccess())
	switch {
	case errors.Is(err, db.ErrNotFound):
		s.fail(w, r, http.StatusNotFound, "not_found", "no such item")
	case err != nil:
		s.internal(w, r, err)
	case c.Type != "series":
		s.fail(w, r, http.StatusBadRequest, "bad_request", "only a series has episodes that the provider may not list")
	default:
		return id, true
	}
	return 0, false
}

// handleUnlisted is GET /admin/items/{id}/unlisted (docs/04-api.md,
// section 8.4): the episodes of a matched series that the provider does
// not list, each with its file.
func (s *Server) handleUnlisted(w http.ResponseWriter, r *http.Request) {
	id, ok := s.seriesOf(w, r)
	if !ok {
		return
	}
	eps, err := s.db.Unlisted(r.Context(), id)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	body := struct {
		Episodes []unlistedBody `json:"episodes"`
	}{[]unlistedBody{}}
	for _, e := range eps {
		b := unlistedBody{ID: e.ID, Season: e.Season, Episode: e.Episode, Title: e.Title, Path: e.Path, Left: e.Left}
		if e.End > 0 {
			b.EpisodeEnd = &e.End
		}
		if e.Absolute > 0 {
			b.Absolute = &e.Absolute
		}
		body.Episodes = append(body.Episodes, b)
	}
	writeJSON(w, http.StatusOK, body)
}

// handleLeaveUnlisted is PUT /admin/items/{id}/unlisted (docs/04-api.md,
// section 8.4): episodes that the provider does not list are left as they
// are, or are put back on the review list. The answer names those that it
// changed, so that an Undo puts back those and no others.
func (s *Server) handleLeaveUnlisted(w http.ResponseWriter, r *http.Request) {
	id, ok := s.seriesOf(w, r)
	if !ok {
		return
	}
	var req struct {
		Left     *bool   `json:"left"`
		Episodes []int64 `json:"episodes"`
	}
	if !s.decode(w, r, &req) {
		return
	}
	if req.Left == nil {
		s.fail(w, r, http.StatusBadRequest, "bad_request", "left is true or false")
		return
	}
	ids, err := s.db.LeaveUnlisted(r.Context(), id, req.Episodes, *req.Left)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Episodes []int64 `json:"episodes"`
	}{ids})
}

// matchJSON is a match as an item's detail has it.
func matchJSON(m db.Match) matchBody {
	b := matchBody{State: m.State}
	if m.Confidence != 0 {
		b.Confidence = &m.Confidence
	}
	return b
}

// handleMatch is PUT /admin/items/{id}/match (docs/04-api.md, section
// 8.4): a film or a series matched by hand to a TMDB id, or left
// unmatched with provider none, kept by its folder; an episode without a
// number left as it is with none. An id that TMDB says it does not have is
// refused. Either builds the library again: a match, so that a series is
// numbered as it says and a film leaves the collection it was in, and
// leaving one unmatched, so that it is titled from its names. A match is
// fetched too. What the item has already changes nothing, and nothing is
// built.
func (s *Server) handleMatch(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r, "item")
	if !ok {
		return
	}
	var req matchRequest
	if !s.decode(w, r, &req) {
		return
	}
	c, err := s.db.Item(r.Context(), id, db.AllAccess())
	if errors.Is(err, db.ErrNotFound) {
		s.fail(w, r, http.StatusNotFound, "not_found", "no such item")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	switch req.Provider {
	case "none":
		req.Value = ""
	case "tmdb":
		if n, err := strconv.ParseUint(req.Value, 10, 32); err != nil || n == 0 || strconv.FormatUint(n, 10) != req.Value {
			s.fail(w, r, http.StatusBadRequest, "bad_request", "value is TMDB's id, a whole number")
			return
		}
	default:
		s.fail(w, r, http.StatusBadRequest, "bad_request", "provider is tmdb or none")
		return
	}
	switch req.Numbering {
	case "", "seasons", "absolute":
	default:
		s.fail(w, r, http.StatusBadRequest, "bad_request", "numbering is seasons or absolute")
		return
	}
	if (req.SeasonOffset != 0 || req.EpisodeOffset != 0 || req.Numbering != "") && (c.Type != "series" || req.Provider == "none") {
		s.fail(w, r, http.StatusBadRequest, "bad_request", "offsets and numbering are a series' match's")
		return
	}
	if req.SeasonOffset < -100 || req.SeasonOffset > 100 || req.EpisodeOffset < -10000 || req.EpisodeOffset > 10000 {
		s.fail(w, r, http.StatusBadRequest, "bad_request", "an offset is out of range")
		return
	}
	if req.Numbering == "absolute" && req.SeasonOffset < 0 {
		s.fail(w, r, http.StatusBadRequest, "bad_request", "a running count begins at season 1 or later: its season offset is not negative")
		return
	}
	o := db.Override{Provider: req.Provider, Value: req.Value, SeasonOffset: req.SeasonOffset,
		EpisodeOffset: req.EpisodeOffset, Numbering: req.Numbering}
	now, err := s.db.MatchNow(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		s.fail(w, r, http.StatusNotFound, "not_found", "no such item")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	switch dry, _, ok := flag(r.URL.Query(), "dry_run"); {
	case !ok:
		s.fail(w, r, http.StatusBadRequest, "bad_request", "dry_run is true or false")
		return
	case dry:
		same := now.Same(o)
		if same && now.Anime.Numbering != "" {
			// Nothing would change, so Anime-Lists goes on numbering it.
			o = now.Anime
			o.Provider, o.Value = req.Provider, req.Value
		}
		s.preview(w, r, c, o, !same)
		return
	}
	if now.Same(o) && c.Type != "episode" {
		s.matchDone(w, r, id, c.LibraryID, false, nil)
		return
	}
	if req.Provider == "tmdb" && !s.hasTitle(w, r, c.Type, req.Value) {
		return
	}
	changed, err := s.db.SetOverride(r.Context(), id, o, s.now().UnixMilli())
	s.matchDone(w, r, id, c.LibraryID, changed, err)
}

// hasTitle reports whether a match by hand to TMDB's id may be saved: it
// answers 400 where TMDB says that it has no film, or series, of that id,
// and lets the id through where TMDB cannot be asked, without a key or
// while it does not answer.
func (s *Server) hasTitle(w http.ResponseWriter, r *http.Request, typ, tmdbID string) bool {
	if s.matches == nil || (typ != "movie" && typ != "series") {
		return true
	}
	ctx, cancel := s.providerContext(r.Context())
	defer cancel()
	found, err := s.matches.Known(ctx, typ, tmdbID)
	if err != nil || found {
		return true
	}
	what := "film"
	if typ == "series" {
		what = "series"
	}
	s.fail(w, r, http.StatusBadRequest, "bad_request", "TMDB has no "+what+" of that id")
	return false
}

// providerContext bounds how long a JSON route waits on the provider,
// inside the route's own deadline, so that a slow provider is answered
// for and the connection is not closed under the client.
func (s *Server) providerContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, s.deadline*2/3)
}

// handleForgetMatch is DELETE /admin/items/{id}/match (docs/04-api.md,
// section 8.4): the match is forgotten, the item is unmatched, titled
// from its names again, and searched for.
func (s *Server) handleForgetMatch(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r, "item")
	if !ok {
		return
	}
	c, err := s.db.Item(r.Context(), id, db.AllAccess())
	if errors.Is(err, db.ErrNotFound) {
		s.fail(w, r, http.StatusNotFound, "not_found", "no such item")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.matchDone(w, r, id, c.LibraryID, true, s.db.ForgetMatch(r.Context(), id))
}

// matchDone answers a change of match with the item's match and whether
// it changed anything, and where it did, asks for its folder to be scanned and built again, which applies a match's
// numbering and titles from its names what lost its provider's. That build
// queues the fetch, or the search: one that ran before it would see the
// item as the old title (D86).
func (s *Server) matchDone(w http.ResponseWriter, r *http.Request, id, libraryID int64, changed bool, err error) {
	switch {
	case errors.Is(err, db.ErrNotFound):
		s.fail(w, r, http.StatusNotFound, "not_found", "no such item")
		return
	case errors.Is(err, db.ErrNotMatchable):
		s.fail(w, r, http.StatusBadRequest, "bad_request", "a film or a series is matched; an episode without a number is only left as it is")
		return
	case err != nil:
		s.internal(w, r, err)
		return
	}
	if s.scans != nil && changed {
		root, folder, err := s.db.ItemFolder(r.Context(), id)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		if root != 0 && folder != "" {
			s.scans.RequestFolders(root, []string{folder})
		} else {
			s.scans.Request(libraryID)
		}
	}
	m, err := s.db.MatchOf(r.Context(), id, db.AllAccess())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Match       matchBody         `json:"match"`
		ExternalIDs map[string]string `json:"external_ids"`
		Changed     bool              `json:"changed"`
	}{matchJSON(m), m.ExternalIDs, changed})
}

// previewSamples is the most samples a preview gives.
const previewSamples = 10

type previewSample struct {
	N       int     `json:"n"`
	File    string  `json:"file"`
	Season  *int    `json:"season"`
	Episode *int    `json:"episode"`
	Title   *string `json:"title"`
}

// preview answers PUT /admin/items/{id}/match?dry_run=true (docs/04-api.md,
// section 8.4; docs/06-library-and-metadata.md, section 6.7): how the
// series' files would map with the match given, writing nothing. It waits
// for the provider, as the search for candidates does: for the series'
// details and the seasons its files fall in, which go into the cache. With
// again, an answer that lacks a file's episode and is more than a day old
// is asked for again, as the fetch does after the match is saved; a match
// that the series has already is not fetched for, and shows what is known.
func (s *Server) preview(w http.ResponseWriter, r *http.Request, c db.Card, o db.Override, again bool) {
	if c.Type != "series" || o.Provider != "tmdb" {
		s.fail(w, r, http.StatusBadRequest, "bad_request", "a preview is of a series' match to a TMDB id")
		return
	}
	if !s.hasKey(w, r) {
		return
	}
	if s.matches == nil {
		s.fail(w, r, http.StatusBadGateway, "upstream", "this server has no metadata provider")
		return
	}
	root, key, err := s.db.FolderOf(r.Context(), c.ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	named, paths, err := library.AsNamed(r.Context(), s.db, c.LibraryID, root, key)
	if errors.Is(err, db.ErrNotFound) {
		s.fail(w, r, http.StatusNotFound, "not_found", "the series' folder makes no series now")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	// One bound over all the preview asks the provider for.
	ctx, cancel := s.providerContext(r.Context())
	defer cancel()
	counts, found, err := s.matches.SeasonCounts(ctx, o.Value, meta.Every)
	if err != nil {
		s.providerFailed(w, r, err)
		return
	}
	if !found {
		s.fail(w, r, http.StatusBadRequest, "bad_request", "TMDB has no series of that id")
		return
	}
	number := func() db.DesiredSeries {
		out := named
		out.Episodes = slices.Clone(named.Episodes)
		db.NumberSeries(&out, o, counts)
		return out
	}
	mapped := number()
	// All that is asked for again has a sixth of a JSON route's time
	// together, and what is read to count the files a third after it: a
	// provider that hangs then leaves the time to read what is at hand.
	asking, stop := context.WithTimeout(ctx, s.deadline/6)
	defer stop()
	if again && countsLack(mapped, o, counts) {
		if fresh, ok, err := s.matches.SeasonCounts(asking, o.Value, meta.Recheck); err == nil && ok {
			counts = fresh
			mapped = number()
		}
	}
	seasons := seasonTitles{matches: s.matches, tmdbID: o.Value, again: again, asking: asking, read: map[int]map[int]string{}, asked: map[int]bool{}}
	counting, done := context.WithTimeout(ctx, s.deadline/3)
	defer done()
	listed := seasons.listed(counting, mapped, counts)

	type row struct {
		n, season, episode int
		order              [2]int
		file               string
		mapped             bool
	}
	var rows []row
	for i, ep := range mapped.Episodes {
		was := named.Episodes[i]
		if was.Season == 0 || was.Unnumbered || len(ep.Files) == 0 {
			continue // specials and episodes without a number are not mapped by number
		}
		rw := row{n: ep.Absolute, season: ep.Season, episode: ep.Episode, file: path.Base(paths[ep.Files[0].ID]),
			order: [2]int{was.Season, was.Episode}}
		if ep.Absolute > 0 {
			rw.order = [2]int{0, ep.Absolute}
			_, _, rw.mapped = db.MapRunning(counts, ep.Absolute, o.SeasonOffset, o.EpisodeOffset)
		} else {
			// One whose number an offset would take below 1 is left where
			// it was, and is no episode of the provider's.
			stays := o.Numbering != "counted" && (was.Season+o.SeasonOffset < 1 || was.Episode+o.EpisodeOffset < 1)
			rw.mapped = !stays && listed(ep.Season, ep.Episode, ep.EpisodeEnd)
		}
		rows = append(rows, rw)
	}
	slices.SortFunc(rows, func(a, b row) int {
		return cmp.Or(cmp.Compare(a.order[0], b.order[0]), cmp.Compare(a.order[1], b.order[1]))
	})
	body := struct {
		Files    int             `json:"files"`
		Mapped   int             `json:"mapped"`
		Unmapped int             `json:"unmapped"`
		Samples  []previewSample `json:"samples"`
	}{Files: len(rows), Samples: []previewSample{}}
	// The first file, the first of each later season, the last.
	var picked []int
	seen := map[int]bool{}
	for i, rw := range rows {
		if rw.mapped {
			body.Mapped++
		}
		if i == 0 || (rw.mapped && !seen[rw.season]) {
			picked = append(picked, i)
		}
		if rw.mapped {
			seen[rw.season] = true
		}
	}
	body.Unmapped = body.Files - body.Mapped
	if n := len(rows); n > 0 && picked[len(picked)-1] != n-1 {
		picked = append(picked, n-1)
	}
	if len(picked) > previewSamples {
		picked = append(picked[:previewSamples-1], picked[len(picked)-1])
	}
	for _, i := range picked {
		rw := rows[i]
		sample := previewSample{N: rw.n, File: rw.file}
		if sample.N == 0 {
			sample.N = i + 1
		}
		if rw.mapped {
			season, episode := rw.season, rw.episode
			sample.Season, sample.Episode = &season, &episode
			// A running count takes the episode at its place in the season.
			at := func(t map[int]string) (string, bool) {
				if rw.n == 0 {
					title, ok := t[episode]
					return title, ok
				}
				if nums := slices.Sorted(maps.Keys(t)); episode >= 1 && episode <= len(nums) {
					return t[nums[episode-1]], true
				}
				return "", false
			}
			t, err := seasons.of(ctx, season, func(t map[int]string) bool { _, ok := at(t); return ok })
			if err != nil {
				s.providerFailed(w, r, err)
				return
			}
			if title, _ := at(t); title != "" {
				sample.Title = &title
			}
		}
		body.Samples = append(body.Samples, sample)
	}
	writeJSON(w, http.StatusOK, body)
}

// countsLack reports whether a series' files have an episode that the
// provider's counts have no place for: one of a running count past its
// last, or one in a season that they do not name.
func countsLack(series db.DesiredSeries, o db.Override, counts db.SeasonCounts) bool {
	return slices.ContainsFunc(series.Episodes, func(ep db.DesiredEpisode) bool {
		if ep.Absolute > 0 {
			_, _, ok := db.MapRunning(counts, ep.Absolute, o.SeasonOffset, o.EpisodeOffset)
			return !ok
		}
		return !ep.Unnumbered && ep.Season >= 1 && !slices.ContainsFunc(counts, func(c [2]int) bool { return c[0] == ep.Season })
	})
}

// seasonTitles are the seasons of a TMDB series that a preview has read:
// the titles of each one's episodes, by number.
type seasonTitles struct {
	matches Matches
	tmdbID  string
	again   bool            // whether one that lacks an episode is asked for again
	asking  context.Context // bounds what is asked for again
	read    map[int]map[int]string
	asked   map[int]bool // those asked for again
}

// of gives a season's titles, from the cache while younger than 30 days.
// One without what has looks for is asked for again once, where the answer
// is more than a day old; where that fails, the one at hand does.
func (t *seasonTitles) of(ctx context.Context, season int, has func(map[int]string) bool) (map[int]string, error) {
	if _, ok := t.read[season]; !ok {
		titles, err := t.matches.EpisodeTitles(ctx, t.tmdbID, season, meta.Every)
		if err != nil {
			return nil, err
		}
		t.read[season] = titles
	}
	if t.again && !t.asked[season] && !has(t.read[season]) {
		t.asked[season] = true
		if fresh, err := t.matches.EpisodeTitles(t.asking, t.tmdbID, season, meta.Recheck); err == nil {
			t.read[season] = fresh
		}
	}
	return t.read[season], nil
}

// listed returns whether TMDB lists an episode of a season, or any of
// those a file holds, as a fetch finds it (db.ApplySeason): by the
// season's own numbers, which may run on from the season before. The
// seasons that the files numbered by season fall in are read for it; where
// they cannot be, a season's numbers are taken to run from 1 to its count.
func (t *seasonTitles) listed(ctx context.Context, series db.DesiredSeries, counts db.SeasonCounts) func(season, first, end int) bool {
	held := map[int]int{}
	for _, c := range counts {
		held[c[0]] = c[1]
	}
	in := func(of map[int]string, first, end int) bool {
		for n := first; n <= max(first, end); n++ {
			if _, ok := of[n]; ok {
				return true
			}
		}
		return false
	}
	for _, ep := range series.Episodes {
		if ep.Absolute > 0 || ep.Unnumbered || ep.Season < 1 || held[ep.Season] == 0 {
			continue
		}
		if _, err := t.of(ctx, ep.Season, func(of map[int]string) bool { return in(of, ep.Episode, ep.EpisodeEnd) }); err != nil {
			break
		}
	}
	return func(season, first, end int) bool {
		if of, known := t.read[season]; known {
			return in(of, first, end)
		}
		return first <= held[season] && max(first, end) >= 1
	}
}
