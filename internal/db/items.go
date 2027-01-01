// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gureetk/runnel/internal/fold"
)

// LibraryFile is a video file of a library, as item building reads it.
type LibraryFile struct {
	ID      int64
	RootID  int64
	RelPath string
	// What dates a home video and gives its runtime (VideoDate): the
	// container's creation_time in ms or 0, the file's modification time,
	// and its duration in ms or 0, until it is probed.
	CreatedAt, MtimeNS, DurationMS int64
	// MissingSince is when a file that is not there now went missing, in
	// ms, and 0 for one that is there. A missing file plays its item until
	// its row goes, and counts for less when grouping folders are read
	// (docs/06-library-and-metadata.md, section 4.9).
	MissingSince int64
}

// libraryFileColumns are what LibraryFile is read from, for the alias f.
const libraryFileColumns = `f.id, f.root_id, f.rel_path, COALESCE(f.created_at, 0), f.mtime_ns, COALESCE(f.duration_ms, 0),
	COALESCE(f.missing_since, 0)`

func scanLibraryFiles(rows *sql.Rows) ([]LibraryFile, error) {
	defer rows.Close()
	var out []LibraryFile
	for rows.Next() {
		var f LibraryFile
		if err := rows.Scan(&f.ID, &f.RootID, &f.RelPath, &f.CreatedAt, &f.MtimeNS, &f.DurationMS, &f.MissingSince); err != nil {
			return nil, fmt.Errorf("db: read files: %w", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// LibraryFiles lists the video files of a library, extras left out,
// missing ones included: a missing file still plays its item, shown as
// unavailable, until its row goes.
func (d *DB) LibraryFiles(ctx context.Context, libraryID int64) ([]LibraryFile, error) {
	rows, err := d.r.QueryContext(ctx,
		`SELECT `+libraryFileColumns+` FROM files f JOIN roots r ON r.id = f.root_id
		 WHERE r.library_id = ? AND f.kind = 'video' ORDER BY f.id`, libraryID)
	if err != nil {
		return nil, fmt.Errorf("db: read files: %w", err)
	}
	return scanLibraryFiles(rows)
}

// FilmsPlaying is the films that play any of the files given, each with
// every file it plays.
func (d *DB) FilmsPlaying(ctx context.Context, files []int64) (map[int64][]int64, error) {
	list, err := json.Marshal(files)
	if err != nil {
		return nil, err
	}
	rows, err := d.r.QueryContext(ctx, filmsPlaying+` ORDER BY l.item_id, l.file_id`, string(list))
	if err != nil {
		return nil, fmt.Errorf("db: read the films that play files: %w", err)
	}
	return scanFilmsPlaying(rows)
}

// filmsPlaying is FilmsPlaying's query, without its order.
const filmsPlaying = `SELECT l.item_id, l.file_id FROM item_files l JOIN items i ON i.id = l.item_id
	WHERE i.type = 'movie' AND i.gone_since IS NULL
	AND l.item_id IN (SELECT item_id FROM item_files WHERE file_id IN (SELECT value FROM json_each(?)))`

func scanFilmsPlaying(rows *sql.Rows) (map[int64][]int64, error) {
	defer rows.Close()
	out := map[int64][]int64{}
	for rows.Next() {
		var item, file int64
		if err := rows.Scan(&item, &file); err != nil {
			return nil, fmt.Errorf("db: read the films that play files: %w", err)
		}
		out[item] = append(out[item], file)
	}
	return out, rows.Err()
}

// DesiredFile is a file of an item, and how it plays the item.
type DesiredFile struct {
	ID    int64
	Label string // the version's label: "" for the main version, or when there is one version
	Part  int    // 0 for the whole item; 1 to n for the parts, in order
}

// DesiredFilm is a film item as its files say it should be, or a home
// video (Video), which its one file makes, keyed by its path.
type DesiredFilm struct {
	RootID int64
	Key    string // path_key: the folder, or the lone file
	Title  string
	Year   int
	// A home video (D49) is dated by its file, and runs as long as it:
	// Date is YYYY-MM-DD, as VideoDate gives it.
	Video     bool
	Date      string
	RuntimeMS int64
	// IDs are the providers' ids that its folder's or its files' names
	// carry (docs/06-library-and-metadata.md, section 4.5).
	IDs   map[string]string
	Files []DesiredFile
	// Stray is a title whose folder, in a grouping folder, fits none of
	// its rules (D59): it is a title of its own, on the review list.
	Stray bool
}

// DesiredSeries is a series item and its episodes, as its files say. Its
// season items are made from the episodes' seasons.
type DesiredSeries struct {
	RootID   int64
	Key      string
	Title    string
	Year     int
	Absolute bool // numbered in one running count
	// Loose is a series none of whose files sits in a season folder of
	// season 1 or up: its numbers without a season token can be one
	// running count by the provider's counts too (NumberSeries).
	Loose bool
	// IDs are the providers' ids that its folder's name carries.
	IDs      map[string]string
	Episodes []DesiredEpisode
	Stray    bool // as a film's
}

// DesiredEpisode is one episode of a series.
type DesiredEpisode struct {
	Season, Episode, EpisodeEnd int
	// Absolute is the running number of an episode of a series numbered in
	// one running count, and then the episode's key. Season and Episode say
	// where it is shown until the count is mapped to the provider's seasons.
	Absolute int
	// Counted is an episode whose number its name gives without a season
	// token, outside the specials: in a running count, its number is the
	// running number.
	Counted bool
	// Unnumbered is an episode without a number (D51), made of its one
	// file, which is its key. Order is the decimal its name gives, or 0;
	// Title is its name.
	Unnumbered bool
	Order      float64
	Title      string
	// Token is an episode without a number whose name writes its decimal
	// with a season: a running count does not hold it.
	Token bool
	// Placed is how the place that a decimal has is read in the
	// provider's seasons, as NumberSeries finds it: "seasons" by the
	// numbers of its season, "absolute" by the places there, where a
	// running count put it, and "" for one that is where its name has it
	// for want of a place.
	Placed string
	Files  []DesiredFile
}

// BuildResult counts what a build changed: the items it made, or took
// back from those that were gone (Added), those it wrote (Changed), and
// those it marked gone (Removed). Held is how many items it would have
// made go below the top folders it held, where it wrote nothing; the
// other three count what it built of the rest.
type BuildResult struct {
	Added, Changed, Removed, Held int
	// Settled is how many films and series that waited for a build after
	// a change of their match it read, and queued a search or a fetch for
	// (settle).
	Settled int
}

type link struct {
	label string
	part  int
}

// existing is an item as the database holds it.
type existing struct {
	id                   int64
	libraryID            int64
	typ                  string
	rootID               int64
	key                  string
	parentID, seriesID   int64
	season, episode, end int
	absolute             int
	unnumbered           bool    // an episode without a number
	order                float64 // its episode_order, or 0
	numbering            string
	counts               string // a series' season_counts
	title, sort          string
	year                 int
	addedAt              int64
	refreshed            bool           // metadata was written onto it: the build leaves its title
	date                 string         // a home video's release_date
	runtime              int64          // a home video's runtime_ms
	links                map[int64]link // file id -> how it plays the item
	lowest               int64          // the lowest file id the item plays; for a series, of its episodes
	matched              bool           // a desired item has it
	collection           int64          // a film's collection, which counts it, or 0
	stray                bool           // its folder fits no rule of its grouping folder
	awaits               bool           // its match was changed by hand since a build read it (D86)
	// gone is an item that an earlier build marked gone, at goneSince: no
	// file made it. It plays no file; held are the files it played when
	// it went, and lowest the lowest of them. A build that makes it again
	// takes it back (back).
	gone      bool
	goneSince int64
	held      map[int64]bool
	back      bool
	// went is an item that this build marked gone.
	went bool
	// foreign is an item of another library that plays a file of this
	// one, or played one when it went, or a season or an episode of such
	// a series: the file moved here, and the item follows it when every
	// file it plays lies here (outside: one that is there does not). For
	// a series, its episodes' files.
	foreign, outside bool
	// behind is an item that plays a file of a folder that is about to go
	// (builder.leaving), which the build does not read.
	behind bool
	// split is the title that a film or a series was split from, or 0
	// (items.split_from).
	split int64
}

// live reports whether the item is there once this build has run.
func (e *existing) live() bool { return !e.went && (!e.gone || e.back) }

// empty reports whether an item that is there plays no file: for a
// series, none of its episodes does.
func (e *existing) empty() bool { return !e.gone && e.lowest == 0 }

// later reports whether a gone item went after another, the higher id
// breaking a tie: of two that could come back, the later is taken.
func (e *existing) later(o *existing) bool {
	return e.goneSince > o.goneSince || (e.goneSince == o.goneSince && e.id > o.id)
}

// fields are what building sets on an item.
type fields struct {
	typ                  string
	rootID               int64 // films and series
	key                  string
	parentID, seriesID   int64 // seasons and episodes
	season, episode, end int
	absolute             int
	unnumbered           bool    // an episode without a number
	order                float64 // its episode_order, or 0
	numbering            string  // series, or how a decimal is placed
	title, sort          string
	year                 int
	date                 string // home videos: release_date and runtime_ms
	runtime              int64
	addedAt              int64
	links                map[int64]link
	stray                bool // a film or a series whose folder fits no rule of its grouping folder
}

// BuildItems makes the items of a library what its files say: films;
// series with their seasons and episodes; versions and parts. It adds,
// changes and marks items gone in one transaction, and changes nothing
// when nothing differs, so that a second run takes no sequence value
// (docs/06-library-and-metadata.md, section 5). sortTitle makes an item's
// sort_title from its title.
//
// An item keeps its id while its files say it is the same item: a film or a
// series by its folder, a season by its series and number, an episode by
// its series and its key (its season and number, or its running number).
// Where a key is new, the item that played the files follows them, so that
// a renamed folder, a renamed file, a corrected parser or a change of
// numbering keeps the ids that watch state hangs on.
//
// It never deletes an item (D59). One that no file makes any more is
// marked gone: it keeps its row and what hangs on it, and a later build
// that makes its key again, or an item of the files it played, takes it
// back with its id. A build that would make many items go at once while
// their files are still known (HoldAbove, HoldTitles) writes nothing
// below the top folders where they would go, and is held there on its
// library for an admin (BuildResult.Held). The rest of what it read is
// built.
func (d *DB) BuildItems(ctx context.Context, libraryID int64, films []DesiredFilm, series []DesiredSeries, sortTitle func(string) string, now int64) (BuildResult, error) {
	return d.BuildItemsIn(ctx, libraryID, nil, films, series, sortTitle, now)
}

// BuildItemsIn builds the part of a library that a scope holds, as
// BuildItems builds all of it: films and series whose folders are in the
// scope, with their seasons and episodes, are what the desired ones say,
// and nothing else is read or changed. The desired items must be all those
// that the scope's files make; an item in the scope that none of them is
// goes. A nil scope is the whole library.
func (d *DB) BuildItemsIn(ctx context.Context, libraryID int64, scope Scope, films []DesiredFilm, series []DesiredSeries, sortTitle func(string) string, now int64) (BuildResult, error) {
	return d.BuildItemsWith(ctx, libraryID, BuildOptions{Scope: scope}, films, series, sortTitle, now)
}

// BuildOptions say what a build reads, and whether it may be held.
type BuildOptions struct {
	// Scope is the part of the library the build reads; nil is all of it.
	Scope Scope
	// Allow lets through what an admin read on a held build and asked
	// for (docs/04-api.md, section 8.2): below each of its folders, as
	// many items may go as it says. A folder where more would go by now
	// is held all the same, and so is any other.
	Allow Allowed
}

// BuildItemsWith builds as BuildItemsIn does, with the options given.
func (d *DB) BuildItemsWith(ctx context.Context, libraryID int64, o BuildOptions, films []DesiredFilm, series []DesiredSeries, sortTitle func(string) string, now int64) (BuildResult, error) {
	var res BuildResult
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		res = BuildResult{}
		b := builder{ctx: ctx, tx: tx, lib: libraryID, scope: o.Scope, sortTitle: sortTitle, now: now, res: &res}
		for _, f := range o.Allow {
			if b.allow == nil {
				b.allow = map[topFolder]int{}
			}
			b.allow[topFolder{f.Root, f.Top}] = f.Removes
		}
		if err := b.load(); err != nil {
			return err
		}
		return b.build(films, series)
	})
	if err != nil {
		return BuildResult{}, fmt.Errorf("db: build items of library %d: %w", libraryID, err)
	}
	return res, nil
}

type builder struct {
	ctx   context.Context
	tx    *Tx
	lib   int64
	scope Scope // nil: the whole library
	// without are the top folders the build leaves out though the scope
	// holds them: those an earlier pass of this build held, with the
	// folders that share a file with them. nil: none.
	without   Scope
	allow     map[topFolder]int // how many items an admin lets go below a top folder
	sortTitle func(string) string
	now       int64
	res       *BuildResult

	items    map[int64]*existing
	byKey    map[string]*existing           // "movie|root|key", "series|root|key"
	seasons  map[int64]map[int]*existing    // series id -> season number
	episodes map[int64]map[string]*existing // series id -> episode key
	itemOf   map[int64]int64                // file id -> the item that plays it now
	// The items that are gone, by what could bring each back: its key,
	// or the files it played when it went.
	goneByKey    map[string]*existing
	goneSeasons  map[int64]map[int]*existing
	goneEpisodes map[int64]map[string]*existing
	heldBy       map[int64][]*existing // file id -> the gone items that played it
	firstSeen    map[int64]int64       // file id -> first_seen_at
	written      map[int64]bool        // items stamped in this build
	touched      map[int64]bool        // seasons and series whose episodes changed
	retitled     map[int64]bool        // series whose title changed: their seasons and episodes show it
	overrides    map[string]Override   // "root|key" -> the manual match kept for that folder; nil until read
	wanted       map[string]bool       // the keys of the series the build is asked for, as byKey has them
	takenAt      map[int64]topFolder   // where the titles of other libraries that lose their files lie (taken)
	movedFrom    map[int64]bool        // source libraries that lost an item to b.lib in this build
	profile      string                // the library's profile; "" until read
	// For the build in which titles follow their files out of folders
	// that are about to go (follow). leaving are those folders: none of
	// their files is read, so an item that plays nothing else plays
	// nothing, and the items left in them are the removal's to delete.
	// yields are the titles that give their folder up though they still
	// play files, and first those that take one before others that could.
	leaving, yields, first map[int64]bool
	// given are those of yields whose watch state follow sees to, and older
	// those that had files before the copies of a title that leaves came.
	given, older map[int64]bool
	ignored      map[int64]bool    // the files of leaving
	origins      map[string]origin // as byKey has them: where each title's files came from (parts)
	wrong        map[int64]bool    // those of yields that were matched as another title (parts)
	heldBelow    *Scope            // when set, told of the top folders that were not built
}

// givesWay reports whether an item that has a title's key gives way to
// the one that played the title's files and would follow them: one that
// plays no file, as one made of copies whose places the files took. An
// episode whose file stays behind in a folder that is about to go is no
// such item: where its series now has another file of it, it plays that.
func (b *builder) givesWay(e *existing) bool {
	return (e.empty() && !e.behind) || b.yields[e.id]
}

func keyOf(typ string, root int64, key string) string {
	return typ + "|" + strconv.FormatInt(root, 10) + "|" + key
}

func episodeKey(season, episode, absolute int) string {
	if absolute != 0 {
		return "a:" + strconv.Itoa(absolute)
	}
	return "s:" + strconv.Itoa(season) + ":" + strconv.Itoa(episode)
}

// unnumberedKey is the key of an episode without a number: the file it is
// made of (D51).
func unnumberedKey(file int64) string { return "u:" + strconv.FormatInt(file, 10) }

// keyOfDesired is a desired episode's key.
func keyOfDesired(ep DesiredEpisode) string {
	if ep.Unnumbered && len(ep.Files) > 0 {
		return unnumberedKey(ep.Files[0].ID)
	}
	return episodeKey(ep.Season, ep.Episode, ep.Absolute)
}

// keyOfExisting is an existing episode's key; one without a number is
// keyed by the lowest file it plays.
func keyOfExisting(e *existing) string {
	if e.unnumbered {
		return unnumberedKey(e.lowest)
	}
	return episodeKey(e.season, e.episode, e.absolute)
}

func (b *builder) load() error {
	b.items = map[int64]*existing{}
	b.byKey = map[string]*existing{}
	b.seasons = map[int64]map[int]*existing{}
	b.episodes = map[int64]map[string]*existing{}
	b.itemOf = map[int64]int64{}
	b.goneByKey = map[string]*existing{}
	b.goneSeasons = map[int64]map[int]*existing{}
	b.goneEpisodes = map[int64]map[string]*existing{}
	b.heldBy = map[int64][]*existing{}
	b.firstSeen = map[int64]int64{}
	b.written = map[int64]bool{}
	b.touched = map[int64]bool{}
	b.retitled = map[int64]bool{}
	b.movedFrom = map[int64]bool{}
	b.ignored = nil
	if len(b.leaving) > 0 {
		rows, err := b.tx.tx.QueryContext(b.ctx, `SELECT id FROM files WHERE root_id IN (SELECT value FROM json_each(?))`, listOf(maps.Keys(b.leaving)))
		if err != nil {
			return err
		}
		if b.ignored, err = idSet(rows); err != nil {
			return err
		}
	}

	// A film or a series is in the scope by its folder, a season or an
	// episode by its series'. The items that are gone are read with the
	// others: a build can take them back.
	query := `SELECT i.id, i.library_id, i.type, i.root_id, i.path_key, i.parent_id, i.series_id, i.season_number, i.episode_number,
		   i.episode_number_end, i.absolute_number, i.numbering, i.title, i.sort_title, i.year, i.added_at, i.episode_order,
		   i.refreshed_at IS NOT NULL, COALESCE(i.season_counts, ''), COALESCE(i.release_date, ''), COALESCE(i.runtime_ms, 0),
		   i.gone_since, COALESCE(i.collection_id, 0), COALESCE(i.stray, 0), i.awaits_build IS NOT NULL, COALESCE(i.split_from, 0)
		 FROM items i`
	args := []any{b.lib}
	where := ` WHERE i.library_id = ? AND i.type IN ('movie', 'series', 'season', 'episode', 'video')`
	if b.partial() {
		// An item that is gone is read too when a file it played is in the
		// scope, wherever its own folder was, with its series, seasons and
		// episodes that are gone: the build takes back the same items that
		// a build of the whole library would.
		cond, more := b.where("o.root_id", "o.path_key")
		played, files := b.where("f.root_id", "f.rel_path")
		query += ` JOIN items o ON o.id = COALESCE(i.series_id, i.id)`
		where += ` AND (` + cond + ` OR (i.gone_since IS NOT NULL AND o.id IN (
			SELECT COALESCE(x.series_id, x.id) FROM gone_files g JOIN items x ON x.id = g.item_id JOIN files f ON f.id = g.file_id
			WHERE ` + played + `)))`
		args = append(append(args, more...), files...)
	}
	read := func(foreign bool, query string, args ...any) error {
		rows, err := b.tx.tx.QueryContext(b.ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			e := existing{links: map[int64]link{}, foreign: foreign}
			var root, parent, series, season, episode, end, absolute, year, gone sql.NullInt64
			var key, numbering sql.NullString
			var order sql.NullFloat64
			if err := rows.Scan(&e.id, &e.libraryID, &e.typ, &root, &key, &parent, &series, &season, &episode, &end, &absolute,
				&numbering, &e.title, &e.sort, &year, &e.addedAt, &order, &e.refreshed, &e.counts, &e.date, &e.runtime, &gone,
				&e.collection, &e.stray, &e.awaits, &e.split); err != nil {
				return err
			}
			e.rootID, e.key, e.parentID, e.seriesID = root.Int64, key.String, parent.Int64, series.Int64
			e.season, e.episode, e.end, e.absolute = int(season.Int64), int(episode.Int64), int(end.Int64), int(absolute.Int64)
			e.numbering, e.year = numbering.String, int(year.Int64)
			e.unnumbered, e.order = e.typ == "episode" && !episode.Valid, order.Float64
			if e.gone, e.goneSince = gone.Valid, gone.Int64; e.gone {
				e.held = map[int64]bool{}
			}
			b.items[e.id] = &e
		}
		return rows.Err()
	}
	if err := read(false, query+where, args...); err != nil {
		return err
	}
	own, err := json.Marshal(slices.Sorted(maps.Keys(b.items)))
	if err != nil {
		return err
	}

	// The films, series and home videos of other libraries that play a
	// file of this library which the build reads, or played one when
	// they went, with their seasons and episodes: the file moved here
	// from a root of theirs. A library at rest has none.
	inScope, scopeArgs := b.where("f.root_id", "f.rel_path")
	var foreign []int64
	titles, err := b.tx.tx.QueryContext(b.ctx, `SELECT COALESCE(x.series_id, x.id) FROM item_files l
		  JOIN items x ON x.id = l.item_id JOIN files f ON f.id = l.file_id JOIN roots r ON r.id = f.root_id
		WHERE r.library_id = ? AND x.library_id <> ? AND `+inScope+`
		UNION SELECT COALESCE(x.series_id, x.id) FROM gone_files g
		  JOIN items x ON x.id = g.item_id JOIN files f ON f.id = g.file_id JOIN roots r ON r.id = f.root_id
		WHERE r.library_id = ? AND x.library_id <> ? AND x.gone_since IS NOT NULL AND `+inScope+` ORDER BY 1`,
		append(append(append([]any{b.lib, b.lib}, scopeArgs...), b.lib, b.lib), scopeArgs...)...)
	if err != nil {
		return err
	}
	for titles.Next() {
		var id int64
		if err := titles.Scan(&id); err != nil {
			titles.Close()
			return err
		}
		foreign = append(foreign, id)
	}
	titles.Close()
	if err := titles.Err(); err != nil {
		return err
	}
	var others []byte
	if len(foreign) > 0 {
		if others, err = json.Marshal(foreign); err != nil {
			return err
		}
		if err := read(true, query[:strings.Index(query, " FROM items i")]+` FROM items i
			WHERE COALESCE(i.series_id, i.id) IN (SELECT value FROM json_each(?)) AND i.library_id <> ?
			  AND i.type IN ('movie', 'series', 'season', 'episode', 'video')`, string(others), b.lib); err != nil {
			return err
		}
	}
	for _, e := range b.items {
		switch e.typ {
		case "movie", "series", "video":
			k := keyOf(e.typ, e.rootID, e.key)
			if !e.gone {
				b.byKey[k] = e
			} else if o := b.goneByKey[k]; o == nil || e.later(o) {
				b.goneByKey[k] = e
			}
		case "season":
			seasons := b.seasons
			if e.gone {
				seasons = b.goneSeasons
			}
			if seasons[e.seriesID] == nil {
				seasons[e.seriesID] = map[int]*existing{}
			}
			if o := seasons[e.seriesID][e.season]; o == nil || (e.gone && e.later(o)) {
				seasons[e.seriesID][e.season] = e
			}
		}
	}

	// The files each item plays, and for an item that is gone, those it
	// played when it went. away says that a file is there, and lies in
	// another library.
	linkQuery, linkArgs := `SELECT l.item_id, l.file_id, l.label, l.part, 0 FROM item_files l JOIN items i ON i.id = l.item_id WHERE i.library_id = ?`, []any{b.lib}
	heldQuery := `SELECT g.item_id, g.file_id, 0 FROM gone_files g JOIN items i ON i.id = g.item_id WHERE i.library_id = ?`
	if b.partial() {
		linkQuery, linkArgs = `SELECT item_id, file_id, label, part, 0 FROM item_files WHERE item_id IN (SELECT value FROM json_each(?))`, []any{string(own)}
		heldQuery = `SELECT item_id, file_id, 0 FROM gone_files WHERE item_id IN (SELECT value FROM json_each(?))`
	}
	plays := func(query string, args ...any) error {
		links, err := b.tx.tx.QueryContext(b.ctx, query, args...)
		if err != nil {
			return err
		}
		defer links.Close()
		for links.Next() {
			var item, file int64
			var label sql.NullString
			var part int
			var away bool
			if err := links.Scan(&item, &file, &label, &part, &away); err != nil {
				return err
			}
			if e := b.items[item]; e != nil && !e.gone && b.ignored[file] {
				e.behind = true
			} else if e != nil && !e.gone {
				e.links[file] = link{label.String, part}
				b.itemOf[file] = item
				if e.lowest == 0 || file < e.lowest {
					e.lowest = file
				}
				e.outside = e.outside || away
			}
		}
		return links.Err()
	}
	played := func(query string, args ...any) error {
		held, err := b.tx.tx.QueryContext(b.ctx, query, args...)
		if err != nil {
			return err
		}
		defer held.Close()
		for held.Next() {
			var item, file int64
			var away bool
			if err := held.Scan(&item, &file, &away); err != nil {
				return err
			}
			if e := b.items[item]; e != nil && e.gone && !b.ignored[file] {
				e.held[file] = true
				b.heldBy[file] = append(b.heldBy[file], e)
				if e.lowest == 0 || file < e.lowest {
					e.lowest = file
				}
				e.outside = e.outside || away
			}
		}
		return held.Err()
	}
	if err := plays(linkQuery, linkArgs...); err != nil {
		return err
	}
	if err := played(heldQuery+` ORDER BY 1, 2`, linkArgs...); err != nil {
		return err
	}
	if len(foreign) > 0 {
		const away = `(r.library_id <> ? AND f.missing_since IS NULL) FROM `
		const of = ` JOIN files f ON f.id = x.file_id JOIN roots r ON r.id = f.root_id
			JOIN items i ON i.id = x.item_id WHERE i.library_id <> ? AND COALESCE(i.series_id, i.id) IN (SELECT value FROM json_each(?))`
		if err := plays(`SELECT x.item_id, x.file_id, x.label, x.part, `+away+`item_files x`+of, b.lib, b.lib, string(others)); err != nil {
			return err
		}
		if err := played(`SELECT x.item_id, x.file_id, `+away+`gone_files x`+of+` ORDER BY 1, 2`, b.lib, b.lib, string(others)); err != nil {
			return err
		}
	}
	for _, e := range b.items {
		if e.typ != "episode" {
			continue
		}
		// A series' lowest file is that of its episodes: of those that are
		// there for one that is there, of those that went for one that is
		// gone. So with whether one of its files lies in another library.
		if s := b.items[e.seriesID]; s != nil && s.gone == e.gone {
			if e.lowest != 0 && (s.lowest == 0 || e.lowest < s.lowest) {
				s.lowest = e.lowest
			}
			s.outside = s.outside || e.outside
		}
		// Episodes are keyed once their files are known: one without a
		// number by its file.
		episodes := b.episodes
		if e.gone {
			episodes = b.goneEpisodes
		}
		if episodes[e.seriesID] == nil {
			episodes[e.seriesID] = map[string]*existing{}
		}
		if o := episodes[e.seriesID][keyOfExisting(e)]; o == nil || (e.gone && e.later(o)) {
			episodes[e.seriesID][keyOfExisting(e)] = e
		}
	}

	seenQuery, seenArgs := `SELECT f.id, f.first_seen_at FROM files f JOIN roots r ON r.id = f.root_id WHERE r.library_id = ?`, []any{b.lib}
	if b.partial() {
		cond, more := b.where("f.root_id", "f.rel_path")
		seenQuery += ` AND ` + cond
		seenArgs = append(seenArgs, more...)
	}
	seen, err := b.tx.tx.QueryContext(b.ctx, seenQuery, seenArgs...)
	if err != nil {
		return err
	}
	defer seen.Close()
	for seen.Next() {
		var id, at int64
		if err := seen.Scan(&id, &at); err != nil {
			return err
		}
		b.firstSeen[id] = at
	}
	return seen.Err()
}

func linksOf(files []DesiredFile) map[int64]link {
	out := make(map[int64]link, len(files))
	for _, f := range files {
		out[f.ID] = link{f.Label, f.Part}
	}
	return out
}

func idsOf(files []DesiredFile) []int64 {
	out := make([]int64, len(files))
	for i, f := range files {
		out[i] = f.ID
	}
	slices.Sort(out)
	return out
}

// addedAt is the earliest first sighting of the files.
func (b *builder) addedAt(files []DesiredFile) int64 {
	var at int64
	for _, f := range files {
		if t := b.firstSeen[f.ID]; at == 0 || t < at {
			at = t
		}
	}
	return at
}

// successor finds the existing item of type typ that the files were
// played by and whose own key nothing wants any more, so that the item
// follows its files. Where its files now make several items, it goes with
// the one that holds its lowest file. An item of another library follows
// only when every file it plays that is there lies in this library: a
// title that is in two libraries stays where it was.
func (b *builder) successor(typ string, files []int64, free func(*existing) bool) *existing {
	have := map[int64]bool{}
	for _, f := range files {
		have[f] = true
	}
	var found *existing
	for _, f := range files {
		e := b.items[b.itemOf[f]]
		if typ == "series" && e != nil && e.typ == "episode" {
			e = b.items[e.seriesID]
		}
		if e == nil || e.typ != typ || e.matched || !free(e) || (e.lowest != 0 && !have[e.lowest]) || (e.foreign && e.outside) {
			continue
		}
		if len(b.first) == 0 || b.first[e.id] {
			return e
		}
		if found == nil {
			found = e
		}
	}
	return found
}

// returning finds the item of type typ that is gone, and that played
// the files when it went: a build in which they make an item again takes
// it back. As an item follows its files, where they now make several
// items it goes with the one that holds the lowest of them; of several
// that played one file, the one that went last is taken.
func (b *builder) returning(typ string, files []int64) *existing {
	have := map[int64]bool{}
	for _, f := range files {
		have[f] = true
	}
	for _, f := range files {
		var best *existing
		for _, e := range b.heldBy[f] {
			if typ == "series" && e.typ == "episode" {
				e = b.items[e.seriesID]
			}
			if e == nil || !e.gone || e.typ != typ || e.matched || (e.lowest != 0 && !have[e.lowest]) || (e.foreign && e.outside) {
				continue
			}
			if best == nil || e.later(best) {
				best = e
			}
		}
		if best != nil {
			return best
		}
	}
	return nil
}

// own finds the item that is gone, that had the key a title has now, and
// that played one of the title's files when it went: the title's own
// item, by its folder and by a file at once. It comes before an item that
// is there and would follow the files (successor). When many titles were
// read as one, the one item that was left played the files of them all;
// read apart again, each title takes its own row back, and the item that
// was left follows only the files that were its own before. is reports
// whether a gone item, or for a series a gone episode's series, has the
// title's key. One that was split from the title that plays the file now,
// and gave its folder up to it, is not asked (split.go). Of several, the
// one that went last is taken.
func (b *builder) own(files []int64, is func(*existing) bool) (*existing, error) {
	var best *existing
	for _, f := range files {
		for _, e := range b.heldBy[f] {
			if e.typ == "episode" {
				if s := b.items[e.seriesID]; s != nil && s.gone && is(s) {
					e = s
				}
			}
			if !e.gone || e.matched || !is(e) {
				continue
			}
			if part, err := b.partOfPlayer(e, f); err != nil {
				return nil, err
			} else if part {
				continue
			}
			if best == nil || e.later(best) {
				best = e
			}
		}
	}
	return best, nil
}

func (b *builder) build(films []DesiredFilm, series []DesiredSeries) error {
	// Each series' episodes take the numbers they are shown by, before
	// they are keyed: a manual match's numbering and offsets, and a
	// running count's mapping to the provider's seasons.
	if err := b.parts(films, series); err != nil {
		return err
	}
	b.wanted = map[string]bool{}
	for _, s := range series {
		b.wanted[keyOf("series", s.RootID, s.Key)] = true
	}
	unmapped := make([]int, len(series))
	for i := range series {
		n, err := b.number(&series[i])
		if err != nil {
			return err
		}
		unmapped[i] = n
	}
	return b.apply(films, series, unmapped)
}

// rest builds what this build read without the top folders it held, and
// those that share a file with them: a build of its own, in the same
// transaction, of the titles that lie in none of them. Their episodes
// have their numbers already. Titles never reach past a top folder, so
// what it makes is what the build would have made there with nothing
// held.
func (b *builder) rest(held Scope, films []DesiredFilm, series []DesiredSeries, unmapped []int) error {
	out := b.entangled(held, films, series)
	for root, tops := range b.without {
		out.Add(root, tops...)
	}
	// Each pass leaves out more than the one that held it, so the passes
	// end. Were what is left out not to be what is read, as by two ways of
	// telling one name, the same would be held again for ever.
	grew := false
	for root, tops := range out {
		for _, t := range tops {
			grew = grew || !b.without.Has(root, t)
		}
	}
	if !grew {
		return errors.New("db: build the items: what was held is held again")
	}
	r := builder{ctx: b.ctx, tx: b.tx, lib: b.lib, scope: b.scope, without: out, allow: b.allow, sortTitle: b.sortTitle,
		now: b.now, res: b.res, overrides: b.overrides, profile: b.profile, leaving: b.leaving, yields: b.yields, given: b.given, older: b.older, first: b.first, origins: b.origins, wrong: b.wrong,
		heldBelow: b.heldBelow}
	if b.heldBelow != nil {
		*b.heldBelow = out
	}
	if err := r.load(); err != nil {
		return err
	}
	var restFilms []DesiredFilm
	for _, f := range films {
		if !out.Has(f.RootID, Top(f.Key)) {
			restFilms = append(restFilms, f)
		}
	}
	var restSeries []DesiredSeries
	var restUnmapped []int
	for i, s := range series {
		if !out.Has(s.RootID, Top(s.Key)) {
			restSeries, restUnmapped = append(restSeries, s), append(restUnmapped, unmapped[i])
		}
	}
	return r.apply(restFilms, restSeries, restUnmapped)
}

// apply matches the desired items to those there are, and writes what
// differs. unmapped is, for each series, what numbering it gave.
func (b *builder) apply(films []DesiredFilm, series []DesiredSeries, unmapped []int) error {

	// First match every desired item to the item it is, then write: an
	// episode can follow its files to another series. A desired item is,
	// in this order: the item that has its key; the item that is gone,
	// had its key and played one of its files, which is its own (own);
	// the item that played its files and whose own key nothing wants,
	// which follows them; the item that had its key and is gone; the
	// item that played its files and is gone. But for a title's own, an
	// item that is there comes before any that is gone, so that what a
	// person watched last is what they find.
	//
	// An item that has the key and plays no file gives way to the one
	// that played the files and would follow them (givesWay): it was made
	// of a copy of them, found before the originals were deleted, and
	// the files have taken the copies' places since (Reunite).
	// read is the films and series this build writes: what waits for a
	// build is let go once it is one of them.
	var read []int64
	wantedFilm := map[string]bool{}
	for _, f := range films {
		wantedFilm[keyOf(f.typ(), f.RootID, f.Key)] = true
	}
	filmItems := make([]*existing, len(films))
	for i, f := range films {
		k := keyOf(f.typ(), f.RootID, f.Key)
		e := b.byKey[k]
		if e == nil || e.matched {
			var err error
			if e, err = b.own(idsOf(f.Files), func(o *existing) bool { return o.typ == f.typ() && keyOf(o.typ, o.rootID, o.key) == k }); err != nil {
				return err
			}
		}
		if e == nil || b.givesWay(e) {
			if o := b.successor(f.typ(), idsOf(f.Files), func(o *existing) bool { return !wantedFilm[keyOf(o.typ, o.rootID, o.key)] }); o != nil {
				e = o
			}
		}
		if e != nil {
			e.matched = true
		}
		filmItems[i] = e
	}
	for i, f := range films {
		if e := b.goneByKey[keyOf(f.typ(), f.RootID, f.Key)]; filmItems[i] == nil && e != nil && !e.matched {
			e.matched, filmItems[i] = true, e
		}
	}
	for i, f := range films {
		if filmItems[i] != nil {
			continue
		}
		if e := b.returning(f.typ(), idsOf(f.Files)); e != nil {
			e.matched, filmItems[i] = true, e
		}
	}

	wantedSeries := map[string]bool{}
	for _, s := range series {
		wantedSeries[keyOf("series", s.RootID, s.Key)] = true
	}
	seriesItems := make([]*existing, len(series))
	seriesFiles := make([][]int64, len(series))
	for i, s := range series {
		for _, ep := range s.Episodes {
			seriesFiles[i] = append(seriesFiles[i], idsOf(ep.Files)...)
		}
		slices.Sort(seriesFiles[i])
		k := keyOf("series", s.RootID, s.Key)
		e := b.byKey[k]
		if e == nil || e.matched {
			var err error
			if e, err = b.own(seriesFiles[i], func(o *existing) bool { return o.typ == "series" && keyOf(o.typ, o.rootID, o.key) == k }); err != nil {
				return err
			}
		}
		if e == nil || b.givesWay(e) {
			if o := b.successor("series", seriesFiles[i], func(o *existing) bool { return !wantedSeries[keyOf(o.typ, o.rootID, o.key)] }); o != nil {
				e = o
			}
		}
		if e != nil {
			e.matched = true
		}
		seriesItems[i] = e
	}
	for i, s := range series {
		if e := b.goneByKey[keyOf("series", s.RootID, s.Key)]; seriesItems[i] == nil && e != nil && !e.matched {
			e.matched, seriesItems[i] = true, e
		}
	}
	for i := range series {
		if seriesItems[i] != nil {
			continue
		}
		if e := b.returning("series", seriesFiles[i]); e != nil {
			e.matched, seriesItems[i] = true, e
		}
	}

	// A season is its series' season of that number: one that is there,
	// or else one that went.
	seasonItems := make([]map[int]*existing, len(series))
	for i, s := range series {
		seasonItems[i] = map[int]*existing{}
		si := seriesItems[i]
		if si == nil {
			continue
		}
		for _, ep := range s.Episodes {
			if _, done := seasonItems[i][ep.Season]; done {
				continue
			}
			e := b.seasons[si.id][ep.Season]
			if e == nil || e.matched {
				if e = b.goneSeasons[si.id][ep.Season]; e != nil && e.matched {
					e = nil
				}
			}
			if e != nil {
				e.matched = true
			}
			seasonItems[i][ep.Season] = e
		}
	}

	wantedEpisode := map[string]bool{} // series id | episode key, for series that exist
	for i, s := range series {
		if si := seriesItems[i]; si != nil {
			for _, ep := range s.Episodes {
				wantedEpisode[strconv.FormatInt(si.id, 10)+"|"+keyOfDesired(ep)] = true
			}
		}
	}
	free := func(o *existing) bool {
		return !wantedEpisode[strconv.FormatInt(o.seriesID, 10)+"|"+keyOfExisting(o)]
	}
	// How many items of a series that are there have one key.
	alike := map[string]int{}
	for _, e := range b.items {
		if e.typ == "episode" && !e.gone {
			alike[strconv.FormatInt(e.seriesID, 10)+"|"+keyOfExisting(e)]++
		}
	}
	episodeItems := make([][]*existing, len(series))
	for i, s := range series {
		episodeItems[i] = make([]*existing, len(s.Episodes))
		// After its match was changed by hand, the numbers of a series'
		// files can have moved with nothing about the files new: an offset
		// gives most of them one that another file had. So its episodes go
		// with their files first, and what was watched with them. So do,
		// at every build, two that an offset gives one number, which does
		// not tell them apart, and the one that is left when the file of
		// the other has gone.
		si := seriesItems[i]
		if si == nil {
			continue
		}
		numbered := map[string]int{}
		for _, ep := range s.Episodes {
			numbered[keyOfDesired(ep)]++
		}
		for j, ep := range s.Episodes {
			k := keyOfDesired(ep)
			if !si.awaits && numbered[k] < 2 && alike[strconv.FormatInt(si.id, 10)+"|"+k] < 2 {
				continue
			}
			if e := b.successor("episode", idsOf(ep.Files), func(o *existing) bool { return o.seriesID == si.id }); e != nil {
				e.matched, episodeItems[i][j] = true, e
			}
		}
	}
	for i, s := range series {
		for j, ep := range s.Episodes {
			if episodeItems[i][j] != nil {
				continue
			}
			var e *existing
			if si := seriesItems[i]; si != nil {
				if e = b.episodes[si.id][keyOfDesired(ep)]; e != nil && e.matched {
					e = nil
				}
				if e == nil {
					k := keyOfDesired(ep)
					var err error
					if e, err = b.own(idsOf(ep.Files), func(o *existing) bool {
						return o.typ == "episode" && o.seriesID == si.id && keyOfExisting(o) == k
					}); err != nil {
						return err
					}
				}
			}
			if e == nil || b.givesWay(e) {
				if o := b.successor("episode", idsOf(ep.Files), free); o != nil {
					e = o
				}
			}
			if e != nil {
				e.matched = true
			}
			episodeItems[i][j] = e
		}
	}
	for i, s := range series {
		si := seriesItems[i]
		if si == nil {
			continue
		}
		for j, ep := range s.Episodes {
			if e := b.goneEpisodes[si.id][keyOfDesired(ep)]; episodeItems[i][j] == nil && e != nil && !e.matched {
				e.matched, episodeItems[i][j] = true, e
			}
		}
	}
	for i, s := range series {
		for j, ep := range s.Episodes {
			if episodeItems[i][j] != nil {
				continue
			}
			if e := b.returning("episode", idsOf(ep.Files)); e != nil {
				e.matched, episodeItems[i][j] = true, e
			}
		}
	}

	// What no file makes any more goes: every item that is there and that
	// no desired item is. A build that would make many go at once, while
	// their files are still known, is held where they would go: it writes
	// nothing there, and builds the rest of what it read.
	// An item of another library is that library's to mark gone, unless
	// its series came to this one: then its seasons and episodes that no
	// file makes here go as any other's.
	var leaving []*existing
	for _, id := range slices.Sorted(maps.Keys(b.items)) {
		e := b.items[id]
		if e.gone || e.matched {
			continue
		}
		if t := b.items[e.seriesID]; e.foreign && (t == nil || !t.matched) {
			continue
		}
		// What is left in a folder that is about to go is the removal's.
		if t := b.titleOf(e); t != nil && b.leaving[t.rootID] && !t.matched {
			continue
		}
		leaving = append(leaving, e)
	}
	held, err := b.hold(leaving, films, filmItems, series, seriesItems)
	if err != nil {
		return err
	}
	if held != nil {
		return b.rest(held, films, series, unmapped)
	}

	// An item that goes below while another takes its key is marked
	// first, so that the two are never there with one key at once: in a
	// mixed library, the item of a folder read now as the other kind,
	// and anywhere, the one that played no file and gave way.
	for _, e := range leaving {
		if e.key == "" || !(wantedSeries[keyOf("series", e.rootID, e.key)] ||
			wantedFilm[keyOf("movie", e.rootID, e.key)] || wantedFilm[keyOf("video", e.rootID, e.key)]) {
			continue
		}
		if _, err := b.tx.tx.ExecContext(b.ctx, `UPDATE items SET gone_since = ? WHERE id = ?`, b.now, e.id); err != nil {
			return err
		}
	}

	// An item that takes another key may take one that another item holds
	// until it is written itself: a folder renamed in the same scan in which
	// another folder was named as it was, or a film moved into the folder of
	// a series that was renamed, in a mixed library, where the two are items
	// of different kinds that this build writes one after the other. A key
	// is unique in its root, so each item that changes its key lets it go
	// first, and is given its new one when it is written.
	park := func(e *existing, rootID int64, key string) error {
		if e == nil || e.gone || e.key == "" || (e.rootID == rootID && e.key == key) {
			return nil
		}
		_, err := b.tx.tx.ExecContext(b.ctx, `UPDATE items SET path_key = NULL WHERE id = ?`, e.id)
		return err
	}
	for i, f := range films {
		if err := park(filmItems[i], f.RootID, f.Key); err != nil {
			return err
		}
	}
	for i, s := range series {
		if err := park(seriesItems[i], s.RootID, s.Key); err != nil {
			return err
		}
	}

	for i, f := range films {
		if !f.Video {
			if err := b.retitle(filmItems[i], f.RootID, f.Key, f.IDs); err != nil {
				return err
			}
		}
		fresh := filmItems[i] == nil || filmItems[i].gone
		id, err := b.put(filmItems[i], fields{typ: f.typ(), rootID: f.RootID, key: f.Key, title: f.Title,
			sort: b.sortTitle(f.Title), year: f.Year, date: f.Date, runtime: f.RuntimeMS, addedAt: b.addedAt(f.Files),
			links: linksOf(f.Files), stray: f.Stray})
		if err != nil {
			return err
		}
		if f.Video {
			// A home video is never matched (D49).
			continue
		}
		if err := b.split(filmItems[i], fresh, id, "movie", f.RootID, f.Key); err != nil {
			return err
		}
		if err := b.override(id, f.RootID, f.Key); err != nil {
			return err
		}
		if err := b.nameIDs(id, f.IDs); err != nil {
			return err
		}
		read = append(read, id)
	}

	for i, s := range series {
		// A series and a season are as new as their newest episode, so a new
		// episode brings its series to the top of Recently added.
		var newest int64
		seasonNewest := map[int]int64{}
		for _, ep := range s.Episodes {
			at := b.addedAt(ep.Files)
			newest = max(newest, at)
			seasonNewest[ep.Season] = max(seasonNewest[ep.Season], at)
		}
		numbering := "seasons"
		if s.Absolute {
			numbering = "absolute"
		}
		if err := b.retitle(seriesItems[i], s.RootID, s.Key, s.IDs); err != nil {
			return err
		}
		fresh := seriesItems[i] == nil || seriesItems[i].gone
		seriesID, err := b.put(seriesItems[i], fields{typ: "series", rootID: s.RootID, key: s.Key, title: s.Title,
			sort: b.sortTitle(s.Title), year: s.Year, numbering: numbering, addedAt: newest, stray: s.Stray})
		if err != nil {
			return err
		}
		if err := b.split(seriesItems[i], fresh, seriesID, "series", s.RootID, s.Key); err != nil {
			return err
		}
		if err := b.override(seriesID, s.RootID, s.Key); err != nil {
			return err
		}
		if err := b.nameIDs(seriesID, s.IDs); err != nil {
			return err
		}
		read = append(read, seriesID)
		if err := b.noteUnmapped(seriesID, max(unmapped[i], 0)); err != nil {
			return err
		}
		seasonIDs := map[int]int64{}
		for _, n := range slices.Sorted(maps.Keys(seasonNewest)) {
			e := seasonItems[i][n]
			back := e == nil || e.gone
			title := seasonTitle(n)
			id, err := b.put(e, fields{typ: "season", seriesID: seriesID, parentID: seriesID, season: n,
				title: title, sort: b.sortTitle(title), addedAt: seasonNewest[n]})
			if err != nil {
				return err
			}
			if back {
				b.touched[seriesID] = true
			}
			seasonIDs[n] = id
		}
		for j, ep := range s.Episodes {
			e := episodeItems[i][j]
			parent := seasonIDs[ep.Season]
			if e == nil || e.gone {
				// New, or back: its season and its series count it again.
				b.touched[parent], b.touched[seriesID] = true, true
			} else if e.parentID != parent || e.seriesID != seriesID {
				b.touched[e.parentID], b.touched[e.seriesID] = true, true
				b.touched[parent], b.touched[seriesID] = true, true
			}
			title := episodeTitle(ep)
			if _, err := b.put(e, fields{typ: "episode", seriesID: seriesID, parentID: parent, season: ep.Season,
				episode: ep.Episode, end: ep.EpisodeEnd, absolute: ep.Absolute, unnumbered: ep.Unnumbered, order: ep.Order, numbering: ep.Placed,
				title: title, sort: b.sortTitle(title),
				addedAt: b.addedAt(ep.Files), links: linksOf(ep.Files)}); err != nil {
				return err
			}
		}
	}

	// What no file makes any more is marked gone, children before their
	// parents, each with its delete marker.
	for _, typ := range []string{"episode", "season", "series", "movie", "video"} {
		for _, e := range leaving {
			if e.typ != typ || e.went {
				continue
			}
			if typ == "episode" {
				b.touched[e.parentID], b.touched[e.seriesID] = true, true
			}
			if err := b.goes(e); err != nil {
				return err
			}
		}
	}

	// An episode that a new title was given while an old one was moved
	// there in parts goes where the old one has it too, and what people
	// did with it is that one's (parts). Where a folder is taken out, that
	// of the titles that give way to those of the folder is seen to there
	// (follow).
	var files []int64
	playing := map[int64]int64{} // file id -> the item that goes
	for _, e := range leaving {
		if e.typ == "episode" && b.yields[e.seriesID] && !b.given[e.seriesID] {
			for f := range e.links {
				files, playing[f] = append(files, f), e.id
			}
		}
	}
	if len(files) > 0 {
		after, err := b.tx.playersAt(b.ctx, slices.Values(files))
		if err != nil {
			return err
		}
		to := map[int64]int64{}
		for _, f := range slices.Sorted(slices.Values(files)) {
			if p, ok := after[f]; ok && to[playing[f]] == 0 {
				to[playing[f]] = p.item
			}
		}
		if err := b.tx.inheritStates(b.ctx, to, after); err != nil {
			return err
		}
	}

	// A season or a series whose episodes came or went has new counts, and
	// so has a collection whose film went or came back.
	for _, id := range slices.Sorted(maps.Keys(b.touched)) {
		if e := b.items[id]; id != 0 && !b.written[id] && (e == nil || e.live()) {
			if err := b.stamp(id); err != nil {
				return err
			}
		}
	}
	// Its seasons and episodes show the title of their series.
	for _, id := range slices.Sorted(maps.Keys(b.retitled)) {
		if err := b.stampBelow(id); err != nil {
			return err
		}
	}
	if err := b.bumpMovedAccess(); err != nil {
		return err
	}
	if err := b.release(); err != nil {
		return err
	}
	// What waited for a build to title it from its names has that now.
	settled, err := b.tx.settle(b.ctx, read, b.now)
	b.res.Settled += settled
	return err
}

func seasonTitle(n int) string {
	if n == 0 {
		return "Specials"
	}
	return "Season " + strconv.Itoa(n)
}

func episodeTitle(ep DesiredEpisode) string {
	if ep.Unnumbered {
		return ep.Title
	}
	if ep.EpisodeEnd > ep.Episode {
		return "Episodes " + strconv.Itoa(ep.Episode) + "–" + strconv.Itoa(ep.EpisodeEnd)
	}
	if ep.Absolute != 0 {
		return "Episode " + strconv.Itoa(ep.Absolute)
	}
	return "Episode " + strconv.Itoa(ep.Episode)
}

// readOverrides reads the manual matches kept for the library's folders.
func (b *builder) readOverrides() error {
	if b.overrides != nil {
		return nil
	}
	b.overrides = map[string]Override{}
	// Those of every library: a title that came from another brings its
	// own (moveOverride). They are few, one for each match made by hand.
	rows, err := b.tx.tx.QueryContext(b.ctx, `SELECT o.root_id, o.path_key, o.provider, o.value, o.season_offset, o.episode_offset,
		COALESCE(o.numbering, '') FROM overrides o`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var root int64
		var key string
		var o Override
		if err := rows.Scan(&root, &key, &o.Provider, &o.Value, &o.SeasonOffset, &o.EpisodeOffset, &o.Numbering); err != nil {
			return err
		}
		b.overrides[strconv.FormatInt(root, 10)+"|"+key] = o
	}
	return rows.Err()
}

// override applies the manual match kept for a film's or a series'
// folder (docs/06-library-and-metadata.md, section 6.1), which comes
// before any other: an item that a build makes again, or a folder that
// reads as the other kind, finds it. One left unmatched on purpose is
// ignored; one matched by hand is manual with the id kept. An item that
// already says so is left as it is.
func (b *builder) override(id, root int64, key string) error {
	if err := b.readOverrides(); err != nil {
		return err
	}
	o, ok := b.overrides[strconv.FormatInt(root, 10)+"|"+key]
	if !ok {
		return nil
	}
	var state string
	var have sql.NullString
	if err := b.tx.tx.QueryRowContext(b.ctx, `SELECT match_state, (SELECT value FROM external_ids WHERE item_id = ?1 AND provider = ?2)
		FROM items WHERE id = ?1`, id, o.Provider).Scan(&state, &have); err != nil {
		return err
	}
	switch {
	case o.Provider == "none" && state == "ignored", o.Provider != "none" && state == "manual" && have.String == o.Value:
		return nil
	}
	if _, err := b.tx.tx.ExecContext(b.ctx, `DELETE FROM external_ids WHERE item_id = ? AND provider IN `+providerIDs, id); err != nil {
		return err
	}
	q := `UPDATE items SET match_state = 'ignored', match_confidence = NULL, match_note = NULL WHERE id = ?`
	if o.Provider != "none" {
		if _, err := b.tx.tx.ExecContext(b.ctx, `INSERT INTO external_ids (item_id, provider, value) VALUES (?, ?, ?)`,
			id, o.Provider, o.Value); err != nil {
			return err
		}
		q = `UPDATE items SET match_state = 'manual', match_confidence = NULL, match_note = NULL, refreshed_at = NULL WHERE id = ?`
	}
	if _, err := b.tx.tx.ExecContext(b.ctx, q, id); err != nil {
		return err
	}
	if !b.written[id] {
		b.res.Changed++
		return b.stamp(id)
	}
	return nil
}

// has reports whether the folder that a film or a series has, or had when
// it went, is its own: one that went may have left it to another since,
// and the match by hand kept for the folder is that one's.
func (b *builder) has(e *existing) bool {
	o := b.byKey[keyOf(e.typ, e.rootID, e.key)]
	return e.key != "" && (o == nil || o == e)
}

// moveOverride moves the manual match kept for a folder to the folder its
// item now has, as when the folder was renamed: the match goes with the
// item. A folder that has one of its own keeps it.
func (b *builder) moveOverride(fromRoot int64, from string, toRoot int64, to string) error {
	if err := b.readOverrides(); err != nil {
		return err
	}
	fk, tk := strconv.FormatInt(fromRoot, 10)+"|"+from, strconv.FormatInt(toRoot, 10)+"|"+to
	o, ok := b.overrides[fk]
	if _, taken := b.overrides[tk]; !ok || taken {
		return nil
	}
	if _, err := b.tx.tx.ExecContext(b.ctx, `UPDATE overrides SET root_id = ?, path_key = ? WHERE root_id = ? AND path_key = ?`,
		toRoot, to, fromRoot, from); err != nil {
		return err
	}
	delete(b.overrides, fk)
	b.overrides[tk] = o
	return nil
}

// notFoundKept is how long a build leaves an item on the review list for
// an id the provider said it does not have, before making it matched so
// that it is asked again: as long as the provider's answer is read from
// the cache (docs/06-library-and-metadata.md, section 6.3).
const notFoundKept = 30 * 24 * time.Hour

// nameIDs writes the providers' ids that a film's or a series' names
// carry, and makes it matched (docs/06-library-and-metadata.md, sections 4.5
// and 6.1). An item matched by hand, or left unmatched on purpose, is left
// as it is, and so is one just put on the review list because the provider
// has no title of these ids. Ids that only add to what the item has are
// added. Ids that differ from the item's name another title: they replace
// every id the item has, and what was fetched for the old title is fetched
// anew. An item that changes is stamped, since its detail did.
func (b *builder) nameIDs(id int64, want map[string]string) error {
	if len(want) == 0 {
		return nil
	}
	var state string
	var notFound int64 // when the provider said it has no title of the ids
	if err := b.tx.tx.QueryRowContext(b.ctx, `SELECT match_state,
		COALESCE(CASE WHEN json_extract(match_note, '$.reason') = 'id_not_found' THEN json_extract(match_note, '$.at') END, 0)
		FROM items WHERE id = ?`, id).Scan(&state, &notFound); err != nil {
		return err
	}
	if state == "manual" || state == "ignored" {
		return nil
	}
	have := map[string]string{}
	rows, err := b.tx.tx.QueryContext(b.ctx, `SELECT provider, value FROM external_ids WHERE item_id = ?`, id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var p, v string
		if err := rows.Scan(&p, &v); err != nil {
			rows.Close()
			return err
		}
		have[p] = v
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	differs, adds := false, false
	for p, v := range want {
		h, ok := have[p]
		differs = differs || ok && h != v
		adds = adds || !ok
	}
	if !differs && !adds && (state == "matched" || state == "review" && b.now-notFound < notFoundKept.Milliseconds()) {
		return nil
	}
	if differs {
		if _, err := b.tx.tx.ExecContext(b.ctx, `DELETE FROM external_ids WHERE item_id = ?`, id); err != nil {
			return err
		}
	}
	for _, p := range slices.Sorted(maps.Keys(want)) {
		if _, err := b.tx.tx.ExecContext(b.ctx, `INSERT INTO external_ids (item_id, provider, value) VALUES (?, ?, ?)
			ON CONFLICT (item_id, provider) DO UPDATE SET value = excluded.value`, id, p, want[p]); err != nil {
			return err
		}
	}
	q := `UPDATE items SET match_state = 'matched', match_confidence = NULL, match_note = NULL WHERE id = ?`
	if differs {
		q = `UPDATE items SET match_state = 'matched', match_confidence = NULL, match_note = NULL, refreshed_at = NULL WHERE id = ?`
	}
	if _, err := b.tx.tx.ExecContext(b.ctx, q, id); err != nil {
		return err
	}
	if !b.written[id] {
		b.res.Changed++
		return b.stamp(id)
	}
	return nil
}

// stampBelow stamps the seasons and episodes of a series that this build
// has not written.
func (b *builder) stampBelow(seriesID int64) error {
	ids, err := b.tx.belowSeries(b.ctx, seriesID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if b.written[id] {
			continue
		}
		if err := b.stamp(id); err != nil {
			return err
		}
	}
	return nil
}

func (b *builder) stamp(id int64) error {
	seq, err := b.tx.Seq(b.ctx)
	if err != nil {
		return err
	}
	_, err = b.tx.tx.ExecContext(b.ctx, `UPDATE items SET updated_seq = ? WHERE id = ?`, seq, id)
	b.written[id] = true
	return err
}

// put writes an item: a new one when e is nil, otherwise the existing one
// where it differs. One that was gone comes back: it is there again, with
// its id and what hangs on it. It returns the item's id.
func (b *builder) put(e *existing, f fields) (int64, error) {
	if f.links == nil {
		f.links = map[int64]link{}
	}
	if e == nil {
		seq, err := b.tx.Seq(b.ctx)
		if err != nil {
			return 0, err
		}
		id, err := b.tx.newID(b.ctx, "last_item_id", "items")
		if err != nil {
			return 0, err
		}
		if _, err := b.tx.tx.ExecContext(b.ctx,
			`INSERT INTO items (id, library_id, type, root_id, path_key, parent_id, series_id, season_number, episode_number,
			   episode_number_end, absolute_number, numbering, title, sort_title, year, added_at, updated_seq, episode_order)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, b.lib, f.typ, nullInt(f.rootID), nullString(f.key), nullInt(f.parentID), nullInt(f.seriesID),
			seasonOf(f), episodeOf(f), nullInt(int64(f.end)), nullInt(int64(f.absolute)), nullString(f.numbering),
			f.title, f.sort, nullInt(int64(f.year)), f.addedAt, seq, orderOf(f)); err != nil {
			return 0, err
		}
		if err := b.index(f.typ, id, f.title, false); err != nil {
			return 0, err
		}
		if err := b.link(id, nil, f.links); err != nil {
			return 0, err
		}
		if err := b.dated(id, f); err != nil {
			return 0, err
		}
		if f.stray {
			if _, err := b.tx.tx.ExecContext(b.ctx, `UPDATE items SET stray = 1 WHERE id = ?`, id); err != nil {
				return 0, err
			}
		}
		b.written[id] = true
		b.res.Added++
		return id, nil
	}

	// Whether its folder fits is the admin's to read, on the review list,
	// and no client's: it is written without a stamp, and is no change.
	if e.stray != f.stray {
		if _, err := b.tx.tx.ExecContext(b.ctx, `UPDATE items SET stray = ? WHERE id = ?`, nullInt(btoi(f.stray)), e.id); err != nil {
			return 0, err
		}
		e.stray = f.stray
	}

	// Once metadata was written onto an item, its title and year are the
	// provider's (docs/06-library-and-metadata.md, section 5), unless an
	// episode now has another number, or comes from a series that was
	// matched as another title and gave its folder up (parts): what the
	// provider said of the old one goes, and its name titles it until its
	// season is read again.
	renumbered := e.typ == "episode" && (e.season != f.season || e.episode != f.episode || e.end != f.end ||
		e.absolute != f.absolute || e.unnumbered != f.unnumbered || e.order != f.order || (b.wrong[e.seriesID] && e.seriesID != f.seriesID))
	if e.refreshed {
		if !renumbered {
			f.title, f.sort, f.year = e.title, e.sort, e.year
		} else if err := forgetEpisode(b.ctx, b.tx, e.id); err != nil {
			return 0, err
		}
	}
	same := e.typ == f.typ && e.rootID == f.rootID && e.key == f.key && e.parentID == f.parentID && e.seriesID == f.seriesID &&
		e.season == f.season && e.episode == f.episode && e.end == f.end && e.absolute == f.absolute &&
		e.unnumbered == f.unnumbered && e.order == f.order &&
		e.numbering == f.numbering && e.title == f.title && e.sort == f.sort && e.year == f.year &&
		e.addedAt == f.addedAt && maps.Equal(e.links, f.links) &&
		(f.typ != "video" || (e.date == f.date && e.runtime == f.runtime))
	if same && !e.gone && !e.foreign {
		return e.id, nil
	}
	if (f.typ == "movie" || f.typ == "series") && e.typ == f.typ && b.has(e) && (e.key != f.key || e.rootID != f.rootID) {
		if err := b.moveOverride(e.rootID, e.key, f.rootID, f.key); err != nil {
			return 0, err
		}
	}
	seq, err := b.tx.Seq(b.ctx)
	if err != nil {
		return 0, err
	}
	if _, err := b.tx.tx.ExecContext(b.ctx,
		`UPDATE items SET library_id = ?, root_id = ?, path_key = ?, parent_id = ?, series_id = ?, season_number = ?, episode_number = ?,
		   episode_number_end = ?, absolute_number = ?, numbering = ?, title = ?, sort_title = ?, year = ?,
		   added_at = ?, updated_seq = ?, episode_order = ?, gone_since = NULL,
		   listed = CASE WHEN ? OR (gone_since IS NOT NULL AND listed = 0) THEN NULL ELSE listed END WHERE id = ?`,
		b.lib, nullInt(f.rootID), nullString(f.key), nullInt(f.parentID), nullInt(f.seriesID), seasonOf(f), episodeOf(f),
		nullInt(int64(f.end)), nullInt(int64(f.absolute)), nullString(f.numbering), f.title, f.sort,
		nullInt(int64(f.year)), f.addedAt, seq, orderOf(f), renumbered || e.seriesID != f.seriesID || (f.typ == "episode" && e.numbering != f.numbering), e.id); err != nil {
		return 0, err
	}
	if e.libraryID != 0 && e.libraryID != b.lib {
		b.movedFrom[e.libraryID] = true
	}
	if e.foreign {
		// It came from another library with its files, and is this
		// library's now: with it a series' seasons and episodes, those
		// that are gone too. A film is in no collection of the library
		// it left: this library's are made from its films after the
		// build (SyncCollections).
		childLibs, err := b.tx.tx.QueryContext(b.ctx, `SELECT DISTINCT library_id FROM items WHERE series_id = ?2 AND library_id <> ?1 AND gone_since IS NULL`, b.lib, e.id)
		if err != nil {
			return 0, err
		}
		for childLibs.Next() {
			var libID int64
			if err := childLibs.Scan(&libID); err != nil {
				childLibs.Close()
				return 0, err
			}
			b.movedFrom[libID] = true
		}
		childLibs.Close()
		if err := childLibs.Err(); err != nil {
			return 0, err
		}
		if _, err := b.tx.tx.ExecContext(b.ctx, `UPDATE items SET library_id = ?1 WHERE series_id = ?2 AND library_id <> ?1`, b.lib, e.id); err != nil {
			return 0, err
		}
		if e.collection != 0 {
			if _, err := b.tx.tx.ExecContext(b.ctx, `UPDATE items SET collection_id = NULL WHERE id = ?`, e.id); err != nil {
				return 0, err
			}
			b.touched[e.collection] = true
		}
	}
	if e.title != f.title {
		if err := b.index(f.typ, e.id, f.title, true); err != nil {
			return 0, err
		}
		if f.typ == "series" {
			b.retitled[e.id] = true
		}
	}
	if err := b.link(e.id, e.links, f.links); err != nil {
		return 0, err
	}
	if err := b.dated(e.id, f); err != nil {
		return 0, err
	}
	b.written[e.id] = true
	if e.gone {
		e.back = true
		b.res.Added++
		// Its collection counts it again.
		b.touched[e.collection] = true
		return e.id, b.comesBack(e)
	}
	b.res.Changed++
	if e.foreign {
		// A client that has read the page that removes its library, and
		// not yet the page that moves the item, drops the item with what
		// hangs on it, and is sent that again with the item.
		return e.id, b.stampUserRows(e)
	}
	return e.id, nil
}

// comesBack finishes taking back an item that was gone. It plays its
// files again, so what it played when it went is forgotten. Its delete
// markers go: a client that has not read them yet never sees it leave. And
// every row of watch state, of My list and of track choices that hangs on
// it is stamped again, so that a client that dropped them with the item is
// sent them again (docs/04-api.md, section 5).
func (b *builder) comesBack(e *existing) error {
	for _, q := range []string{`DELETE FROM gone_files WHERE item_id = ?`, `DELETE FROM tombstones WHERE item_id = ?`} {
		if _, err := b.tx.tx.ExecContext(b.ctx, q, e.id); err != nil {
			return err
		}
	}
	return b.stampUserRows(e)
}

// stampUserRows stamps every row of watch state, of My list and of track
// choices that hangs on an item. One that says that the item was taken off
// My list, or that a choice was reset, keeps its stamp: a client that
// dropped the item holds nothing that it takes away, and the stamp is all
// that says when a person did it (inheritTitles).
func (b *builder) stampUserRows(e *existing) error {
	for _, t := range []struct{ table, item, says string }{{"user_state", "item_id", "1"}, {"user_list", "item_id", "listed_at IS NOT NULL"},
		{seriesPrefs.name, seriesPrefs.id, "sub_mode IS NOT NULL"}, {seasonPrefs.name, seasonPrefs.id, "sub_mode IS NOT NULL"}} {
		rows, err := b.tx.tx.QueryContext(b.ctx, `SELECT user_id FROM `+t.table+` WHERE `+t.item+` = ? AND `+t.says+` ORDER BY user_id`, e.id)
		if err != nil {
			return err
		}
		var users []int64
		for rows.Next() {
			var u int64
			if err := rows.Scan(&u); err != nil {
				rows.Close()
				return err
			}
			users = append(users, u)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, u := range users {
			seq, err := b.tx.Seq(b.ctx)
			if err != nil {
				return err
			}
			if _, err := b.tx.tx.ExecContext(b.ctx, `UPDATE `+t.table+` SET updated_seq = ? WHERE user_id = ? AND `+t.item+` = ?`,
				seq, u, e.id); err != nil {
				return err
			}
		}
	}
	return nil
}

// dated writes a home video's date and runtime, which its file gives.
func (b *builder) dated(id int64, f fields) error {
	if f.typ != "video" {
		return nil
	}
	_, err := b.tx.tx.ExecContext(b.ctx, `UPDATE items SET release_date = ?, runtime_ms = ? WHERE id = ?`,
		nullString(f.date), nullInt(f.runtime), id)
	return err
}

func (f DesiredFilm) typ() string {
	if f.Video {
		return "video"
	}
	return "movie"
}

// seasonOf is the season number of a season or an episode, where 0 is the
// specials, and NULL for the rest.
func seasonOf(f fields) any {
	if f.typ != "season" && f.typ != "episode" {
		return nil
	}
	return f.season
}

func episodeOf(f fields) any {
	if f.typ != "episode" || f.unnumbered {
		return nil
	}
	return f.episode
}

// orderOf is an episode without a number's episode_order: its decimal, or
// NULL (D51).
func orderOf(f fields) any {
	if !f.unnumbered || f.order == 0 {
		return nil
	}
	return f.order
}

// index keeps the search table in step with an item's title
// (docs/03-data-model.md, section 4, Search index). Seasons, whose titles
// are their numbers, are not indexed.
func (b *builder) index(typ string, id int64, title string, replace bool) error {
	if typ == "season" {
		return nil
	}
	if replace {
		return reindex(b.ctx, b.tx, id, title, "", nil)
	}
	_, err := b.tx.tx.ExecContext(b.ctx, `INSERT INTO items_fts (rowid, title) VALUES (?, ?)`, id, fold.Text(title))
	return err
}

// link makes an item's files the given ones, with their labels and parts.
func (b *builder) link(id int64, have, want map[int64]link) error {
	for f := range have {
		if _, ok := want[f]; !ok {
			if _, err := b.tx.tx.ExecContext(b.ctx, `DELETE FROM item_files WHERE item_id = ? AND file_id = ?`, id, f); err != nil {
				return err
			}
		}
	}
	for _, f := range slices.Sorted(maps.Keys(want)) {
		w := want[f]
		h, ok := have[f]
		switch {
		case !ok:
			// A file plays one item: take it from the one it played. One
			// of another library keeps a record of it, as an item that
			// goes does, so that a later build can take that item back:
			// its own library's next build finds it with no file.
			if _, err := b.tx.tx.ExecContext(b.ctx, `INSERT OR IGNORE INTO gone_files (item_id, file_id)
				SELECT l.item_id, l.file_id FROM item_files l JOIN items i ON i.id = l.item_id
				WHERE l.file_id = ?1 AND l.item_id <> ?2 AND i.library_id <> ?3`, f, id, b.lib); err != nil {
				return err
			}
			if _, err := b.tx.tx.ExecContext(b.ctx, `DELETE FROM item_files WHERE file_id = ? AND item_id <> ?`, f, id); err != nil {
				return err
			}
			if _, err := b.tx.tx.ExecContext(b.ctx, `INSERT INTO item_files (item_id, file_id, label, part) VALUES (?, ?, ?, ?)`,
				id, f, nullString(w.label), w.part); err != nil {
				return err
			}
		case h != w:
			if _, err := b.tx.tx.ExecContext(b.ctx, `UPDATE item_files SET label = ?, part = ? WHERE item_id = ? AND file_id = ?`,
				nullString(w.label), w.part, id, f); err != nil {
				return err
			}
		}
	}
	return nil
}

// goes marks an item gone, and writes its delete marker: no file makes it
// any more. Nothing of it is deleted (D59): its row stays, with the watch
// state, the listings, the track choices, the ids and the images that
// hang on it, out of every list, until a build takes it back or the sweep
// removes it for good (SweepGone). The files it played are kept in
// gone_files, and it plays none. Its children have gone before it; any
// that are left go with it, each with a marker of its own written before
// the item's (docs/03-data-model.md, section 5).
func (b *builder) goes(e *existing) error {
	var ids []int64
	rows, err := b.tx.tx.QueryContext(b.ctx, `SELECT id FROM items WHERE (parent_id = ?1 OR series_id = ?1) AND gone_since IS NULL
		ORDER BY type = 'season', id`, e.id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	ids = append(ids, e.id)
	for _, id := range ids {
		seq, err := b.tx.Seq(b.ctx)
		if err != nil {
			return err
		}
		if _, err := b.tx.tx.ExecContext(b.ctx, `INSERT INTO tombstones (seq, item_id, at) VALUES (?, ?, ?)`, seq, id, b.now); err != nil {
			return err
		}
		if _, err := b.tx.tx.ExecContext(b.ctx, `UPDATE items SET gone_since = ? WHERE id = ?`, b.now, id); err != nil {
			return err
		}
		// The files it played as the build began: another item may have
		// taken some since.
		if gone := b.items[id]; gone != nil {
			for _, f := range slices.Sorted(maps.Keys(gone.links)) {
				if _, err := b.tx.tx.ExecContext(b.ctx, `INSERT OR IGNORE INTO gone_files (item_id, file_id) VALUES (?, ?)`, id, f); err != nil {
					return err
				}
			}
			gone.went = true
			// Its collection counts it no more.
			b.touched[gone.collection] = true
		} else if _, err := b.tx.tx.ExecContext(b.ctx, `INSERT OR IGNORE INTO gone_files (item_id, file_id)
			SELECT item_id, file_id FROM item_files WHERE item_id = ?`, id); err != nil {
			return err
		}
		if _, err := b.tx.tx.ExecContext(b.ctx, `DELETE FROM item_files WHERE item_id = ?`, id); err != nil {
			return err
		}
		b.res.Removed++
	}
	return nil
}

// ItemSummary is an item as tests and reports read it back.
type ItemSummary struct {
	ID                   int64
	Type                 string
	RootID               int64
	PathKey              string
	ParentID, SeriesID   int64
	Season, Episode, End int
	Absolute             int
	Numbering            string
	Title                string
	SortTitle            string
	Year                 int
	AddedAt              int64
	UpdatedSeq           int64
	GoneSince            int64 // when it was marked gone, or 0
	FileIDs              []int64
	Files                []DesiredFile // with their labels and parts, in file order
}

// LibraryItems lists the items of a library in id order, with the files
// that play each. The items that are gone are not among them.
func (d *DB) LibraryItems(ctx context.Context, libraryID int64) ([]ItemSummary, error) {
	return d.LibraryItemsIn(ctx, libraryID, nil)
}

// GoneItems lists the items of a library that are gone, in id order:
// those that no file makes any more, kept until the sweep
// (docs/06-library-and-metadata.md, section 5). FileIDs are the files
// each played when it went.
func (d *DB) GoneItems(ctx context.Context, libraryID int64) ([]ItemSummary, error) {
	return d.libraryItems(ctx, libraryID, nil, true)
}

// LibraryItemsIn lists the items of a library that a scope holds, as
// LibraryItems does: films and series by their folders, seasons and
// episodes by their series'. A nil scope is the whole library; collections
// are in no scope but that.
func (d *DB) LibraryItemsIn(ctx context.Context, libraryID int64, scope Scope) ([]ItemSummary, error) {
	return d.libraryItems(ctx, libraryID, scope, false)
}

func (d *DB) libraryItems(ctx context.Context, libraryID int64, scope Scope, gone bool) ([]ItemSummary, error) {
	played, state := `SELECT file_id, part, label FROM item_files WHERE item_id = i.id`, `i.gone_since IS NULL`
	if gone {
		played, state = `SELECT file_id, 0 AS part, NULL AS label FROM gone_files WHERE item_id = i.id`, `i.gone_since IS NOT NULL`
	}
	query := `SELECT i.id, i.type, i.root_id, i.path_key, i.parent_id, i.series_id, i.season_number, i.episode_number,
		   i.episode_number_end, i.absolute_number, i.numbering, i.title, i.sort_title, i.year, i.added_at, i.updated_seq,
		   (SELECT group_concat(file_id || ':' || part || ':' || COALESCE(label, ''), char(31))
		      FROM (` + played + ` ORDER BY file_id)), COALESCE(i.gone_since, 0)
		 FROM items i`
	args := []any{libraryID}
	where := ` WHERE i.library_id = ? AND ` + state
	if scope != nil {
		cond, more := scope.where("o.root_id", "o.path_key")
		query += ` JOIN items o ON o.id = COALESCE(i.series_id, i.id)`
		where += ` AND ` + cond
		args = append(args, more...)
	}
	rows, err := d.r.QueryContext(ctx, query+where+` ORDER BY i.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("db: read items: %w", err)
	}
	defer rows.Close()
	var out []ItemSummary
	for rows.Next() {
		var it ItemSummary
		var root, parent, series, season, episode, end, absolute, year sql.NullInt64
		var key, numbering, files sql.NullString
		if err := rows.Scan(&it.ID, &it.Type, &root, &key, &parent, &series, &season, &episode, &end, &absolute,
			&numbering, &it.Title, &it.SortTitle, &year, &it.AddedAt, &it.UpdatedSeq, &files, &it.GoneSince); err != nil {
			return nil, fmt.Errorf("db: read items: %w", err)
		}
		it.RootID, it.PathKey, it.ParentID, it.SeriesID = root.Int64, key.String, parent.Int64, series.Int64
		it.Season, it.Episode, it.End, it.Absolute = int(season.Int64), int(episode.Int64), int(end.Int64), int(absolute.Int64)
		it.Numbering, it.Year = numbering.String, int(year.Int64)
		for _, f := range strings.Split(files.String, "\x1f") {
			idPart, rest, ok := strings.Cut(f, ":")
			if !ok {
				continue
			}
			partStr, label, _ := strings.Cut(rest, ":")
			id, _ := strconv.ParseInt(idPart, 10, 64)
			part, _ := strconv.Atoi(partStr)
			it.FileIDs = append(it.FileIDs, id)
			it.Files = append(it.Files, DesiredFile{ID: id, Label: label, Part: part})
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// Tombstone is a deleted item, at the sequence value of its deletion.
type Tombstone struct{ Seq, ItemID int64 }

// TombstonesSince lists the deletions after a sequence value, in order
// (docs/03-data-model.md, section 6, what changed since a sequence).
func (d *DB) TombstonesSince(ctx context.Context, since int64, limit int) ([]Tombstone, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT seq, item_id FROM tombstones WHERE seq > ? ORDER BY seq, item_id LIMIT ?`, since, limit)
	if err != nil {
		return nil, fmt.Errorf("db: read tombstones: %w", err)
	}
	defer rows.Close()
	var out []Tombstone
	for rows.Next() {
		var t Tombstone
		if err := rows.Scan(&t.Seq, &t.ItemID); err != nil {
			return nil, fmt.Errorf("db: read tombstones: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SearchTitles lists the ids of items whose title holds q, as the search
// table finds them: q is matched as a phrase, never as FTS syntax. An item
// that is gone keeps its row in the search table, and is not found.
func (d *DB) SearchTitles(ctx context.Context, q string) ([]int64, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT f.rowid FROM items_fts f JOIN items i ON i.id = f.rowid
		WHERE items_fts MATCH ? AND i.gone_since IS NULL ORDER BY f.rowid`,
		`"`+strings.ReplaceAll(fold.Text(q), `"`, `""`)+`"`)
	if err != nil {
		return nil, fmt.Errorf("db: search: %w", err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// bumpMovedAccess raises access_gen for every limited person who can see a
// library an item moved out of and cannot see the library it moved into
// (b.lib). The item kept its id when it moved, so without a reset their
// local copy would keep a stale card (D99).
func (b *builder) bumpMovedAccess() error {
	if len(b.movedFrom) == 0 {
		return nil
	}
	var in strings.Builder
	args := make([]any, 0, len(b.movedFrom)+1)
	for i, libID := range slices.Sorted(maps.Keys(b.movedFrom)) {
		if i > 0 {
			in.WriteByte(',')
		}
		in.WriteByte('?')
		args = append(args, libID)
	}
	args = append(args, b.lib)
	_, err := b.tx.tx.ExecContext(b.ctx, `UPDATE users SET access_gen = access_gen + 1
		WHERE is_admin = 0 AND all_libraries = 0
		  AND EXISTS (SELECT 1 FROM user_libraries ul WHERE ul.user_id = users.id AND ul.library_id IN (`+in.String()+`))
		  AND NOT EXISTS (SELECT 1 FROM user_libraries ul WHERE ul.user_id = users.id AND ul.library_id = ?)`, args...)
	return err
}

func btoi(b bool) int64 {
	if b {
		return 1
	}
	return 0
}
