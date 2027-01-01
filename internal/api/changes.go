// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"bufio"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/gureetk/runnel/internal/db"
)

// etag sets the ETag of what a request reads now, built from the server's
// instance, the change feed's epoch, where the change sequence stood at the
// last change to the catalogue and at the last to what is the user's alone,
// and the user (docs/04-api.md, section 1; D118), and extra, for what else
// the response depends on, and answers 304 when the request's If-None-Match
// holds it. The user's value was read with their token, and the catalogue's
// is read here, both before the response's data, so that a change made
// while the response is built moves the tag of the next request. It
// reports whether the handler is to go on.
//
// The epoch is in it because the values can come to the same again
// for other content, with the instance and the user the same: after a copy
// of the database was put back, or a stop that was not clean (D60). A tag
// from before then must not be answered 304. Every start makes an epoch
// (D73), so no tag from before a start is: that costs each page one answer
// in full.
func (s *Server) etag(w http.ResponseWriter, r *http.Request, extra string) bool {
	catalogue, err := s.db.CatalogueSeq(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return false
	}
	tag := s.tag(catalogue, callerOf(r.Context()), extra)
	h := w.Header()
	h.Set("ETag", tag)
	h.Set("Cache-Control", "private, no-cache")
	if etagMatches(r.Header.Get("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return false
	}
	return true
}

// tag is the weak ETag of what a caller reads while the catalogue last
// changed at a sequence value.
func (s *Server) tag(catalogue int64, c caller, extra string) string {
	instance := s.info.InstanceID
	if len(instance) > 8 {
		instance = instance[:8]
	}
	return `W/"` + instance + "-" + s.info.Epoch + "-" + strconv.FormatInt(catalogue, 10) + "-" +
		strconv.FormatInt(c.seq, 10) + "-" + strconv.FormatInt(c.user.ID, 10) + extra + `"`
}

// feedEpoch returns a person's change-feed epoch: the server's epoch alone
// while access_gen is 0, or "<epoch>.<gen>" when above 0 (D99).
func feedEpoch(base string, gen int64) string {
	if gen > 0 && base != "" {
		return base + "." + strconv.FormatInt(gen, 10)
	}
	return base
}

// vouchesFor reports whether a copy that names epoch, at since, carries on
// in this server's epoch for a user at access_gen gen: the base epoch is
// this server's own, or one that this server's carries on from at or below
// where that one's clean stop left the sequence (D73), and its ".gen"
// suffix matches gen (absent when gen is 0; D99). The epoch is any text,
// and is never a bad request: it is one the server vouches for, given once,
// or the copy starts again.
func (s *Server) vouchesFor(epoch []string, since, gen int64) bool {
	if s.info.Epoch == "" || len(epoch) != 1 {
		return false
	}
	base, suf, hasDot := strings.Cut(epoch[0], ".")
	if gen == 0 {
		if hasDot {
			return false
		}
	} else {
		if !hasDot || base == "" || suf != strconv.FormatInt(gen, 10) {
			return false
		}
	}
	if base == s.info.Epoch {
		return true
	}
	stopped, ok := s.info.CarriesOn[base]
	return ok && since <= stopped
}

// etagMatches compares the tags of an If-None-Match header with one tag,
// weakly, as a GET is compared.
func etagMatches(header, tag string) bool {
	want := strings.TrimPrefix(tag, "W/")
	for _, t := range strings.Split(header, ",") {
		t = strings.TrimSpace(t)
		if t == "*" || (t != "" && strings.TrimPrefix(t, "W/") == want) {
			return true
		}
	}
	return false
}

type changedStateBody struct {
	ItemID int64 `json:"item_id"`
	stateBody
	Seq int64 `json:"seq"`
}

type changedPrefsBody struct {
	SeriesID int64 `json:"series_id"`
	prefsBody
	Seq int64 `json:"seq"`
}

type changedSeasonPrefsBody struct {
	SeasonID int64 `json:"season_id"`
	prefsBody
	Seq int64 `json:"seq"`
}

type changedLibraryPrefsBody struct {
	LibraryID int64 `json:"library_id"`
	prefsBody
	Seq int64 `json:"seq"`
}

type changedListBody struct {
	ItemID   int64  `json:"item_id"`
	ListedAt *int64 `json:"listed_at"`
	Seq      int64  `json:"seq"`
}

type changedLibraryBody struct {
	ID        int64           `json:"id"`
	Name      string          `json:"name"`
	Kind      string          `json:"kind"`
	NewOnHome bool            `json:"new_on_home"`
	Roots     []rootStateBody `json:"roots"`
	Seq       int64           `json:"seq"`
}

// stream writes JSON to a response as it goes, and keeps the first error
// and a count of the rows written.
type stream struct {
	w    *bufio.Writer
	err  error
	rows int
}

func (st *stream) raw(s string) error {
	if st.err == nil {
		_, st.err = st.w.WriteString(s)
	}
	return st.err
}

func (st *stream) value(v any) error {
	if st.err != nil {
		return st.err
	}
	b, err := json.Marshal(v)
	if err != nil {
		st.err = err
		return err
	}
	_, st.err = st.w.Write(b)
	return st.err
}

// array writes "name":[…], calling each to write the elements with put.
func (st *stream) array(name string, each func(put func(any) error) error) error {
	st.raw(`,"` + name + `":[`)
	first := true
	err := each(func(v any) error {
		if !first {
			st.raw(",")
		}
		first = false
		st.rows++
		return st.value(v)
	})
	if err != nil && st.err == nil {
		st.err = err
	}
	return st.raw("]")
}

// handleChanges is GET /changes (docs/04-api.md, section 5): one page of
// what changed for the signed-in user, read in one read transaction and
// written as it is read, so that a page of a large library costs no more
// memory than a row at a time.
func (s *Server) handleChanges(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	for k := range q {
		if k != "since" && k != "epoch" && k != "limit" {
			s.fail(w, r, http.StatusBadRequest, "bad_request", "the parameters are since, epoch and limit")
			return
		}
	}
	since, limit := int64(0), 500
	if v := q.Get("since"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			s.fail(w, r, http.StatusBadRequest, "bad_request", "since is a sequence number, 0 for everything")
			return
		}
		since = n
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 2000 {
			s.fail(w, r, http.StatusBadRequest, "bad_request", "limit is 1 to 2000")
			return
		}
		limit = n
	}
	ctx := r.Context()
	// A copy carries on from since only when the server vouches for the
	// epoch it names and the user's access_gen read inside the page's own
	// read transaction; any other starts again, wherever the sequence
	// stands (D60, D99). From 0 there is nothing to carry on.
	var vouch func(gen int64) bool
	if since > 0 {
		vouch = func(gen int64) bool { return s.vouchesFor(q["epoch"], since, gen) }
	}
	page, err := s.db.Changes(ctx, callerOf(ctx).user.ID, since, limit, vouch)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	defer page.Close()
	libs, ids, err := page.Libraries(ctx)
	if err != nil {
		s.internal(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	st := &stream{w: bufio.NewWriterSize(w, 16<<10)}
	st.raw(`{"instance_id":`)
	st.value(s.info.InstanceID)
	st.raw(`,"epoch":`)
	st.value(feedEpoch(s.info.Epoch, page.AccessGen))
	st.raw(`,"since":` + strconv.FormatInt(page.Since, 10) + `,"upto":` + strconv.FormatInt(page.Upto, 10) +
		`,"latest":` + strconv.FormatInt(page.Latest, 10) + `,"reset":` + strconv.FormatBool(page.Reset))
	if page.Total >= 0 {
		// The first page of a copy made from nothing: how many items the
		// copy will hold, for a first sync's progress.
		st.raw(`,"total":{"items":` + strconv.Itoa(page.Total) + `}`)
	}
	st.array("items", func(put func(any) error) error {
		return page.Items(ctx, func(c db.Card) error { return put(cardJSON(c, personal{})) })
	})
	st.array("state", func(put func(any) error) error {
		return page.States(ctx, func(c db.ChangedState) error {
			return put(changedStateBody{ItemID: c.ItemID, stateBody: *stateJSON(c.State), Seq: c.Seq})
		})
	})
	st.array("prefs", func(put func(any) error) error {
		return page.Prefs(ctx, func(p db.ChangedPrefs) error {
			return put(changedPrefsBody{SeriesID: p.ID, prefsBody: prefsJSON(p.Prefs), Seq: p.Seq})
		})
	})
	// The other levels of a track choice have arrays of their own: a client
	// from before them reads every row of prefs as a series' (D110).
	st.array("season_prefs", func(put func(any) error) error {
		return page.SeasonPrefs(ctx, func(p db.ChangedPrefs) error {
			return put(changedSeasonPrefsBody{SeasonID: p.ID, prefsBody: prefsJSON(p.Prefs), Seq: p.Seq})
		})
	})
	st.array("library_prefs", func(put func(any) error) error {
		return page.LibraryPrefs(ctx, func(p db.ChangedPrefs) error {
			return put(changedLibraryPrefsBody{LibraryID: p.ID, prefsBody: prefsJSON(p.Prefs), Seq: p.Seq})
		})
	})
	st.array("list", func(put func(any) error) error {
		return page.List(ctx, func(l db.ChangedListing) error {
			return put(changedListBody{ItemID: l.ItemID, ListedAt: int64OrNil(l.ListedAt), Seq: l.Seq})
		})
	})
	st.array("deleted", func(put func(any) error) error {
		return page.Deleted(ctx, func(id int64) error { return put(id) })
	})
	st.array("libraries", func(put func(any) error) error {
		for _, l := range libs {
			b := changedLibraryBody{ID: l.ID, Name: l.Name, Kind: l.Kind, NewOnHome: l.NewOnHome, Roots: []rootStateBody{}, Seq: l.Seq}
			for _, root := range l.Roots {
				b.Roots = append(b.Roots, rootStateBody{ID: root.ID, Available: root.Available})
			}
			if err := put(b); err != nil {
				return err
			}
		}
		return nil
	})
	st.raw(`,"library_ids":`)
	st.value(ids)
	st.raw("}\n")
	if st.err == nil {
		st.err = st.w.Flush()
	}
	if st.err != nil {
		// The status is sent: a page cut short must not read as whole.
		s.log.Warn("changes: a page was cut short", "id", requestID(ctx), "err", st.err)
		panic(http.ErrAbortHandler)
	}
	s.synced(st.rows, page.Upto == page.Latest)
}

// freeAfterRows is how many rows of /changes are written before the end
// of a sync hands the memory it freed back to the system.
const freeAfterRows = 5000

// synced counts the rows /changes has written, and at the end of a sync,
// once they pass freeAfterRows, hands the memory freed back to the system,
// as a batch of scans does (docs/02-architecture.md, section 8).
func (s *Server) synced(rows int, ended bool) {
	s.changesMu.Lock()
	s.changesRows += rows
	free := ended && s.changesRows >= freeAfterRows
	if free {
		s.changesRows = 0
	}
	s.changesMu.Unlock()
	if free {
		db.FreeMemory()
	}
}
