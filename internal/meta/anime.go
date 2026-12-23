// SPDX-License-Identifier: GPL-3.0-or-later

package meta

import (
	"bufio"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/tasks"
)

// AnimeFile is one of the two files of the anime profile, which the server
// downloads only after an admin agrees (D54;
// docs/06-library-and-metadata.md, sections 6.4 and 6.5).
type AnimeFile struct {
	Name    string        `json:"name"`
	URL     string        `json:"url"`     // where it is downloaded from
	Source  string        `json:"source"`  // the project that publishes it
	Licence string        `json:"licence"` // "" when it names none
	Every   time.Duration `json:"-"`       // how often it is fetched at most
	table   string        // "titles" or "map"
}

// AnimeFiles are the two files, as checked against their projects on 28
// November 2026 (section 6.4 there).
var AnimeFiles = []AnimeFile{
	{Name: "anime-offline-database.jsonl",
		URL:     "https://github.com/manami-project/anime-offline-database/releases/latest/download/anime-offline-database.jsonl",
		Source:  "https://github.com/manami-project/anime-offline-database",
		Licence: "Open Database License 1.0 (ODbL); its contents under the Database Contents License 1.0 (DbCL)",
		Every:   7 * 24 * time.Hour, table: "titles"},
	{Name: "anime-list-master.xml",
		URL:    "https://raw.githubusercontent.com/Anime-Lists/anime-lists/master/anime-list-master.xml",
		Source: "https://github.com/Anime-Lists/anime-lists",
		Every:  24 * time.Hour, table: "map"},
}

// AnimeSetting is the setting by which an admin agrees to the files'
// download: "on", or absent.
const AnimeSetting = "anime_files"

const (
	// maxAnimeFile is the most a file's download may be.
	maxAnimeFile = 512 << 20
	// maxAnimeLine is the longest line of the titles' file read.
	maxAnimeLine = 1 << 20
	// animeBatch is how many rows each write holds.
	animeBatch = 1000
	// animeRetry is how long a file whose download failed waits.
	animeRetry = time.Hour
)

// Anime downloads the anime profile's files and reads them into the
// database, as a stream, never whole: the background work of kind anime.
type Anime struct {
	db   *db.DB
	log  *slog.Logger
	http *http.Client
	now  func() time.Time
	urls map[string]string // a file's address, other than its own in tests
	// limit is the most a file's download may be.
	limit int64
	// Queued, when set, is called after downloads were queued.
	Queued func()
	// Changed, when set, is called after a file was read anew while both
	// are held, and after what was read from them was dropped: libraries
	// with the anime profile are matched and mapped again by it
	// (AnimeChanged).
	Changed func(ctx context.Context) error
}

// changedKey is the task that tells Changed of the files dropped.
const changedKey = "changed"

// NewAnime makes the downloader.
func NewAnime(d *db.DB, log *slog.Logger) *Anime {
	return &Anime{db: d, log: log, now: time.Now, urls: map[string]string{}, limit: maxAnimeFile, http: &http.Client{Timeout: 10 * time.Minute}}
}

// SetURL points a file at another address, for tests.
func (a *Anime) SetURL(name, url string) { a.urls[name] = url }

// Files are the two files, with their sources and licences.
func (a *Anime) Files() []AnimeFile { return AnimeFiles }

// Enabled reports whether an admin agreed to the files' download.
func (a *Anime) Enabled(ctx context.Context) (bool, error) {
	v, _, err := a.db.Setting(ctx, AnimeSetting)
	return v == "on", err
}

// Kind is the downloader's kind of background work: one at a time.
func (a *Anime) Kind() tasks.Kind { return tasks.Kind{Name: "anime", Limit: 1, Run: a.run} }

// Queue queues the download of each file that is due: never read, or
// read longer ago than its file is fetched at most, and not failed in the
// last hour. Nothing is queued while no admin has agreed.
func (a *Anime) Queue(ctx context.Context) (int, error) {
	if ok, err := a.Enabled(ctx); err != nil || !ok {
		return 0, err
	}
	have, err := a.db.AnimeSources(ctx)
	if err != nil {
		return 0, err
	}
	now := a.now()
	n := 0
	for _, f := range AnimeFiles {
		s := have[f.Name]
		if s.FetchedAt > 0 && now.Sub(time.UnixMilli(s.FetchedAt)) < f.Every {
			continue
		}
		if s.TriedAt > 0 && now.Sub(time.UnixMilli(s.TriedAt)) < animeRetry {
			continue
		}
		if err := a.db.AddTask(ctx, "anime", "file:"+f.Name, 0, "", now.UnixMilli()); err != nil {
			return n, err
		}
		n++
	}
	if n > 0 && a.Queued != nil {
		a.Queued()
	}
	return n, nil
}

