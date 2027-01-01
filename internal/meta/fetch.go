// SPDX-License-Identifier: GPL-3.0-or-later

package meta

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/meta/tmdb"
	"github.com/gureetk/runnel/internal/parse"
	"github.com/gureetk/runnel/internal/tasks"
)

// How old an answer may be before a fetch asks the provider again: a
// series that still airs is fetched weekly, everything else every 30 days
// (docs/06-library-and-metadata.md, section 6.3). An item's refresh always
// asks.
const (
	Every  = 30 * 24 * time.Hour
	Airing = 7 * 24 * time.Hour
)

// Recheck is how old an answer may be that says that the provider does not
// list an episode nobody has asked about: an older one is asked for again,
// since the file may have come because the episode did (section 6.8 there).
const Recheck = 24 * time.Hour

// badKeyPause is how long fetching waits after the provider refused the
// key, unless a new key is set first.
const badKeyPause = time.Hour

// Provider is the metadata provider's client, as fetching uses it.
type Provider interface {
	Get(ctx context.Context, path string, q url.Values, maxAge time.Duration) (db.Cached, error)
}

// Fetcher fetches the metadata of matched films and series, with their
// seasons, and writes it onto them: the background work of kind fetch
// (section 9 there).
type Fetcher struct {
	db       *db.DB
	provider Provider
	key      tmdb.KeySource
	log      *slog.Logger
	now      func() time.Time
	// Locale is the language and the country that metadata is fetched in.
	Locale tmdb.Locale
	// Queued, when set, is called after fetches were queued; Resume ends
	// a pause of the fetches, after a new key was set.
	Queued, Resume func()
	// Images, when set, is asked for the provider's images of what was
	// fetched (docs/06-library-and-metadata.md, section 8).
	Images interface {
		Want(ctx context.Context, libraryID, itemID int64, kind, ref string, of ...db.Title) error
	}
	// Match, when set, searches for what has no match: whatever queues
	// fetches queues searches too, and an item's refresh searches again
	// for an item that has no match (section 6.2 there).
	Match *Matcher
	// Remap, when set, builds a series' folder again, after the season
	// counts that map its running count changed.
	Remap func(ctx context.Context, libraryID, seriesID int64) error
}

// want asks for an item's provider image of a kind. of is the title it
// was fetched for, where that can change.
func (f *Fetcher) want(ctx context.Context, libraryID, itemID int64, kind, ref string, of ...db.Title) error {
	if f.Images == nil || itemID == 0 {
		return nil
	}
	return f.Images.Want(ctx, libraryID, itemID, kind, ref, of...)
}

// NewFetcher makes the fetcher, which asks p with the key that key gives.
func NewFetcher(d *db.DB, p Provider, key tmdb.KeySource, log *slog.Logger) *Fetcher {
	return &Fetcher{db: d, provider: p, key: key, log: log, now: time.Now}
}

// Kind is the fetcher's kind of background work: two at once, which share
// the provider's two requests at once. It waits on the provider, so it
// goes on while a playback starts (docs/06-library-and-metadata.md,
// section 9).
func (f *Fetcher) Kind() tasks.Kind {
	return tasks.Kind{Name: "fetch", Limit: tmdb.Slots, Network: true, Run: f.run}
}

// Queue queues a fetch for every film and series of a library, or of
// every library with 0, that needs one: never fetched, or past its age
// (db.QueueFetches), and with a matcher a search for every one that needs
// one. again queues what failed too, as the nightly round and a library's
// refresh do. Without a key it queues nothing. It returns how many
// fetches it queued.
func (f *Fetcher) Queue(ctx context.Context, libraryID int64, again bool) (int, error) {
	if key, err := f.key(ctx); err != nil || key == "" {
		return 0, err
	}
	n, err := f.db.QueueFetches(ctx, libraryID, Every.Milliseconds(), Airing.Milliseconds(), again, f.now().UnixMilli())
	if err == nil && n > 0 && f.Queued != nil {
		f.Queued()
	}
	if err == nil && f.Match != nil {
		_, err = f.Match.Queue(ctx, libraryID, again)
	}
	return n, err
}

