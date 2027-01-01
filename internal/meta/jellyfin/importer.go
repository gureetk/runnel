// SPDX-License-Identifier: GPL-3.0-or-later

package jellyfin

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/model"
	"github.com/gureetk/runnel/internal/tasks"
)

// MissingShown is how many rows that did not join a report shows, unless
// every row is asked for (docs/04-api.md, section 8.5).
const MissingShown = 100

// ErrRunning is returned when an import is asked for while one runs.
var ErrRunning = errors.New("jellyfin: an import is running")

// ErrNoReport is returned when no import has run.
var ErrNoReport = errors.New("jellyfin: no import has run")

// RequestError is a request that cannot be run as it is: the message says
// why.
type RequestError struct{ Msg string }

func (e *RequestError) Error() string { return e.Msg }

// PathMap rewrites the start of Jellyfin's paths, for a Jellyfin that sees
// the files at other paths, as in a container.
type PathMap struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Request is an import to run (docs/06-library-and-metadata.md, section 7).
type Request struct {
	URL, APIKey string
	Users       map[string]string // a Jellyfin user's name -> the name of a person here
	Paths       []PathMap
	DryRun      bool
}

// Missing is a row of Jellyfin's that did not join an item here.
type Missing struct {
	Type   string `json:"type"` // movie, series or episode
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Report is what an import found and did, or would do in a dry run.
type Report struct {
	State      string         `json:"state"` // running, done or failed
	DryRun     bool           `json:"dry_run"`
	At         int64          `json:"at"`
	FinishedAt *int64         `json:"finished_at"`
	Version    string         `json:"version"`
	Joined     int            `json:"joined"`     // films and episodes
	NotJoined  int            `json:"not_joined"` // films and episodes
	Series     int            `json:"series_joined"`
	SeriesNot  int            `json:"series_not_joined"`
	Matches    int            `json:"matches"`            // films and series whose provider ids are written
	States     map[string]int `json:"states"`             // by the name of the person here
	Added      int            `json:"added"`              // films, episodes and home videos whose added date is written
	Listed     map[string]int `json:"listed"`             // favourites put on My list, by the name of the person here
	LeftOut    *int           `json:"favorites_left_out"` // favourites of kinds that do not go on My list; nil when Jellyfin could not count them
	Missing    []Missing      `json:"missing"`
	MoreMissed int            `json:"missing_more"`
	Error      *string        `json:"error"`
}

// Gate is the playback gate, which the import waits at between pages.
type Gate interface {
	Wait(ctx context.Context) error
}

// Importer runs the import as the background queue's one task of kind
// "import" (docs/06-library-and-metadata.md, section 9), and keeps the last
// run's report in the data directory.
type Importer struct {
	db   *db.DB
	file string
	gate Gate
	log  *slog.Logger
	// Now is the clock and HTTP the client for Jellyfin's calls: time.Now
	// and a client that times out after a minute, unless a test sets them.
	Now  func() time.Time
	HTTP *http.Client
	// Queued, when set, is called after an import was queued.
	Queued func()
	// Matched, when set, is called after an import that wrote provider
	// ids, so that their metadata is fetched.
	Matched func(ctx context.Context)

	mu      sync.Mutex
	current *Report  // the queued or running import's, or nil
	req     *Request // what that import was asked, with Jellyfin's key: nowhere but here
	begun   bool     // the queue has given that import to a worker
}

// NewImporter keeps its report under dataDir/import.
func NewImporter(d *db.DB, dataDir string, gate Gate, log *slog.Logger) *Importer {
	return &Importer{db: d, file: filepath.Join(dataDir, "import", "jellyfin-report.json"), gate: gate, log: log, Now: time.Now}
}

// Kind is the import's kind of background work, one at a time.
func (im *Importer) Kind() tasks.Kind { return tasks.Kind{Name: "import", Limit: 1, Run: im.runTask} }

// queued is what the import's task keeps in the database: enough to say of
// a run that a restart ended which one it was. What was asked is not in it,
// because Jellyfin's key is: the key is in this process's memory and
// nowhere else (D115).
type queued struct {
	DryRun bool  `json:"dry_run"`
	At     int64 `json:"at"`
}

// errStopped is why a run that a restart ended failed.
var errStopped = errors.New("The server stopped before this import had ended. It keeps Jellyfin's key in memory only, so it cannot go on by itself: start the import again. What was written stays, and nothing is written twice.")

// errCanceled is why a run that was taken out of the queue failed.
var errCanceled = errors.New("The import was cancelled before it began.")

// errBroken is why a run that a fault of the server's own ended failed.
var errBroken = errors.New("The import stopped on a fault of the server's own, which its log tells more of. What was written stays, and nothing is written twice: it can be started again.")

type person struct {
	jellyfinID, here string
	id               int64
}

// Start checks a request against Jellyfin and the people here, at once,
// and then queues the import. It returns a *RequestError, ErrBadKey, an
// *UpstreamError or ErrRunning when it queues nothing.
func (im *Importer) Start(ctx context.Context, req Request) error {
	if im.busy(ctx) {
		return ErrRunning
	}
	c, err := New(req.URL, req.APIKey, im.HTTP)
	if err != nil {
		return &RequestError{strings.TrimPrefix(err.Error(), "jellyfin: ")}
	}
	for i, p := range req.Paths {
		if !path.IsAbs(p.From) || !path.IsAbs(p.To) {
			return &RequestError{"a path to rewrite goes from an absolute path to an absolute path"}
		}
		req.Paths[i] = PathMap{From: path.Clean(p.From), To: path.Clean(p.To)}
	}
	version, people, err := im.resolve(ctx, c, req)
	if err != nil {
		return err
	}
	rep := newReport(req.DryRun, version, people, im.Now())
	payload, err := json.Marshal(queued{rep.DryRun, rep.At})
	if err != nil {
		return err
	}
	im.mu.Lock()
	defer im.mu.Unlock()
	if im.current != nil {
		return ErrRunning
	}
	// One that ended while Jellyfin was asked has its task for a moment yet,
	// and a task that runs takes no new payload.
	if n, err := im.db.CountTasks(ctx, "import", "queued", "running"); err != nil {
		return err
	} else if n > 0 {
		return ErrRunning
	}
	if err := im.db.AddTask(ctx, "import", "jellyfin", 0, string(payload), im.Now().UnixMilli()); err != nil {
		return err
	}
	im.current, im.req, im.begun = rep, &req, false
	if im.Queued != nil {
		im.Queued()
	}
	return nil
}

func newReport(dry bool, version string, people []person, now time.Time) *Report {
	rep := &Report{State: "running", DryRun: dry, At: now.UnixMilli(), Version: version, States: map[string]int{}, Listed: map[string]int{}, LeftOut: new(int)}
	for _, p := range people {
		rep.States[p.here], rep.Listed[p.here] = 0, 0
	}
	return rep
}

// Recover ends the import that was queued or running when the server last
// stopped: its key went with that process, so nothing can carry it on, and
// its report says that it failed and why. It is called at start, before the
// queue runs. A version before this one kept the whole request in the task,
// the key with it: such a task ends the same way, and is taken out of the
// database, key and all.
func (im *Importer) Recover(ctx context.Context) error {
	payloads, err := im.db.DropTasks(ctx, "import")
	if err != nil || len(payloads) == 0 {
		return err
	}
	var was queued
	// One that cannot be read is still an import that ended.
	_ = json.Unmarshal([]byte(payloads[0]), &was)
	if last, err := im.last(); err == nil && was.At != 0 && last.At == was.At && last.FinishedAt != nil {
		return nil // it had ended, and only the queue had not written so
	}
	rep := newReport(was.DryRun, "", nil, im.Now())
	if was.At != 0 {
		rep.At = was.At
	}
	im.finish(rep, errStopped, 0)
	return nil
}

// busy reports whether an import is queued or running.
func (im *Importer) busy(ctx context.Context) bool {
	im.settle(ctx)
	im.mu.Lock()
	running := im.current != nil
	im.mu.Unlock()
	if running {
		return true
	}
	n, err := im.db.CountTasks(ctx, "import", "queued", "running")
	return err != nil || n > 0
}

// settle ends an import whose task an admin took out of the queue before a
// worker had it (docs/04-api.md, section 8.3): nothing else would, and the
// key would stay in memory and the next import be refused until a restart.
func (im *Importer) settle(ctx context.Context) {
	im.mu.Lock()
	rep := im.current
	if rep == nil || im.begun {
		im.mu.Unlock()
		return
	}
	n, err := im.db.CountTasks(ctx, "import", "queued", "running")
	canceled := err == nil && n == 0
	if canceled {
		im.begun = true // one caller ends it
	}
	im.mu.Unlock()
	if canceled {
		im.finish(rep, errCanceled, 0)
	}
}

// resolve reads Jellyfin's version and users, and finds the people that
// the request maps them to.
func (im *Importer) resolve(ctx context.Context, c *Client, req Request) (string, []person, error) {
	version, err := c.Version(ctx)
	if err != nil {
		return "", nil, err
	}
	theirs, err := c.Users(ctx)
	if err != nil {
		return "", nil, err
	}
	ours, err := im.db.Users(ctx)
	if err != nil {
		return "", nil, err
	}
	var people []person
	for _, name := range sortedKeys(req.Users) {
		p := person{here: req.Users[name]}
		for _, u := range theirs {
			if strings.EqualFold(u.Name, name) {
				p.jellyfinID = u.ID
			}
		}
		for _, u := range ours {
			if strings.EqualFold(u.Name, p.here) {
				p.id, p.here = u.ID, u.Name
			}
		}
		switch {
		case p.jellyfinID == "":
			return "", nil, &RequestError{"Jellyfin has no user named " + name}
		case p.id == 0:
			return "", nil, &RequestError{"there is no person named " + p.here + " here"}
		}
		people = append(people, p)
	}
	return version, people, nil
}

// runTask runs a queued import. A failure is the report's, not the
// queue's: the import is not tried again by itself. A run that the
// server's stop cuts short ends as failed at the next start (Recover).
// A panic ends the run as failed too. Left to the queue, which tries a
// task again, the run would be the current one until a restart, with its
// key, and would count everything a second time.
func (im *Importer) runTask(ctx context.Context, t db.Task) error {
	im.mu.Lock()
	rep, req := im.current, im.req
	im.begun = true
	im.mu.Unlock()
	start := time.Now()
	defer func() {
		v := recover()
		if v == nil {
			return
		}
		said := fmt.Sprint(v)
		if req != nil {
			said = strings.ReplaceAll(said, req.APIKey, "…")
		}
		im.log.Error("panic in the Jellyfin import", "panic", said, "stack", string(debug.Stack()))
		im.mu.Lock()
		running := rep != nil && im.current == rep
		im.mu.Unlock()
		if running {
			im.finish(rep, errBroken, time.Since(start))
		}
	}()
	if rep == nil || req == nil {
		// A task that no Start of this process queued, which Recover had
		// not taken out.
		im.finish(newReport(false, "", nil, im.Now()), errStopped, 0)
		return nil
	}
	err := func() error {
		c, err := New(req.URL, req.APIKey, im.HTTP)
		if err != nil {
			return err
		}
		version, people, err := im.resolve(ctx, c, Request{Users: req.Users})
		if err != nil {
			return err
		}
		im.mu.Lock()
		rep.Version = version
		for _, p := range people {
			rep.States[p.here] += 0
			rep.Listed[p.here] += 0
		}
		im.mu.Unlock()
		return im.passes(ctx, c, Request{Paths: req.Paths, DryRun: req.DryRun}, people, rep)
	}()
	if ctx.Err() != nil {
		im.mu.Lock()
		im.current, im.req = nil, nil
		im.mu.Unlock()
		return ctx.Err()
	}
	im.mu.Lock()
	matched := err == nil && !req.DryRun && rep.Matches > 0
	im.mu.Unlock()
	im.finish(rep, err, time.Since(start))
	if matched && im.Matched != nil {
		im.Matched(ctx)
	}
	return nil
}

// finish ends a run: its report is kept, its key is forgotten, and the next
// import may start.
func (im *Importer) finish(rep *Report, err error, took time.Duration) {
	im.mu.Lock()
	at := im.Now().UnixMilli()
	rep.FinishedAt = &at
	rep.State = "done"
	if err != nil {
		rep.State = "failed"
		msg := err.Error()
		rep.Error = &msg
	}
	final := *rep
	im.mu.Unlock()
	leftOut := any("unknown")
	if final.LeftOut != nil {
		leftOut = *final.LeftOut
	}
	if werr := im.save(final); werr != nil {
		im.log.Error("cannot keep the Jellyfin import's report", "err", werr)
	}
	im.mu.Lock()
	im.current, im.req = nil, nil
	im.mu.Unlock()
	// A run holds every joined item and a page at a time; give what it
	// freed back before idling (docs/02-architecture.md, section 8).
	db.FreeMemory()
	im.log.Info("Jellyfin import "+final.State, "dry_run", final.DryRun, "joined", final.Joined, "not_joined", final.NotJoined,
		"series_joined", final.Series, "series_not_joined", final.SeriesNot, "matches", final.Matches, "states", final.States,
		"added", final.Added, "listed", final.Listed, "favorites_left_out", leftOut, "ms", took.Milliseconds(), "err", err)
}

// Report is the queued or running import's report, or else the last
// one's, read from the data directory; all of its rows that did not join
// with full, and otherwise the first MissingShown. ErrNoReport: no import
// has run.
func (im *Importer) Report(ctx context.Context, full bool) (Report, error) {
	im.settle(ctx)
	im.mu.Lock()
	var rep Report
	running := im.current != nil
	if running {
		rep = *im.current
		rep.Missing = append([]Missing(nil), im.current.Missing...)
		rep.States, rep.Listed = maps.Clone(im.current.States), maps.Clone(im.current.Listed)
		if rep.State != "running" {
			// It is ending. Whoever reads that it is done may start the
			// next at once, so it is not said before that one is taken.
			rep.State, rep.FinishedAt, rep.Error = "running", nil, nil
		}
	}
	im.mu.Unlock()
	if !running && im.busy(ctx) {
		// It has ended, and the queue has yet to write so: until then
		// another is refused.
		return Report{State: "running", States: map[string]int{}, Listed: map[string]int{}, LeftOut: new(int), Missing: []Missing{}}, nil
	}
	if !running {
		var err error
		if rep, err = im.last(); err != nil {
			return Report{}, err
		}
	}
	if !full && len(rep.Missing) > MissingShown {
		rep.MoreMissed, rep.Missing = len(rep.Missing)-MissingShown, rep.Missing[:MissingShown]
	}
	if rep.Missing == nil {
		rep.Missing = []Missing{}
	}
	if rep.Listed == nil {
		// A report of a version before this one, which brought no favourites.
		rep.Listed, rep.LeftOut = map[string]int{}, new(int)
	}
	return rep, nil
}

// last is the last import's report, read from the data directory, or
// ErrNoReport.
func (im *Importer) last() (Report, error) {
	b, err := os.ReadFile(im.file)
	if errors.Is(err, os.ErrNotExist) {
		return Report{}, ErrNoReport
	}
	if err != nil {
		return Report{}, err
	}
	var rep Report
	if err := json.Unmarshal(b, &rep); err != nil {
		return Report{}, fmt.Errorf("jellyfin: read the last report: %w", err)
	}
	return rep, nil
}

// passes lists Jellyfin's items, joins them, and writes what they carry, or
// counts it in a dry run. The first pass lists them for no user, which is
// every item the key sees: it joins them, counts what joined, and writes the
// provider ids. Jellyfin leaves out of a user's listing what that user may
// not see, so a pass for a person is for their play state alone, and an
// item that no person's listing holds is still joined. An item that a
// person's pass holds and the first did not is joined there. It waits at
// the playback gate before each page. The days that items were added and
// the favourites are gathered on the way, the earliest day where two rows
// of Jellyfin's are one item here, and written last, each once.
func (im *Importer) passes(ctx context.Context, c *Client, req Request, people []person, rep *Report) error {
	libs, err := im.db.Libraries(ctx, db.AllAccess())
	if err != nil {
		return err
	}
	var roots []model.Root
	for _, l := range libs {
		roots = append(roots, l.Roots...)
	}
	// Longer paths first, so that the deepest root that holds a path wins.
	sort.Slice(roots, func(i, j int) bool { return len(roots[i].Path) > len(roots[j].Path) })
	seen := map[string]bool{}        // Jellyfin's item ids that were joined, or counted as not
	joined := map[string]db.Joined{} // Jellyfin's item id -> the item here, once joined
	dry := db.NewDryStates()         // what a dry run's earlier pages would have written
	added := map[int64]db.ImportAdded{}
	listed := map[[2]int64]int64{} // the person here and the item -> the day it was added there, or 0
	for _, p := range append([]person{{}}, people...) {
		if p.id != 0 {
			n, err := c.OtherFavorites(ctx, p.jellyfinID)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			im.mu.Lock()
			switch {
			case err != nil:
				// The count only informs: an import that would do all its work
				// does not fail for it.
				im.log.Warn("Jellyfin could not count the favourites that the import leaves out", "person", p.here, "err", err)
				rep.LeftOut = nil
			case rep.LeftOut != nil:
				// A new number: a report handed out holds the one before.
				sum := *rep.LeftOut + n
				rep.LeftOut = &sum
			}
			im.mu.Unlock()
		}
		for offset := 0; ; {
			if err := im.gate.Wait(ctx); err != nil {
				return err
			}
			page, err := c.Items(ctx, p.jellyfinID, offset)
			if err != nil {
				return err
			}
			var matches []db.ImportMatch
			var states []db.ImportState
			for _, it := range page.Items {
				at := it.Added()
				if at > im.Now().UnixMilli() {
					at = 0 // a clock was wrong there: it says nothing
				}
				if !seen[it.ID] {
					seen[it.ID] = true
					j, why, err := im.join(ctx, it, roots, req.Paths)
					if err != nil {
						return err
					}
					im.count(rep, it, why)
					if why == "" {
						joined[it.ID] = j
						if ids := providerIDs(it, j.Type); len(ids) > 0 {
							matches = append(matches, db.ImportMatch{ItemID: j.ItemID, IDs: ids})
						}
					}
				}
				j, ok := joined[it.ID]
				if !ok {
					continue
				}
				plays := j.Type == "movie" || j.Type == "episode" || j.Type == "video"
				if was, ok := added[j.ItemID]; plays && at > 0 && (!ok || at < was.At) {
					added[j.ItemID] = db.ImportAdded{ItemID: j.ItemID, FileID: j.FileID, At: at}
				}
				if p.id == 0 || it.UserData == nil {
					continue
				}
				if it.UserData.IsFavorite && j.Type != "episode" {
					key := [2]int64{p.id, j.ItemID}
					if was, ok := listed[key]; !ok || was == 0 || (at > 0 && at < was) {
						listed[key] = at
					}
				}
				if plays {
					d := it.UserData
					states = append(states, db.ImportState{UserID: p.id, ItemID: j.ItemID, FileID: j.FileID, Played: d.Played,
						PlayCount: d.PlayCount, LastPlayedAt: d.LastPlayed(), PositionMS: d.PositionMS()})
				}
			}
			m, err := im.db.ImportMatches(ctx, matches, !req.DryRun)
			if err != nil {
				return err
			}
			var s int
			if req.DryRun {
				s, err = im.db.ImportStatesDry(ctx, states, dry)
			} else {
				s, err = im.db.ImportStates(ctx, states, true)
			}
			if err != nil {
				return err
			}
			im.mu.Lock()
			rep.Matches += m
			if p.id != 0 {
				rep.States[p.here] += s
			}
			im.mu.Unlock()
			offset += len(page.Items)
			if len(page.Items) == 0 || offset >= page.Total {
				break
			}
		}
	}
	dates := slices.SortedFunc(maps.Values(added), func(a, b db.ImportAdded) int { return cmp.Compare(a.ItemID, b.ItemID) })
	for batch := range slices.Chunk(dates, PageSize) {
		if err := im.gate.Wait(ctx); err != nil {
			return err
		}
		n, err := im.db.ImportAddedDates(ctx, batch, !req.DryRun)
		if err != nil {
			return err
		}
		im.mu.Lock()
		rep.Added += n
		im.mu.Unlock()
	}
	// After the days, which a favourite without one of its own takes.
	var favorites []db.ImportListed
	for _, key := range slices.SortedFunc(maps.Keys(listed), func(a, b [2]int64) int { return slices.Compare(a[:], b[:]) }) {
		favorites = append(favorites, db.ImportListed{UserID: key[0], ItemID: key[1], At: listed[key]})
	}
	for batch := range slices.Chunk(favorites, PageSize) {
		if err := im.gate.Wait(ctx); err != nil {
			return err
		}
		n, err := im.db.ImportList(ctx, batch, !req.DryRun)
		if err != nil {
			return err
		}
		im.mu.Lock()
		for _, p := range people {
			rep.Listed[p.here] += n[p.id]
			delete(n, p.id) // two of Jellyfin's users may be one person here
		}
		im.mu.Unlock()
	}
	return nil
}

// count adds a row to the report: joined when why is "".
func (im *Importer) count(rep *Report, it Item, why string) {
	im.mu.Lock()
	defer im.mu.Unlock()
	series := it.Type == "Series"
	switch {
	case why == "" && series:
		rep.Series++
	case why == "":
		rep.Joined++
	case series:
		rep.SeriesNot++
	default:
		rep.NotJoined++
	}
	if why != "" {
		rep.Missing = append(rep.Missing, Missing{Type: typeHere[it.Type], Path: it.Path, Reason: why})
	}
}

// typeHere is the type here of each type of Jellyfin's that the import
// lists. A Video is a home video, or a lone file in a library of mixed
// content (its MovieResolver, at 12.4).
var typeHere = map[string]string{"Movie": "movie", "Series": "series", "Episode": "episode", "Video": "video"}

// named is how a reason names a type here.
var named = map[string]string{"movie": "a film", "series": "a series", "season": "a season", "episode": "an episode",
	"collection": "a collection", "video": "a home video"}

// joinsAs are the types here that each type of Jellyfin's joins: a film
// and a video are files that play one item each, and either may be the
// other here, as when home videos were in a films library there.
var joinsAs = map[string][]string{"movie": {"movie", "video"}, "video": {"video", "movie"}, "episode": {"episode"}, "series": {"series"}}

// join finds the item that a Jellyfin item is here: a film or an episode
// by the file at its path, a series by its folder. why says why it did not
// join, or is "".
func (im *Importer) join(ctx context.Context, it Item, roots []model.Root, paths []PathMap) (db.Joined, string, error) {
	want, known := typeHere[it.Type]
	if !known {
		return db.Joined{}, "Jellyfin gave a " + it.Type + ", which the import does not read", nil
	}
	if it.Path == "" {
		return db.Joined{}, "Jellyfin gives no path for it", nil
	}
	local := Rewrite(it.Path, paths)
	var root *model.Root
	for i := range roots {
		if local == roots[i].Path || strings.HasPrefix(local, strings.TrimSuffix(roots[i].Path, "/")+"/") {
			root = &roots[i]
			break
		}
	}
	if root == nil {
		return db.Joined{}, "it is outside every library folder here, as " + local, nil
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(local, root.Path), "/")
	var j db.Joined
	var err error
	if want == "series" {
		j, err = im.db.SeriesOfFolder(ctx, root.ID, rel)
		if errors.Is(err, db.ErrNotFound) {
			return db.Joined{}, "no series here is built from that folder", nil
		}
	} else {
		j, err = im.db.ItemOfFile(ctx, root.ID, rel)
		switch {
		case errors.Is(err, db.ErrNotFound):
			return db.Joined{}, "no file at that path here", nil
		case errors.Is(err, db.ErrNoItem):
			return db.Joined{}, "the file is no film's, episode's or video's here", nil
		}
	}
	if err != nil {
		return db.Joined{}, "", err
	}
	if !slices.Contains(joinsAs[want], j.Type) {
		return db.Joined{}, "it is " + named[j.Type] + " here", nil
	}
	return j, "", nil
}

// Rewrite rewrites the start of a path by the map whose From is the
// longest that holds it, matching whole folders.
func Rewrite(p string, paths []PathMap) string {
	best := -1
	for i, m := range paths {
		from := strings.TrimSuffix(m.From, "/")
		if (p == from || strings.HasPrefix(p, from+"/") || from == "") && (best < 0 || len(from) > len(strings.TrimSuffix(paths[best].From, "/"))) {
			best = i
		}
	}
	if best < 0 {
		if p == "" {
			return p
		}
		return path.Clean(p)
	}
	from := strings.TrimSuffix(paths[best].From, "/")
	return path.Clean(paths[best].To + "/" + strings.TrimPrefix(p, from))
}

// providerIDs are the provider ids of a film or a series, by the names
// here.
func providerIDs(it Item, typ string) map[string]string {
	if typ != "movie" && typ != "series" {
		return nil
	}
	out := map[string]string{}
	for k, v := range it.ProviderIDs {
		if name, ok := Providers[strings.ToLower(k)]; ok && strings.TrimSpace(v) != "" {
			out[name] = strings.TrimSpace(v)
		}
	}
	return out
}

// save writes a report into the data directory, in place of the last.
func (im *Importer) save(rep Report) error {
	if err := os.MkdirAll(filepath.Dir(im.file), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(rep)
	if err != nil {
		return err
	}
	tmp := im.file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, im.file)
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