// run downloads one file, unless no admin agrees any more.
func (a *Anime) run(ctx context.Context, t db.Task) error {
	if t.Key == changedKey {
		if a.Changed == nil {
			return nil
		}
		return a.Changed(ctx)
	}
	if ok, err := a.Enabled(ctx); err != nil || !ok {
		return err
	}
	name := strings.TrimPrefix(t.Key, "file:")
	for _, f := range AnimeFiles {
		if f.Name == name {
			err := a.fetch(ctx, f)
			if err != nil && ctx.Err() == nil {
				if ferr := a.db.AnimeFailed(ctx, f.Name, err.Error(), a.now().UnixMilli()); ferr != nil {
					a.log.Error("cannot record a failed download", "file", f.Name, "err", ferr)
				}
			}
			return err
		}
	}
	return nil
}

// errUnchanged stops a download whose file is the one held.
var errUnchanged = errors.New("anime: the file is unchanged")

// releaseTag is the tag of a release that a "latest" address redirects to.
var releaseTag = regexp.MustCompile(`/releases/download/([^/]+)/`)

// fetch downloads a file and reads it into its table, unless it is the
// one held: a release whose tag is the same, or an answer 304 to the ETag
// held.
func (a *Anime) fetch(ctx context.Context, f AnimeFile) error {
	have, err := a.db.AnimeSources(ctx)
	if err != nil {
		return err
	}
	held := have[f.Name]
	url := f.URL
	if u := a.urls[f.Name]; u != "" {
		url = u
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	if held.Version != "" && held.FetchedAt > 0 && !strings.HasPrefix(held.Version, "tag:") {
		req.Header.Set("If-None-Match", held.Version)
	}
	tag := ""
	client := *a.http
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("anime: too many redirects")
		}
		if via[0].URL.Scheme == "https" && r.URL.Scheme != "https" {
			return fmt.Errorf("anime: %s: the download was sent to an address without TLS", f.Name)
		}
		if m := releaseTag.FindStringSubmatch(r.URL.Path); m != nil && tag == "" {
			tag = "tag:" + m[1]
			if tag == held.Version && held.FetchedAt > 0 {
				return errUnchanged
			}
		}
		return nil
	}
	resp, err := client.Do(req)
	if errors.Is(err, errUnchanged) {
		return a.db.AnimeUnchanged(ctx, f.Name, a.now().UnixMilli())
	}
	if err != nil {
		return fmt.Errorf("anime: %s: %w", f.Name, err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotModified:
		return a.db.AnimeUnchanged(ctx, f.Name, a.now().UnixMilli())
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("anime: %s: the server answered %d", f.Name, resp.StatusCode)
	}
	// Where the end of the connection is the end of the file, a download
	// cut short reads as a whole file, and would replace what is held with
	// part of it.
	if resp.ProtoMajor == 1 && resp.ContentLength < 0 && len(resp.TransferEncoding) == 0 && !resp.Uncompressed {
		return fmt.Errorf("anime: %s: the answer gives no length, so a download cut short could not be told from a whole file", f.Name)
	}
	version := tag
	if version == "" {
		version = resp.Header.Get("ETag")
	}
	gen, err := a.db.BeginAnimeImport(ctx, f.Name, f.table)
	if err != nil {
		return err
	}
	// One byte past the limit is read, to tell a file that is too large
	// from one that ends there.
	body := &io.LimitedReader{R: resp.Body, N: a.limit + 1}
	var entries int
	if f.table == "titles" {
		entries, err = a.readTitles(ctx, body, gen)
	} else {
		entries, err = a.readMap(ctx, body, gen)
	}
	if body.N == 0 {
		return fmt.Errorf("anime: %s: the file is larger than %d bytes", f.Name, a.limit)
	}
	if err != nil {
		return fmt.Errorf("anime: %s: %w", f.Name, err)
	}
	// An empty answer, or an error page sent with 200, reads as a file
	// with nothing in it, which would replace everything held with
	// nothing.
	if entries == 0 {
		return fmt.Errorf("anime: %s: the file holds no entry that can be read", f.Name)
	}
	// An admin who withdrew meanwhile had what was read dropped: so is
	// what this download read.
	if ok, err := a.Enabled(ctx); err != nil || !ok {
		if err == nil {
			err = a.db.DropAnime(ctx)
		}
		return err
	}
	if err := a.db.FinishAnimeImport(ctx, f.Name, f.table, gen, version, entries, a.now().UnixMilli()); err != nil {
		return err
	}
	a.log.Info("anime file read", "file", f.Name, "version", strings.TrimPrefix(version, "tag:"), "entries", entries)
	if held, err := a.db.AnimeHeld(ctx); err != nil || !held || a.Changed == nil {
		return err
	}
	if err := a.Changed(ctx); err != nil && ctx.Err() == nil {
		a.log.Error("cannot match and map the anime libraries again", "err", err)
	}
	return nil
}