// Fetch queues the fetch of one film or series, as a new match asks: it
// reads what the cache holds while young enough.
func (f *Fetcher) Fetch(ctx context.Context, itemID, libraryID int64) {
	if err := f.db.QueueFetch(ctx, itemID, libraryID, false, f.now().UnixMilli()); err != nil {
		if ctx.Err() == nil {
			f.log.Error("cannot queue a fetch", "item", itemID, "err", err)
		}
		return
	}
	if f.Queued != nil {
		f.Queued()
	}
}

// Built is told that a library's items were built: a film that went may
// leave a collection with one film, which goes, whether or not a key is
// set; then what needs metadata is queued.
func (f *Fetcher) Built(ctx context.Context, libraryID int64) error {
	if err := f.Collections(ctx, libraryID, nil, nil); err != nil {
		return err
	}
	_, err := f.Queue(ctx, libraryID, false)
	return err
}

// Refresh queues the fetch of one film or series that asks the provider
// again, whatever the age of what it has.
func (f *Fetcher) Refresh(ctx context.Context, itemID, libraryID int64) error {
	if err := f.db.QueueFetch(ctx, itemID, libraryID, true, f.now().UnixMilli()); err != nil {
		return err
	}
	if f.Match != nil {
		if err := f.Match.Refresh(ctx, itemID, libraryID); err != nil {
			return err
		}
	}
	if f.Queued != nil {
		f.Queued()
	}
	return nil
}

// KeySet is told that a new metadata key was set: everything that waits
// for metadata is queued, what failed too, and a pause that the old key's
// refusal began ends.
func (f *Fetcher) KeySet(ctx context.Context) {
	if _, err := f.Queue(ctx, 0, true); err != nil {
		f.log.Error("cannot queue fetches after a new metadata key", "err", err)
	}
	if f.Resume != nil {
		f.Resume()
	}
}

type fetchPayload struct {
	Force bool `json:"force"`
}

// run fetches one item. What the provider cannot be asked for now pauses
// the kind: a provider that asked to wait, or a key it refuses. Without a
// key there is nothing to do: setting one queues the fetches again.
func (f *Fetcher) run(ctx context.Context, t db.Task) error {
	var p fetchPayload
	if t.Payload != "" {
		if err := json.Unmarshal([]byte(t.Payload), &p); err != nil {
			return fmt.Errorf("fetch task: %w", err)
		}
	}
	err := f.fetch(ctx, db.ItemOfKey(t.Key), p.Force)
	switch {
	case errors.Is(err, db.ErrMatchChanged):
		// Matched to another title while it was fetched: nothing of the
		// old one was written, and it is fetched as it is now.
		return tasks.Again
	case errors.Is(err, tmdb.ErrNoKey):
		return nil
	case errors.Is(err, tmdb.ErrBadKey):
		return &tasks.Pause{Err: err, For: badKeyPause}
	}
	return tmdb.AsPause(err, f.now())
}

// note is why an item is on the review list, as match_note holds it. At
// is when the provider said it, in Unix milliseconds: a build leaves the
// item there while that is recent (db.nameIDs).
type note struct {
	Reason   string `json:"reason"`
	Provider string `json:"provider"`
	Value    string `json:"value"`
	At       int64  `json:"at"`
}

func (n note) String() string { b, _ := json.Marshal(n); return string(b) }

// fetch reads a film's or a series' details, and a series' seasons, from
// the provider, or from its cache while young enough, and writes them onto
// the item.
func (f *Fetcher) fetch(ctx context.Context, id int64, force bool) error {
	target, err := f.db.FetchTargetOf(ctx, id)
	if errors.Is(err, db.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if target.Type == "collection" {
		return f.fetchCollection(ctx, target, force)
	}
	if (target.Type != "movie" && target.Type != "series") || (target.MatchState != "matched" && target.MatchState != "manual") {
		return nil
	}
	tmdbID := target.IDs["tmdb"]
	if tmdbID == "" {
		if tmdbID, err = f.find(ctx, target); err != nil || tmdbID == "" {
			return err
		}
	}
	// What is fetched from here is written only while the item is still
	// the title that is asked for: it can be matched to another while the
	// provider answers.
	of := db.Title{Item: id, Provider: "tmdb", ID: tmdbID}
	age := Every
	if target.Airing {
		age = Airing
	}
	if force {
		age = 0
	}
	path, query := tmdb.MoviePath(tmdbID), tmdb.MovieQuery()
	if target.Type == "series" {
		path, query = tmdb.SeriesPath(tmdbID), tmdb.SeriesQuery()
	}
	ans, err := f.provider.Get(ctx, path, f.Locale.Of(query), age)
	if err != nil {
		return err
	}
	if ans.Status == http.StatusNotFound {
		f.log.Info("TMDB has no title of an item's id; it is on the review list", "item", id, "tmdb", tmdbID)
		return f.db.MarkReview(ctx, id, note{Reason: "id_not_found", Provider: "tmdb", Value: tmdbID, At: f.now().UnixMilli()}.String(), of)
	}
	now := f.now().UnixMilli()
	if target.Type == "movie" {
		var m tmdb.Movie
		if err := json.Unmarshal(ans.Body, &m); err != nil {
			return fmt.Errorf("fetch: TMDB's details of film %s: %w", tmdbID, err)
		}
		if err := f.fillMovie(ctx, tmdbID, &m, age); err != nil {
			return err
		}
		if err := f.db.ApplyMetadata(ctx, id, filmMetadata(m, f.Locale.Country()), now, of); err != nil {
			return err
		}
		if err := f.applyCredits(ctx, id, filmCredits(m.Credits), of); err != nil {
			return err
		}
		if err := f.wantAll(ctx, target.LibraryID, id, m.PosterPath, m.BackdropPath, m.Images.Logo(f.Locale.Language()), of); err != nil {
			return err
		}
		// Only the collections the film named before and names now
		// can change.
		refs, names := []string{}, map[string]string{}
		if was := target.IDs["tmdb_collection"]; was != "" {
			refs = append(refs, was)
		}
		if m.Collection != nil && m.Collection.ID != 0 {
			ref := strconv.Itoa(m.Collection.ID)
			names[ref] = strings.TrimSpace(m.Collection.Name)
			if !slices.Contains(refs, ref) {
				refs = append(refs, ref)
			}
		}
		return f.Collections(ctx, target.LibraryID, refs, names)
	}
	var s tmdb.Series
	if err := json.Unmarshal(ans.Body, &s); err != nil {
		return fmt.Errorf("fetch: TMDB's details of series %s: %w", tmdbID, err)
	}
	// A file often comes because its episode did, so an answer that lacks an
	// episode not asked about yet, and that may be older than it, is asked
	// for again (section 6.8 there). Where that fails, the one at hand is
	// written all the same, and what it lacks is left to be asked about
	// later: the run is tried again, as for a season that fails.
	// A season that TMDB fails on does not keep another from being asked
	// for again; a TMDB that answers nothing does.
	var failed error
	silent := false
	recheck := func(fetched int64, lacks func() (bool, error), again func() error) (stale bool, err error) {
		if f.now().UnixMilli()-fetched <= Recheck.Milliseconds() {
			return false, nil
		}
		if lacking, err := lacks(); err != nil || !lacking {
			return false, err
		}
		if silent {
			return true, nil
		}
		err = again()
		if down := (*tmdb.UpstreamError)(nil); err != nil && (!errors.As(err, &down) || down.Away) {
			silent = true
		}
		failed = errors.Join(failed, err)
		return err != nil, ctx.Err()
	}
	oldDetails, err := recheck(ans.FetchedAt, func() (bool, error) { return f.db.SeriesLacks(ctx, id, s.Counts()) }, func() error {
		ans, err := f.provider.Get(ctx, path, f.Locale.Of(query), Recheck)
		if err != nil || ans.Status != http.StatusOK {
			return err
		}
		var fresh tmdb.Series
		if err := json.Unmarshal(ans.Body, &fresh); err != nil {
			return &tmdb.UpstreamError{Msg: fmt.Sprintf("details of series %s: %v", tmdbID, err)}
		}
		s = fresh
		return nil
	})
	if err != nil {
		return err
	}
	if err := f.fillSeries(ctx, tmdbID, &s, age); err != nil {
		return err
	}
	// The ids that the answer gives are written with it: the guard is the
	// TMDB id, which they never change.
	if err := f.db.ApplyMetadata(ctx, id, seriesMetadata(s, f.Locale.Country()), now, of); err != nil {
		return err
	}
	credits := s.AggregateCredits
	if credits == nil {
		// An answer without them: they are asked by themselves.
		ans, err := f.provider.Get(ctx, tmdb.AggregateCreditsPath(tmdbID), f.Locale.Of(tmdb.AggregateCreditsQuery()), age)
		if err != nil {
			return err
		}
		credits = &tmdb.AggregateCredits{}
		if ans.Status == http.StatusOK {
			if err := json.Unmarshal(ans.Body, credits); err != nil {
				return fmt.Errorf("fetch: TMDB's credits of series %s: %w", tmdbID, err)
			}
		}
	}
	if err := f.applyCredits(ctx, id, seriesCredits(s, *credits), of); err != nil {
		return err
	}
	if err := f.wantAll(ctx, target.LibraryID, id, s.PosterPath, s.BackdropPath, s.Images.Logo(f.Locale.Language()), of); err != nil {
		return err
	}
	// A running count is mapped to the provider's seasons by counting
	// (section 6.5 there): new counts build its folder again, which maps
	// its episodes into seasons, and those seasons are then fetched. So do
	// new counts that a series numbered by season runs past: without
	// season folders it is one running count (section 5 there). And so do
	// the first counts of a series with an AniDB id, which the anime files
	// have just matched: a build numbers it by its Anime-Lists entry.
	counts := s.Counts()
	changed, err := f.db.SetSeasonCounts(ctx, id, counts, of)
	if err != nil {
		return err
	}
	remap := changed && (target.Numbering == "absolute" || target.IDs["anidb"] != "")
	if changed && !remap {
		if remap, err = f.db.RunsPast(ctx, id, counts); err != nil {
			return err
		}
	}
	if remap && f.Remap != nil {
		if err := f.Remap(ctx, target.LibraryID, id); err != nil {
			return err
		}
		if target, err = f.db.FetchTargetOf(ctx, id); err != nil {
			return err
		}
	}
	read := map[int]db.SeasonMetadata{} // the seasons read, by number
	missed := map[int]error{}           // and those that TMDB failed on
	decimals, err := f.db.Decimals(ctx, id)
	if err != nil {
		return err
	}
	// A decimal without a place may be of a build from before places were
	// kept: its folder is built once more to see.
	if !remap && f.Remap != nil && slices.ContainsFunc(decimals, func(d db.Decimal) bool { return d.Unplaced && !d.Asked }) {
		if err := f.Remap(ctx, target.LibraryID, id); err != nil {
			return err
		}
		if target, err = f.db.FetchTargetOf(ctx, id); err != nil {
			return err
		}
		if decimals, err = f.db.Decimals(ctx, id); err != nil {
			return err
		}
	}
	last := 0
	if s.LastEpisode != nil {
		last = s.LastEpisode.Season
	}
	// A season that TMDB fails on holds none of the others up. When TMDB
	// cannot be reached, the rest is not tried.
	for _, n := range target.Seasons {
		if !s.HasSeason(n) {
			// The provider lists no such season: the season and its
			// episodes keep their titles until the series' next refresh.
			if _, err := f.db.ApplySeason(ctx, id, db.SeasonMetadata{Number: n, Old: oldDetails}, parse.SortTitle, now, of); err != nil {
				return err
			}
			continue
		}
		seasonAge := Every
		if s.Airing() && (n >= last || (n == 0 && len(decimals) > 0)) {
			seasonAge = Airing
		}
		if force {
			seasonAge = 0
		}
		se, fetched, err := f.season(ctx, tmdbID, n, seasonAge)
		if down := (*tmdb.UpstreamError)(nil); errors.As(err, &down) && !down.Away {
			failed, missed[n] = errors.Join(failed, err), err
			continue
		} else if err != nil {
			return errors.Join(err, failed)
		}
		m := seasonMetadata(n, se)
		oldSeason, err := recheck(fetched, func() (bool, error) { return f.db.SeasonLacks(ctx, id, n, m.Episodes) }, func() error {
			fresh, _, err := f.season(ctx, tmdbID, n, Recheck)
			if err == nil {
				se, m = fresh, seasonMetadata(n, fresh)
			}
			return err
		})
		if err != nil {
			return err
		}
		m.Old = oldDetails || oldSeason
		read[n] = m
		written, err := f.db.ApplySeason(ctx, id, m, parse.SortTitle, now, of)
		if err != nil {
			return err
		}
		if err := f.want(ctx, target.LibraryID, written.SeasonID, "poster", se.PosterPath, of); err != nil {
			return err
		}
		for _, ep := range slices.Sorted(maps.Keys(written.Stills)) {
			if err := f.want(ctx, target.LibraryID, ep, "thumb", written.Stills[ep], of); err != nil {
				return err
			}
		}
	}
	if len(decimals) == 0 {
		return failed
	}
	rebuild, err := f.decimals(ctx, target.LibraryID, decimals, func(n int) (db.SeasonMetadata, error) {
		if err := missed[n]; err != nil {
			return db.SeasonMetadata{}, err
		}
		m, ok := read[n]
		if ok || !s.HasSeason(n) {
			return m, nil
		}
		seasonAge := Every
		switch {
		case force:
			seasonAge = 0
		case s.Airing():
			seasonAge = Airing
		}
		se, _, err := f.season(ctx, tmdbID, n, seasonAge)
		if err == nil {
			read[n] = seasonMetadata(n, se)
		}
		return read[n], err
	}, now, of)
	if err == nil && rebuild && f.Remap != nil {
		err = f.Remap(ctx, target.LibraryID, id)
	}
	if err != nil && !errors.Is(failed, err) {
		failed = errors.Join(failed, err)
	}
	return failed
}

// season asks for a season of a series, and says when the provider gave it;
// one that the provider does not have is empty.
func (f *Fetcher) season(ctx context.Context, tmdbID string, n int, age time.Duration) (se tmdb.Season, fetched int64, err error) {
	ans, err := f.provider.Get(ctx, tmdb.SeasonPath(tmdbID, n), f.Locale.Of(tmdb.SeasonQuery()), age)
	if err != nil || ans.Status != http.StatusOK {
		return se, ans.FetchedAt, err
	}
	if err := json.Unmarshal(ans.Body, &se); err != nil {
		return se, ans.FetchedAt, &tmdb.UpstreamError{Msg: fmt.Sprintf("season %d of series %s: %v", n, tmdbID, err)}
	}
	return se, ans.FetchedAt, fillSeason(ctx, f.provider, f.Locale, tmdbID, n, &se, age)
}

// Collections makes a library's collections what its films say
// (db.SyncCollections), after a film's fetch and after a build, and
// queues the fetch of each one it made: its title, overview and artwork
// (docs/06-library-and-metadata.md, section 6.6). refs, when not nil,
// are the only provider collections counted; names are the provider's
// names of collections a fetch has just read.
func (f *Fetcher) Collections(ctx context.Context, libraryID int64, refs []string, names map[string]string) error {
	made, err := f.db.SyncCollections(ctx, libraryID, refs, names, parse.SortTitle, f.now().UnixMilli())
	if err != nil {
		return err
	}
	for _, id := range made {
		if err := f.db.QueueFetch(ctx, id, libraryID, false, f.now().UnixMilli()); err != nil {
			return err
		}
	}
	if len(made) > 0 && f.Queued != nil {
		f.Queued()
	}
	return nil
}

// applyCredits keeps an item's credits, each photo with the key it is
// served by.
func (f *Fetcher) applyCredits(ctx context.Context, id int64, credits []db.CreditIn, of ...db.Title) error {
	for i := range credits {
		c := &credits[i]
		if c.PhotoRef == "" {
			continue
		}
		key, err := f.db.ImageKey(ctx, "tmdb:"+c.PhotoRef)
		if err != nil {
			return err
		}
		c.PhotoKey = key
	}
	return f.db.ApplyCredits(ctx, id, "tmdb", credits, of...)
}

// fetchCollection reads a collection's details, its title, overview,
// poster and backdrop. A collection TMDB has not keeps the name it was
// made with.
func (f *Fetcher) fetchCollection(ctx context.Context, target db.FetchTarget, force bool) error {
	ref := target.IDs["tmdb_collection"]
	if ref == "" {
		return nil
	}
	age := Every
	if force {
		age = 0
	}
	ans, err := f.provider.Get(ctx, tmdb.CollectionPath(ref), f.Locale.Of(tmdb.CollectionQuery()), age)
	if err != nil {
		return err
	}
	now := f.now().UnixMilli()
	if ans.Status == http.StatusNotFound {
		return f.db.ApplyMetadata(ctx, target.ID, db.Metadata{}, now)
	}
	var c tmdb.Collection
	if err := json.Unmarshal(ans.Body, &c); err != nil {
		return fmt.Errorf("fetch: TMDB's details of collection %s: %w", ref, err)
	}
	if err := f.fillCollection(ctx, ref, &c, age); err != nil {
		return err
	}
	title := strings.TrimSpace(c.Name)
	if err := f.db.ApplyMetadata(ctx, target.ID, db.Metadata{Title: title, SortTitle: parse.SortTitle(title), Overview: c.Overview}, now); err != nil {
		return err
	}
	return f.wantAll(ctx, target.LibraryID, target.ID, c.PosterPath, c.BackdropPath, "")
}

// wantAll asks for a film's or a series' poster, backdrop and logo.
func (f *Fetcher) wantAll(ctx context.Context, libraryID, id int64, poster, backdrop, logo string, of ...db.Title) error {
	for _, im := range [][2]string{{"poster", poster}, {"backdrop", backdrop}, {"logo", logo}} {
		if err := f.want(ctx, libraryID, id, im[0], im[1], of...); err != nil {
			return err
		}
	}
	return nil
}

// Again queues the fetch of the films and series that the items given
// are, or belong to, reading what the cache holds: after their local
// images went, the provider's take their place.
func (f *Fetcher) Again(ctx context.Context, items []int64) {
	if key, err := f.key(ctx); err != nil || key == "" {
		return
	}
	queued := false
	for _, id := range items {
		owner, lib, err := f.db.FetchOwner(ctx, id)
		if err == nil && owner != 0 {
			err = f.db.QueueFetch(ctx, owner, lib, false, f.now().UnixMilli())
			queued = true
		}
		if err != nil && !errors.Is(err, db.ErrNotFound) && ctx.Err() == nil {
			f.log.Error("cannot queue a fetch after a local image went", "item", id, "err", err)
		}
	}
	if queued && f.Queued != nil {
		f.Queued()
	}
}

// find asks the provider for its title of the item's IMDb or TheTVDB id,
// keeps its id, and returns it. An item whose ids find nothing goes on the
// review list, and "" is returned.
func (f *Fetcher) find(ctx context.Context, t db.FetchTarget) (string, error) {
	for _, src := range []struct{ provider, source string }{{"imdb", "imdb_id"}, {"tvdb", "tvdb_id"}} {
		v := t.IDs[src.provider]
		if v == "" {
			continue
		}
		ans, err := f.provider.Get(ctx, tmdb.FindPath(v), tmdb.FindQuery(src.source), Every)
		if err != nil {
			return "", err
		}
		var found tmdb.Found
		if ans.Status == http.StatusOK {
			if err := json.Unmarshal(ans.Body, &found); err != nil {
				return "", fmt.Errorf("fetch: TMDB's answer for %s %s: %w", src.provider, v, err)
			}
		}
		id := 0
		if t.Type == "movie" && len(found.Movies) > 0 {
			id = found.Movies[0].ID
		} else if t.Type == "series" && len(found.Series) > 0 {
			id = found.Series[0].ID
		}
		if id != 0 {
			tmdbID := strconv.Itoa(id)
			return tmdbID, f.db.SetMatchID(ctx, t.ID, "tmdb", tmdbID, db.Title{Item: t.ID, Provider: src.provider, ID: v})
		}
	}
	var n note
	for _, p := range []string{"imdb", "tvdb"} {
		if v := t.IDs[p]; v != "" {
			n = note{Reason: "id_not_found", Provider: p, Value: v, At: f.now().UnixMilli()}
			break
		}
	}
	if n.Reason == "" {
		// Matched without an id any provider is asked by: nothing to do.
		return "", nil
	}
	f.log.Info("TMDB finds no title for an item's id; it is on the review list", "item", t.ID, "provider", n.Provider, "id", n.Value)
	return "", f.db.MarkReview(ctx, t.ID, n.String(), db.Title{Item: t.ID, Provider: n.Provider, ID: n.Value})
}

// rating is TMDB's average of its users' votes, to one decimal, or 0 when
// nobody has voted.
func rating(avg float64, votes int) float64 {
	if votes == 0 {
		return 0
	}
	return math.Round(avg*10) / 10
}

func names(ns []tmdb.Named) []string {
	out := make([]string, 0, len(ns))
	for _, n := range ns {
		if n.Name != "" {
			out = append(out, n.Name)
		}
	}
	return out
}

func filmMetadata(m tmdb.Movie, country string) db.Metadata {
	ids := map[string]string{}
	if v := cmp.Or(m.ExternalIDs.ImdbID, m.ImdbID); v != "" {
		ids["imdb"] = v
	}
	// The collection it belongs to, or none: "" takes an earlier one away.
	ids["tmdb_collection"] = ""
	if m.Collection != nil && m.Collection.ID != 0 {
		ids["tmdb_collection"] = strconv.Itoa(m.Collection.ID)
	}
	return db.Metadata{Title: strings.TrimSpace(m.Title), SortTitle: parse.SortTitle(strings.TrimSpace(m.Title)),
		OriginalTitle: m.OriginalTitle, Overview: m.Overview, Date: m.ReleaseDate,
		RuntimeMS: int64(m.Runtime) * 60000, Rating: rating(m.VoteAverage, m.VoteCount),
		ContentRating: m.Certification(country), Genres: names(m.Genres), IDs: ids}
}

func seriesMetadata(s tmdb.Series, country string) db.Metadata {
	ids := map[string]string{}
	if s.ExternalIDs.ImdbID != "" {
		ids["imdb"] = s.ExternalIDs.ImdbID
	}
	if s.ExternalIDs.TvdbID != 0 {
		ids["tvdb"] = strconv.Itoa(s.ExternalIDs.TvdbID)
	}
	var runtime int64
	if len(s.EpisodeRunTime) > 0 {
		runtime = int64(s.EpisodeRunTime[0]) * 60000
	}
	title := strings.TrimSpace(s.Name)
	return db.Metadata{Title: title, SortTitle: parse.SortTitle(title), OriginalTitle: s.OriginalName, Overview: s.Overview,
		Date: s.FirstAirDate, RuntimeMS: runtime, Rating: rating(s.VoteAverage, s.VoteCount),
		ContentRating: s.Certification(country), Genres: names(s.Genres), Aliases: aliasesOf(s), IDs: ids, Airing: s.Airing()}
}

func aliasesOf(s tmdb.Series) []string {
	var out []string
	for _, a := range s.AlternativeTitles.Results {
		if a.Title != "" {
			out = append(out, a.Title)
		}
	}
	return out
}

func seasonMetadata(n int, s tmdb.Season) db.SeasonMetadata {
	out := db.SeasonMetadata{Number: n, Title: strings.TrimSpace(s.Name), Overview: s.Overview, Date: s.AirDate}
	for _, e := range s.Episodes {
		out.Episodes = append(out.Episodes, db.EpisodeMetadata{Number: e.Number, Title: strings.TrimSpace(e.Name),
			Overview: e.Overview, Date: e.AirDate, RuntimeMS: int64(e.Runtime) * 60000, Rating: rating(e.VoteAverage, e.VoteCount),
			Still: e.StillPath})
	}
	return out
}