// Drop removes what was read from the files, as when an admin no longer
// agrees to their download, and queues Changed, which numbers the anime
// libraries' series again without Anime-Lists.
func (a *Anime) Drop(ctx context.Context) error {
	if err := a.db.DropAnime(ctx); err != nil {
		return err
	}
	if a.Changed == nil {
		return nil
	}
	if err := a.db.AddTask(ctx, "anime", changedKey, 0, "", a.now().UnixMilli()); err != nil {
		return err
	}
	if a.Queued != nil {
		a.Queued()
	}
	return nil
}

// AnimeChanged is what follows a change of the anime files
// (docs/06-library-and-metadata.md, section 6.5): with both files held,
// every film and series of a library with the anime profile that may be
// searched for is matched again, the files first (Matcher.QueueAnime);
// and every series of such a library that has an AniDB id is built again
// by remap, which numbers it by Anime-Lists' entry as it now is.
func AnimeChanged(d *db.DB, m *Matcher, remap func(ctx context.Context, libraryID, seriesID int64) error) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		if held, err := d.AnimeHeld(ctx); err != nil {
			return err
		} else if held {
			if _, err := m.QueueAnime(ctx, 0); err != nil {
				return err
			}
		}
		if remap == nil {
			return nil
		}
		series, err := d.AnimeSeries(ctx)
		if err != nil {
			return err
		}
		for _, r := range series {
			if err := remap(ctx, r[0], r[1]); err != nil && !errors.Is(err, db.ErrNotFound) {
				return err
			}
		}
		return nil
	}
}

// anidbOf is an AniDB entry's id in a source's address, or 0.
func anidbOf(sources []string) int {
	for _, s := range sources {
		if rest, ok := strings.CutPrefix(s, "https://anidb.net/anime/"); ok {
			if n, err := strconv.Atoi(rest); err == nil && n > 0 {
				return n
			}
		}
	}
	return 0
}

// readTitles reads anime-offline-database's JSON lines: the first line
// holds the file's own data, and each one after it an anime. Of each anime
// that AniDB has, its title and synonyms are kept, normalised, with its
// type and year. A line that cannot be read is left out. It returns how
// many anime it kept.
func (a *Anime) readTitles(ctx context.Context, r io.Reader, gen int) (int, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), maxAnimeLine)
	var batch []db.AnimeTitle
	kept, line := 0, 0
	for sc.Scan() {
		if line++; line == 1 {
			continue // the file's own data
		}
		var e struct {
			Sources     []string `json:"sources"`
			Title       string   `json:"title"`
			Type        string   `json:"type"`
			Synonyms    []string `json:"synonyms"`
			AnimeSeason struct {
				Year int `json:"year"`
			} `json:"animeSeason"`
		}
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		id := anidbOf(e.Sources)
		if id == 0 {
			continue
		}
		kept++
		seen := map[string]bool{}
		for _, name := range append([]string{e.Title}, e.Synonyms...) {
			if n := normalise(name); n != "" && !seen[n] {
				seen[n] = true
				batch = append(batch, db.AnimeTitle{Title: n, AniDB: id, Type: e.Type, Year: e.AnimeSeason.Year})
			}
		}
		if len(batch) >= animeBatch {
			if err := a.db.AddAnimeTitles(ctx, gen, batch); err != nil {
				return 0, err
			}
			batch = batch[:0]
		}
	}
	if err := sc.Err(); err != nil {
		return 0, err
	}
	return kept, a.db.AddAnimeTitles(ctx, gen, batch)
}

// readMap reads Anime-Lists' XML, one anime element at a time: of each
// entry, its AniDB id and TMDB's series, season and offset, or its films.
// An entry that names nothing at TMDB is left out. It returns how many it
// kept.
func (a *Anime) readMap(ctx context.Context, r io.Reader, gen int) (int, error) {
	dec := xml.NewDecoder(r)
	var batch []db.AnimeMap
	kept := 0
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, err
		}
		el, ok := tok.(xml.StartElement)
		if !ok || el.Name.Local != "anime" {
			continue
		}
		m := db.AnimeMap{TMDBSeason: -1}
		for _, at := range el.Attr {
			n, nerr := strconv.Atoi(strings.TrimSpace(at.Value))
			switch at.Name.Local {
			case "anidbid":
				m.AniDB = n
			case "tmdbtv":
				m.TMDBTV = n
			case "tmdbseason":
				if nerr == nil {
					m.TMDBSeason = n
				}
			case "tmdboffset":
				m.TMDBOffset = n
			case "tmdbid":
				m.TMDBMovies = strings.TrimSpace(at.Value)
			}
		}
		if err := dec.Skip(); err != nil {
			return 0, err
		}
		if m.AniDB <= 0 || (m.TMDBTV <= 0 && m.TMDBMovies == "") {
			continue
		}
		kept++
		if batch = append(batch, m); len(batch) >= animeBatch {
			if err := a.db.AddAnimeMaps(ctx, gen, batch); err != nil {
				return 0, err
			}
			batch = batch[:0]
		}
	}
	return kept, a.db.AddAnimeMaps(ctx, gen, batch)
}
