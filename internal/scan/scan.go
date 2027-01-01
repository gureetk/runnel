// SPDX-License-Identifier: GPL-3.0-or-later

package scan

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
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
	"github.com/gureetk/runnel/internal/parse"
	"github.com/gureetk/runnel/internal/probe"
)

// youngFor is how recently a file may have been modified and still be
// left alone, as one that is being written. Its folder is scanned again
// once the file is that old (docs/06-library-and-metadata.md, section
// 2.2).
const youngFor = 10 * time.Second

// nightlyAt is the hour of the nightly walk, in the server's local time.
const nightlyAt = 4

// settleFor is how long a missing file without a copy keeps the other
// files of its title from taking the places of theirs (reunite): a
// folder that is being moved is not split while the last of it is on its
// way. After that the file was deleted, and the rest go on without it.
const settleFor = db.SettleFor

// Scanner is the one scanner of the server. It scans one root at a time,
// writes what it found, and queues probes for the files that need one.
type Scanner struct {
	db  *db.DB
	log *slog.Logger
	now func() time.Time

	// Built, when set, is called after a library has been scanned. It
	// builds the library's items: those of the scope, the top folders that
	// the scan looked at, or of the whole library when the scope is nil
	// (docs/06-library-and-metadata.md, section 5). allow is what the
	// build may make go without being held, for the build after a scan
	// that an admin asked for with RequestApply, and nil otherwise (D59).
	Built func(ctx context.Context, libraryID int64, scope db.Scope, allow db.Allowed) error
	// Walked, when set, is called after a walk of every library, as at
	// start and each night, once their items are built: what a walk can
	// take back is back by then.
	Walked func(ctx context.Context)
	// Queued, when set, is called after probes were queued.
	Queued func()
	// Images, when set, is called after a library's items are built, for
	// each root scanned, with the images the scan found in it and which of
	// the root's paths it looked at.
	Images func(ctx context.Context, libraryID int64, rootID int64, inScope func(rel string) bool, found []db.LocalSource) error
	// Checked, when set, is called each time a scan has checked a root,
	// before it walks it, with the root as the check found it: available,
	// or away. The watcher watches it from then on.
	Checked func(root model.Root)
	// Nightly, when set, is called when Run starts and at nightlyAt each
	// night, before the walk: the cleanup that runs with it.
	Nightly func(ctx context.Context)
	// Forgotten, when set, is called for each root that Forget is told
	// of. The watcher stops watching it.
	Forgotten func(rootID int64)

	walking int64 // the library a scan goes through now; guarded by mu

	// found is, for each root scanned since its library's items were
	// built, the images the scan found and what it looked at.
	found map[int64]foundImages
	// touched is, for each root scanned since its library's items were
	// built, the top folders the scans looked at, or nil for all of it.
	touched db.Scope
	// A file that moved between two libraries: the top folders of the
	// library it is in now, built before the scanned library's items
	// (first), and those of the library it left, built after (then), by
	// library id. The item follows its file only when the library that
	// holds the file is built while the item still plays it.
	first, then map[int64]db.Scope

	mu      sync.Mutex
	pending map[int64]bool             // library ids to scan; 0 means all
	again   map[int64]bool             // those an admin asked for: their unreadable files are tried again
	apply   map[int64]db.Allowed       // library id -> what its next scan's build may make go: an admin let it through
	folders map[int64]map[string]bool  // root id -> folders to scan, relative to the root; "" is all of it
	later   map[int64]map[string]int64 // root id -> folder -> when to scan it, for files still being written
	wake    chan struct{}
}

// New makes the scanner.
func New(d *db.DB, log *slog.Logger) *Scanner {
	return &Scanner{
		db: d, log: log, now: time.Now,
		pending: map[int64]bool{},
		again:   map[int64]bool{},
		apply:   map[int64]db.Allowed{},
		folders: map[int64]map[string]bool{},
		later:   map[int64]map[string]int64{},
		found:   map[int64]foundImages{},
		touched: db.Scope{},
		first:   map[int64]db.Scope{},
		then:    map[int64]db.Scope{},
		wake:    make(chan struct{}, 1),
	}
}

// Request asks for a scan of a library, or of every library when
// libraryID is 0. It does not wait. Requests made while a scan runs are
// gathered into the next one.
func (s *Scanner) Request(libraryID int64) {
	s.mu.Lock()
	s.pending[libraryID] = true
	s.mu.Unlock()
	s.poke()
}

// RequestByAdmin is Request for a scan that an admin asked for: the files
// ffprobe could not read, and the probes that failed, are tried again
// (docs/06-library-and-metadata.md, section 3).
func (s *Scanner) RequestByAdmin(libraryID int64) {
	s.mu.Lock()
	s.pending[libraryID] = true
	s.again[libraryID] = true
	s.mu.Unlock()
	s.poke()
}

// RequestApply asks for a scan of a library whose build may make go what
// an admin read on its held build, and lets through: below each folder
// of allow, as many items as it says (docs/04-api.md, section 8.2). Only
// that one scan's build is let through, and only that far: a folder where
// more would go by then is held again, and so is any other. Asked twice
// before the scan, the later answer stands. It is kept nowhere but here:
// a server that stops before the scan forgets it, and the build stays
// held.
func (s *Scanner) RequestApply(libraryID int64, allow db.Allowed) {
	s.mu.Lock()
	s.pending[libraryID] = true
	s.again[libraryID] = true
	s.apply[libraryID] = allow
	s.mu.Unlock()
	s.poke()
}

// RequestFolders asks for a scan of some folders of a root, given
// relative to it, with "" for the whole root. It does not wait.
func (s *Scanner) RequestFolders(rootID int64, folders []string) {
	s.mu.Lock()
	if s.folders[rootID] == nil {
		s.folders[rootID] = map[string]bool{}
	}
	for _, f := range folders {
		s.folders[rootID][f] = true
	}
	s.mu.Unlock()
	s.poke()
}

// Forget drops the scans asked for of roots that were taken out of their
// library, or removed with it, and tells Forgotten of each.
func (s *Scanner) Forget(rootIDs []int64) {
	s.mu.Lock()
	for _, id := range rootIDs {
		delete(s.folders, id)
		delete(s.later, id)
	}
	s.mu.Unlock()
	if s.Forgotten != nil {
		for _, id := range rootIDs {
			s.Forgotten(id)
		}
	}
}

func (s *Scanner) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run scans when asked, until ctx ends. At start it queues the probes
// that an earlier run left undone, or that a newer probe version needs,
// and walks every library. It walks them all again each night at
// nightlyAt. Nightly is called before each of these walks, and Walked
// after it.
func (s *Scanner) Run(ctx context.Context) {
	if s.Nightly != nil {
		s.Nightly(ctx)
	}
	s.queueProbes(ctx, 0)
	s.Request(0)
	nightly := time.NewTimer(untilNightly(s.now()))
	defer nightly.Stop()
	for {
		wait := time.Hour
		if at, ok := s.nextLater(); ok {
			wait = max(0, time.Duration(at-s.now().UnixMilli())*time.Millisecond)
		}
		soon := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			soon.Stop()
			return
		case <-s.wake:
		case <-soon.C:
		case <-nightly.C:
			s.log.Info("scan: the nightly walk")
			if s.Nightly != nil {
				s.Nightly(ctx)
			}
			s.Request(0)
			nightly.Reset(untilNightly(s.now()))
		}
		soon.Stop()
		if s.runAsked(ctx) {
			db.FreeMemory()
		}
	}
}

// guard runs one library's scan and build, and makes a panic in it that
// library's failure. They read every name in the library: one that the code
// could not take would otherwise end the server, and again at every start.
func (s *Scanner) guard(libraryID int64, run func() error) (err error) {
	defer func() {
		if v := recover(); v != nil {
			s.log.Error("panic in a scan", "library", libraryID, "panic", v, "stack", string(debug.Stack()))
			err = fmt.Errorf("panic: %v", v)
		}
	}()
	return run()
}

// untilNightly is how long it is from now to the next nightlyAt o'clock.
func untilNightly(now time.Time) time.Duration {
	next := time.Date(now.Year(), now.Month(), now.Day(), nightlyAt, 0, 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next.Sub(now)
}

// nextLater is the earliest time a folder is to be scanned again for
// files that were still being written.
func (s *Scanner) nextLater() (int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var at int64
	for _, folders := range s.later {
		for _, t := range folders {
			if at == 0 || t < at {
				at = t
			}
		}
	}
	return at, at != 0
}

// runAsked runs the scans asked for, and those of folders whose files
// were being written and are old enough now. It reports whether it ran
// any.
func (s *Scanner) runAsked(ctx context.Context) bool {
	now := s.now().UnixMilli()
	s.mu.Lock()
	for root, folders := range s.later {
		for f, at := range folders {
			if at <= now {
				if s.folders[root] == nil {
					s.folders[root] = map[string]bool{}
				}
				s.folders[root][f] = true
				delete(folders, f)
			}
		}
		if len(folders) == 0 {
			delete(s.later, root)
		}
	}
	asked, again, folders, apply := s.pending, s.again, s.folders, s.apply
	s.pending, s.again, s.folders, s.apply = map[int64]bool{}, map[int64]bool{}, map[int64]map[string]bool{}, map[int64]db.Allowed{}
	s.mu.Unlock()
	if len(asked) == 0 && len(folders) == 0 {
		return false
	}

	libs, err := s.db.Libraries(ctx, db.AllAccess())
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error("scan: cannot read the libraries", "err", err)
		}
		return false
	}
	defer s.setWalking(0)
	walked := asked[0]
	for _, lib := range libs {
		if asked[0] || asked[lib.ID] {
			s.setWalking(lib.ID)
			if again[0] || again[lib.ID] {
				if err := s.db.RetryUnreadable(ctx, lib.ID); err != nil && ctx.Err() == nil {
					s.log.Error("scan: cannot queue the unreadable files again", "library", lib.ID, "err", err)
				}
			}
			if err := s.guard(lib.ID, func() error {
				_, err := s.scanLibrary(ctx, lib, apply[lib.ID])
				return err
			}); err != nil {
				walked = false
				if ctx.Err() == nil {
					s.log.Error("scan failed", "library", lib.ID, "err", err)
				}
			}
			s.setWalking(0)
			continue
		}
		asked := map[int64][]string{}
		for _, root := range lib.Roots {
			f := folders[root.ID]
			if f == nil {
				continue
			}
			list := []string{}
			if f[""] {
				list = nil
			} else {
				list = outermost(f)
			}
			asked[root.ID] = list
		}
		if len(asked) > 0 {
			s.setWalking(lib.ID)
			err := s.guard(lib.ID, func() error { return s.ScanFolders(ctx, lib, asked) })
			if err != nil && ctx.Err() == nil {
				s.log.Error("scan: cannot build items", "library", lib.ID, "err", err)
			}
		}
		s.setWalking(0)
	}
	// Every library was walked and built. A walk that failed for one of
	// them took back nothing there, so what follows a walk waits for the
	// next.
	if walked && ctx.Err() == nil && s.Walked != nil {
		s.Walked(ctx)
	}
	return true
}

// ScanFolders scans folders of a library's roots, given for each root
// relative to it, or the whole root for nil, and then builds the items of
// the top folders the scans looked at (docs/06-library-and-metadata.md,
// section 5). A root whose scan fails is logged, and the others go on. It
// returns the build's error.
func (s *Scanner) ScanFolders(ctx context.Context, lib model.Library, folders map[int64][]string) error {
	scanned := false
	for _, root := range lib.Roots {
		list, ok := folders[root.ID]
		if !ok {
			continue
		}
		if _, err := s.scanRoot(ctx, root, lib.Kind, list); err != nil {
			if ctx.Err() == nil {
				s.log.Error("scan failed", "root", root.Path, "err", err)
			}
			continue
		}
		scanned = true
	}
	if !scanned {
		return nil
	}
	if err := s.reunite(ctx, lib); err != nil {
		return err
	}
	scope := db.Scope{}
	for _, root := range lib.Roots {
		if tops, ok := s.touched[root.ID]; ok {
			scope[root.ID] = tops
		}
	}
	return s.built(ctx, lib, scope, nil)
}

// setWalking records which library a scan is going through now, with
// building its items, 0 for none.
func (s *Scanner) setWalking(libraryID int64) {
	s.mu.Lock()
	s.walking = libraryID
	s.mu.Unlock()
}

// Walking reports whether a scan is going through a library's folders
// now, or building its items from what it found (docs/04-api.md, section
// 8.2, scan.state "walking").
func (s *Scanner) Walking(libraryID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.walking != 0 && s.walking == libraryID
}

// outermost lists the folders that lie inside none of the others, in
// order: scanning a folder scans what it holds.
func outermost(folders map[string]bool) []string {
	var out []string
	for f := range folders {
		inside := false
		for g := range folders {
			if g != f && strings.HasPrefix(f, g+"/") {
				inside = true
				break
			}
		}
		if !inside {
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out
}

// queueProbes queues a probe for the files of a root, or of every root
// with 0, that need one, and says so.
func (s *Scanner) queueProbes(ctx context.Context, rootID int64) {
	n, err := s.db.QueueProbes(ctx, rootID, probe.Version, s.now().UnixMilli())
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error("scan: cannot queue probes", "err", err)
		}
		return
	}
	if n > 0 && s.Queued != nil {
		s.Queued()
	}
}

type foundImages struct {
	inScope func(rel string) bool
	images  []db.LocalSource
}

// ScanLibrary scans every root of a library, one after another, and then
// builds its items. It returns what each root's scan found.
func (s *Scanner) ScanLibrary(ctx context.Context, lib model.Library) ([]model.ScanResult, error) {
	return s.scanLibrary(ctx, lib, nil)
}

// scanLibrary is ScanLibrary, with what an admin lets the build make go.
func (s *Scanner) scanLibrary(ctx context.Context, lib model.Library, allow db.Allowed) ([]model.ScanResult, error) {
	var results []model.ScanResult
	for _, root := range lib.Roots {
		r, err := s.scanRoot(ctx, root, lib.Kind, nil)
		if err != nil {
			return results, err
		}
		results = append(results, r)
	}
	if err := s.reunite(ctx, lib); err != nil {
		return results, err
	}
	return results, s.built(ctx, lib, nil, allow)
}

// built builds a library's items, those of the scope or all of them with
// nil, and then hands on the images its roots' scans found. Where the
// scans found files that moved between this library and another, the
// other's top folders are built too: those the files moved to before,
// and those they left after.
func (s *Scanner) built(ctx context.Context, lib model.Library, scope db.Scope, allow db.Allowed) error {
	for _, root := range lib.Roots {
		delete(s.touched, root.ID)
	}
	first, then := s.first, s.then
	s.first, s.then = map[int64]db.Scope{}, map[int64]db.Scope{}
	if s.Built != nil {
		for _, id := range slices.Sorted(maps.Keys(first)) {
			if err := s.Built(ctx, id, first[id], nil); err != nil {
				return err
			}
		}
		if err := s.Built(ctx, lib.ID, scope, allow); err != nil {
			return err
		}
		for _, id := range slices.Sorted(maps.Keys(then)) {
			if err := s.Built(ctx, id, then[id], nil); err != nil {
				return err
			}
		}
	}
	for _, root := range lib.Roots {
		f, ok := s.found[root.ID]
		if !ok {
			continue
		}
		delete(s.found, root.ID)
		if s.Images != nil {
			if err := s.Images(ctx, lib.ID, root.ID, f.inScope, f.images); err != nil {
				return err
			}
		}
	}
	return nil
}

// scanRoot is one scan of one root (docs/06-library-and-metadata.md,
// section 2.1): of all of it, or only of the given folders below it and
// what they hold.
// scanRoot scans one root of a library of the given kind: in a
// home-videos library no file is an extra (D49).
func (s *Scanner) scanRoot(ctx context.Context, root model.Root, kind string, folders []string) (model.ScanResult, error) {
	start := time.Now()
	now := s.now()
	known, err := s.db.KnownFiles(ctx, root.ID)
	if err != nil {
		return model.ScanResult{}, err
	}

	// 1. Check the root. One that cannot be listed, or that lists empty
	// while it held files, is away: nothing under it is marked missing.
	entries, err := os.ReadDir(root.Path)
	present := 0
	for _, k := range known {
		if k.MissingSince == 0 {
			present++
		}
	}
	away := ""
	switch {
	case err != nil:
		away = "the folder cannot be listed: " + err.Error()
	case len(entries) == 0 && present > 0:
		away = "the folder is empty, and held files before"
	}
	if away != "" {
		r := model.ScanResult{At: now.UnixMilli(), MS: time.Since(start).Milliseconds(), Error: away}
		if err := s.db.RootUnavailable(ctx, root.ID, r); err != nil {
			return model.ScanResult{}, err
		}
		// Folders that were asked for are still built, from what is
		// known of them: a change of match waits for that (D86).
		for _, f := range folders {
			s.touched.Add(root.ID, db.Top(f))
		}
		s.log.Warn("scan: the folder is away; nothing under it is marked missing", "root", root.Path, "reason", away)
		if s.Checked != nil {
			root.Available = false
			s.Checked(root)
		}
		return r, nil
	}
	if s.Checked != nil {
		root.Available = true
		s.Checked(root)
	}

	// 2 and 3. Walk the tree, or the folders, and compare it with what is
	// known.
	w := s.walkAll(ctx, root.Path, folders, known, now, kind == "videos")
	if w.err != nil {
		return model.ScanResult{}, w.err
	}

	// 4. What was not seen is missing, unless it moved: a new path whose
	// fingerprint is that of a missing file, or of one not seen in this
	// walk, is that file at a new path. So is one whose fingerprint is
	// that of a file of another root, of this library and then of any
	// other, that is missing or is not on disk any more.
	sizes := map[int64]bool{}
	for _, f := range w.new {
		sizes[f.Size] = true
	}
	elsewhere, err := s.db.FilesElsewhere(ctx, root.ID, slices.Sorted(maps.Keys(sizes)))
	if err != nil {
		return model.ScanResult{}, err
	}
	changes, left := s.matchMoves(root.Path, known, w, elsewhere)

	changes.Result = model.ScanResult{
		At:      now.UnixMilli(),
		Added:   len(changes.New) + len(changes.Back),
		Changed: len(changes.Changed) + len(changes.Moved),
		Removed: len(changes.Missing),
	}
	if len(w.failed) > 0 {
		changes.Result.Error = fmt.Sprintf("%d folders or files could not be read, the first %s: %v; nothing at or under them was marked missing",
			len(w.failed), w.failed[0].rel, w.failed[0].err)
	}
	if len(w.links) > 0 {
		note := fmt.Sprintf("%d links were not followed, the first %s: %v", len(w.links), w.links[0].rel, w.links[0].err)
		if changes.Result.Error != "" {
			note = changes.Result.Error + "; " + note
		}
		changes.Result.Error = note
	}
	changes.Result.MS = time.Since(start).Milliseconds()

	// What the scan looked at is what the build reads: the top folders of
	// the folders walked, or all of the root, and those of the files whose
	// rows go now, after 30 days missing, wherever they are in the root.
	purgeBefore := now.Add(-db.KeptFor).UnixMilli()
	if folders == nil {
		s.touched.Whole(root.ID)
	} else {
		purged, err := s.db.MissingBefore(ctx, root.ID, purgeBefore)
		if err != nil {
			return model.ScanResult{}, err
		}
		for _, f := range folders {
			s.touched.Add(root.ID, db.Top(f))
		}
		for _, p := range purged {
			s.touched.Add(root.ID, db.Top(p))
		}
	}

	// 5 and 6. Write it all in one transaction, with what the scan found.
	if err := s.db.ApplyScan(ctx, root.ID, changes, now.UnixMilli(), purgeBefore); err != nil {
		return model.ScanResult{}, err
	}
	// A file that came from another library: the top folder it left is
	// built after this library's items, so that an item which did not
	// follow it goes there. One that came from another root of this
	// library is read with its item by the build that follows
	// (library.BuildIn).
	for _, l := range left {
		if !l.SameLibrary {
			if s.then[l.LibraryID] == nil {
				s.then[l.LibraryID] = db.Scope{}
			}
			s.then[l.LibraryID].Add(l.RootID, db.Top(l.RelPath))
		}
	}
	inScope := func(rel string) bool { return w.expected(rel) && !underFailed(rel, w.failed) }
	if err := s.db.SyncTracks(ctx, root.ID, inScope, w.byVideo()); err != nil {
		return model.ScanResult{}, err
	}
	for i := range w.images {
		w.images[i].Root = root.ID
	}
	s.found[root.ID] = foundImages{inScope: inScope, images: w.images}
	s.queueProbes(ctx, root.ID)
	attrs := []any{"root", root.Path, "ms", changes.Result.MS,
		"files", len(w.seen) + len(w.new), "added", len(changes.New), "back", len(changes.Back),
		"changed", len(changes.Changed), "moved", len(changes.Moved), "missing", len(changes.Missing)}
	if folders != nil {
		attrs = append(attrs, "folders", len(folders))
	}
	if len(w.young) > 0 {
		attrs = append(attrs, "being_written", w.youngFiles)
	}
	s.log.Info("scan done", attrs...)
	if len(w.failed) > 0 {
		s.log.Warn("scan: some folders or files could not be read", "root", root.Path, "err", changes.Result.Error)
	}
	if len(w.links) > 0 {
		s.log.Warn("scan: links were not followed", "root", root.Path, "links", len(w.links), "first", w.links[0].rel, "reason", w.links[0].err)
	}
	// Files still being written: their folders again, once they are old
	// enough.
	if len(w.young) > 0 {
		s.mu.Lock()
		if s.later[root.ID] == nil {
			s.later[root.ID] = map[string]int64{}
		}
		for f, at := range w.young {
			s.later[root.ID][f] = max(s.later[root.ID][f], at)
		}
		s.mu.Unlock()
		s.poke()
	}
	return changes.Result, nil
}

type failedDir struct {
	rel string
	err error
}

type walkResult struct {
	seen    map[string]bool // known paths that are there
	new     []db.SeenFile
	changed []db.SeenFile
	back    []db.SeenFile
	failed  []failedDir
	// links is the links the rule for them (D78) kept out: not indexed, and
	// not held, so what was known at their path goes missing.
	links []failedDir
	// under is the folders walked, when not the whole root: only what is
	// known under them is expected to be seen.
	under []string
	// young is the folders that hold files still being written, and when
	// to scan each again.
	young      map[string]int64
	youngFiles int
	// videos and tracks are, for each folder, the videos in it and the
	// files beside them that are their tracks (docs/06-library-and-metadata.md,
	// section 4.7).
	videos map[string][]string // folder -> paths of its videos
	tracks map[string][]db.ExternalTrack
	images []db.LocalSource // image files, outside extras folders
	err    error
	// noExtras: every video is a video, wherever it is and whatever its
	// name, as in a home-videos library.
	noExtras bool
}

// walkAll walks the whole root, or each of the folders.
func (s *Scanner) walkAll(ctx context.Context, rootPath string, folders []string, known map[string]db.KnownFile, now time.Time, noExtras bool) walkResult {
	w := walkResult{seen: map[string]bool{}, young: map[string]int64{}, under: folders,
		videos: map[string][]string{}, tracks: map[string][]db.ExternalTrack{}, noExtras: noExtras}
	if folders == nil {
		w.err = s.walk(ctx, &w, rootPath, "", known, now)
		return w
	}
	for _, f := range folders {
		// A folder that is gone holds nothing now: what was known under it
		// is missing, or moved.
		fi, err := os.Lstat(filepath.Join(rootPath, filepath.FromSlash(f)))
		if err != nil || !fi.IsDir() {
			continue
		}
		if w.err = s.walk(ctx, &w, rootPath, f, known, now); w.err != nil {
			return w
		}
	}
	return w
}

// byVideo gives each video the track files beside it whose names are its
// own. Two videos with one base name, such as one name with two
// extensions, both have the track.
func (w *walkResult) byVideo() map[string][]db.ExternalTrack {
	out := map[string][]db.ExternalTrack{}
	for dir, tracks := range w.tracks {
		bases := make([]string, 0, len(w.videos[dir]))
		for _, v := range w.videos[dir] {
			bases = append(bases, parse.Base(v))
		}
		for _, t := range tracks {
			name := path.Base(t.RelPath)
			owner := parse.TrackOwner(name, bases)
			if owner == "" {
				continue
			}
			p, _ := parse.ParseTrack(name, owner)
			t.Kind, t.Codec, t.Lang, t.Title = p.Kind, p.Codec, p.Lang, p.Title
			t.Default, t.Forced, t.HearingImpaired = p.Default, p.Forced, p.HearingImpaired
			for _, v := range w.videos[dir] {
				if parse.Base(v) == owner {
					out[v] = append(out[v], t)
				}
			}
		}
	}
	return out
}

// expected reports whether a known file is under what was walked.
func (w *walkResult) expected(rel string) bool {
	if w.under == nil {
		return true
	}
	for _, f := range w.under {
		if strings.HasPrefix(rel, f+"/") {
			return true
		}
	}
	return false
}

// walk goes through the tree under rootPath, or under the folder from
// below it, and sorts each video file into new, changed, back or
// unchanged. A new or changed file modified less than youngFor ago is
// left alone, and its folder noted for a later scan.
func (s *Scanner) walk(ctx context.Context, w *walkResult, rootPath, from string, known map[string]db.KnownFile, now time.Time) error {
	// WalkDir follows no link, not even the one it starts at: given a root
	// that is a link to a folder, it sees a file that is no video, and
	// finds nothing. The root is a library's folder all the same
	// (docs/04-api.md, section 8.2), so it is walked as the folder it is a
	// link to. Paths are still taken relative to the root as it is named,
	// so what is known stays known.
	walkRoot := rootPath
	if resolved, err := filepath.EvalSymlinks(rootPath); err == nil {
		walkRoot = resolved
	}
	start := walkRoot
	if from != "" {
		start = filepath.Join(walkRoot, filepath.FromSlash(from))
	}
	err := filepath.WalkDir(start, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, relErr := filepath.Rel(walkRoot, p)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		if err != nil {
			if p == walkRoot {
				return err
			}
			// A folder that cannot be read: what it holds is not marked
			// missing. A file that cannot be read is treated the same.
			w.failed = append(w.failed, failedDir{rel: rel, err: err})
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if p != walkRoot && ignoredDir(d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if ignoredFile(d.Name()) {
			return nil
		}
		dir := path.Dir(rel)
		if dir == "." {
			dir = ""
		}
		if !isVideo(d.Name()) {
			track, image := parse.TrackKind(d.Name()) != "", parse.IsImage(d.Name()) && !isExtra(rel)
			if !track && !image {
				return nil
			}
			info, err := os.Stat(p)
			if err != nil || !info.Mode().IsRegular() || s.refused(w, rootPath, p, rel, d) {
				return nil
			}
			if track {
				w.tracks[dir] = append(w.tracks[dir], db.ExternalTrack{RelPath: rel, Size: info.Size(), MtimeNS: info.ModTime().UnixNano()})
			} else {
				w.images = append(w.images, db.LocalSource{Path: rel, Size: info.Size(), MtimeNS: info.ModTime().UnixNano()})
			}
			return nil
		}
		info, err := d.Info()
		if err == nil && d.Type()&fs.ModeSymlink != 0 {
			info, err = os.Stat(p) // a link to a file counts as the file
			if err == nil && info.Mode().IsRegular() && s.refused(w, rootPath, p, rel, d) {
				return nil
			}
		}
		w.videos[dir] = append(w.videos[dir], rel)
		if err != nil {
			w.failed = append(w.failed, failedDir{rel: rel, err: err})
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}

		f := db.SeenFile{RelPath: rel, Kind: "video", Size: info.Size(), MtimeNS: info.ModTime().UnixNano()}
		if !w.noExtras && isExtra(rel) {
			f.Kind = "extra"
		}
		k, ok := known[rel]
		if ok {
			w.seen[rel] = true
			f.ID = k.ID
		}
		changed := ok && (k.Size != f.Size || k.MtimeNS != f.MtimeNS || k.Kind != f.Kind)
		if (!ok || changed) && young(info.ModTime(), now) {
			w.young[dir] = max(w.young[dir], info.ModTime().Add(youngFor).UnixMilli()+500)
			w.youngFiles++
			return nil
		}
		switch {
		case !ok:
			w.new = append(w.new, f)
		case changed:
			w.changed = append(w.changed, f)
		case k.MissingSince != 0:
			w.back = append(w.back, f)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("scan %s: %w", start, err)
	}
	return nil
}

// refused reports whether the file at p, which the walk found under
// rootPath at rel, is a link that the rule for links keeps out (D78): to
// a file outside the root unless links are followed, and into the data
// directory whatever the setting. It notes the first of them for the
// scan's report.
func (s *Scanner) refused(w *walkResult, rootPath, p, rel string, d fs.DirEntry) bool {
	if d.Type()&fs.ModeSymlink == 0 {
		return false
	}
	err := s.db.Links.Check(rootPath, p)
	if err != nil {
		w.links = append(w.links, failedDir{rel: rel, err: err})
	}
	return err != nil
}

// young reports whether a file modified at mtime is still being written:
// modified less than youngFor before now. A time in the future, past a
// little drift between clocks, is not.
func young(mtime, now time.Time) bool {
	return mtime.After(now.Add(-youngFor)) && !mtime.After(now.Add(2*time.Second))
}

// underFailed reports whether rel is a folder that could not be read, or
// lies inside one.
func underFailed(rel string, failed []failedDir) bool {
	for _, f := range failed {
		if rel == f.rel || strings.HasPrefix(rel, f.rel+"/") {
			return true
		}
	}
	return false
}

// matchMoves finds the new paths that are known files at a new place,
// and lists what is missing. A new path is looked for among the root's
// own files first, then among those of the library's other roots, then
// among those of other libraries (elsewhere, in that order). It also
// returns the files that came from another root, as they were there.
func (s *Scanner) matchMoves(rootPath string, known map[string]db.KnownFile, w walkResult, elsewhere []db.FileElsewhere) (db.ScanChanges, []db.FileElsewhere) {
	c := db.ScanChanges{Changed: w.changed, Back: w.back}

	var unseen []db.KnownFile
	bySize := map[int64][]db.KnownFile{} // files that may have moved, with a fingerprint
	for _, k := range known {
		if w.seen[k.RelPath] || underFailed(k.RelPath, w.failed) {
			continue
		}
		// A file outside the folders walked was not looked at: it is not
		// missing, and did not move.
		expected := w.expected(k.RelPath)
		if k.MissingSince == 0 && expected {
			unseen = append(unseen, k)
		}
		if k.Fingerprint != "" && (expected || k.MissingSince != 0) {
			bySize[k.Size] = append(bySize[k.Size], k)
		}
	}
	for size := range bySize {
		sort.Slice(bySize[size], func(i, j int) bool { return bySize[size][i].ID < bySize[size][j].ID })
	}
	otherBySize := map[int64][]db.FileElsewhere{}
	for _, k := range elsewhere {
		otherBySize[k.Size] = append(otherBySize[k.Size], k)
	}
	// A file of another root that its root's last scan found is taken
	// for moved only when it is not on disk now, and its root is: a
	// root that is away holds every file it held.
	there, asked := map[string]bool{}, map[int64]bool{}
	left := func(k db.FileElsewhere) bool {
		if k.MissingSince != 0 {
			return true
		}
		if !k.Available {
			return false
		}
		if gone, ok := asked[k.ID]; ok {
			return gone
		}
		ok, listed := there[k.RootPath]
		if !listed {
			ok = holdsSomething(k.RootPath)
			there[k.RootPath] = ok
		}
		if ok {
			_, err := os.Lstat(filepath.Join(k.RootPath, filepath.FromSlash(k.RelPath)))
			ok = errors.Is(err, fs.ErrNotExist)
		}
		asked[k.ID] = ok
		return ok
	}

	moved := map[int64]bool{}
	var from []db.FileElsewhere
	for _, f := range w.new {
		// A file of another root is asked for on disk before the new
		// path is read: a second copy of a library, whose every file has
		// the size of one that is there, has no file read for it.
		candidates := bySize[f.Size]
		var others []db.FileElsewhere
		for _, k := range otherBySize[f.Size] {
			if !moved[k.ID] && left(k) {
				others = append(others, k)
			}
		}
		if len(candidates) > 0 || len(others) > 0 {
			fp, err := Fingerprint(filepath.Join(rootPath, filepath.FromSlash(f.RelPath)))
			if err == nil {
				for _, k := range candidates {
					if !moved[k.ID] && k.Fingerprint == fp {
						moved[k.ID] = true
						f.ID = k.ID
						c.Moved = append(c.Moved, f)
						break
					}
				}
				for _, k := range others {
					if f.ID != 0 {
						break
					}
					if k.Fingerprint == fp {
						moved[k.ID] = true
						f.ID = k.ID
						c.Moved = append(c.Moved, f)
						from = append(from, k)
					}
				}
			}
		}
		if f.ID == 0 {
			c.New = append(c.New, f)
		}
	}
	for _, k := range unseen {
		if !moved[k.ID] {
			c.Missing = append(c.Missing, k.ID)
		}
	}
	sort.Slice(c.Missing, func(i, j int) bool { return c.Missing[i] < c.Missing[j] })
	return c, from
}

// holdsSomething reports whether a folder can be listed and is not
// empty: a root that holds files and lists empty is away (scanRoot).
func holdsSomething(dir string) bool {
	f, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer f.Close()
	names, _ := f.Readdirnames(1)
	return len(names) > 0
}

// reunite gives each missing file the place of a copy of it that is
// there, where that loses nothing (db.Reunite): a file that was copied
// to another folder, of any root, and then deleted where it was, as a
// move between two file systems does, is one file that moved. A scan
// that ran in between found the copy as a new file. It runs once the
// roots of a library are scanned, before its items are built, over the
// missing files of every library: there are few, and none in a library
// at rest.
//
// The top folders where a file was and where it is are built with the
// library's items when they are its own. Those of another library are
// built before them where the file is now, and after them where it was
// (built).
func (s *Scanner) reunite(ctx context.Context, lib model.Library) error {
	orphans, err := s.db.Orphans(ctx)
	if err != nil || len(orphans) == 0 {
		return err
	}
	copies, err := s.db.CopiesOf(ctx, orphans)
	if err != nil || len(copies) == 0 {
		return err
	}
	// A copy that is a title of its own, with something of a person's on
	// it, is left as it is, and does not stand in front of another.
	bound, err := s.db.Bound(ctx, orphans, copies)
	if err != nil {
		return err
	}
	pairs, err := pair(ctx, orphans, copies, bound)
	if err != nil {
		return err
	}
	now := s.now()
	res, err := s.db.Reunite(ctx, pairs, now.Add(-settleFor).UnixMilli())
	if err != nil {
		return err
	}
	own := map[int64]bool{}
	for _, r := range lib.Roots {
		own[r.ID] = true
	}
	touch := func(other map[int64]db.Scope, library, root int64, rel string) {
		if own[root] {
			s.touched.Add(root, db.Top(rel))
			return
		}
		if other[library] == nil {
			other[library] = db.Scope{}
		}
		other[library].Add(root, db.Top(rel))
	}
	for _, m := range res.Made {
		touch(s.then, m.FromLibrary, m.FromRoot, m.FromPath)
		touch(s.first, m.ToLibrary, m.ToRoot, m.ToPath)
	}
	if len(res.Made) > 0 {
		s.log.Info("scan: files found where their copies were, after the originals went", "files", len(res.Made))
	}
	// A title that waits for the rest of its files is looked at again
	// once they have been missing long enough.
	if len(res.Waiting) > 0 {
		s.mu.Lock()
		for _, o := range res.Waiting {
			if s.later[o.RootID] == nil {
				s.later[o.RootID] = map[string]int64{}
			}
			f := path.Dir(o.RelPath)
			if f == "." {
				f = ""
			}
			s.later[o.RootID][f] = max(s.later[o.RootID][f], o.MissingSince+settleFor.Milliseconds()+1000)
		}
		s.mu.Unlock()
		s.poke()
	}
	return nil
}

// unread stands for the fingerprint of a file that could not be read.
const unread = "unreadable"

// pair finds for each missing file the copy of it that it takes the place
// of: one that is on disk, with its size and its fingerprint, and that is
// not bound to a title of its own. The copies' fingerprints that were not
// known are read, and kept in copies.
func pair(ctx context.Context, orphans []db.Orphan, copies []db.FileCopy, bound func(missing, copied int64) bool) ([]db.Reunion, error) {
	bySize := map[int64][]*db.FileCopy{}
	for i := range copies {
		bySize[copies[i].Size] = append(bySize[copies[i].Size], &copies[i])
	}
	type onDisk struct {
		ok            bool
		size, mtimeNS int64
	}
	disk := map[int64]onDisk{}
	taken, paired := map[int64]bool{}, map[int64]bool{}
	var pairs []db.Reunion
	// Of several copies a missing file takes the nearest: one in its own
	// folder of the library, then one in its library, then one of
	// another library, and of those the one found last (FileCopy.Nearer).
	// The nearest are given out first over all the missing files, so
	// that of two identical files which are missing in two libraries,
	// each takes the copy in its own.
	for near := db.SameRoot; near <= db.Elsewhere; near++ {
		for _, o := range orphans {
			if paired[o.ID] {
				continue
			}
			var as []*db.FileCopy // the copies that are as near as this
			for _, c := range bySize[o.Size] {
				if (c.Fingerprint == "" || c.Fingerprint == o.Fingerprint) && !taken[c.ID] && c.Nearness(o) == near && !bound(o.ID, c.ID) {
					as = append(as, c)
				}
			}
			slices.SortFunc(as, func(a, b *db.FileCopy) int {
				switch {
				case a.Nearer(b, o):
					return -1
				case b.Nearer(a, o):
					return 1
				}
				return 0
			})
			for _, c := range as {
				p := filepath.Join(c.RootPath, filepath.FromSlash(c.RelPath))
				d, asked := disk[c.ID]
				if !asked {
					if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
						d = onDisk{true, info.Size(), info.ModTime().UnixNano()}
					}
					disk[c.ID] = d
				}
				if !d.ok || d.size != o.Size {
					continue
				}
				// A file not probed yet has no fingerprint: it is read now.
				if c.Fingerprint == "" {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
					var err error
					if c.Fingerprint, err = Fingerprint(p); err != nil {
						c.Fingerprint = unread
					}
				}
				if c.Fingerprint != o.Fingerprint {
					continue
				}
				taken[c.ID], paired[o.ID] = true, true
				pairs = append(pairs, db.Reunion{Missing: o.ID, Copy: c.ID, Size: d.size, MtimeNS: d.mtimeNS})
				break
			}
		}
	}
	return byName(pairs, orphans, copies, bound), nil
}

// byName gives each of several identical missing files that took copies in
// one folder of a library, of those copies, the one at its own path there,
// or else one of its own name, so that two identical files that were moved
// together do not change places. Which copies are taken, and by which
// files, stays as it is.
func byName(pairs []db.Reunion, orphans []db.Orphan, copies []db.FileCopy, bound func(missing, copied int64) bool) []db.Reunion {
	missing, copied := map[int64]*db.Orphan{}, map[int64]*db.FileCopy{}
	for i := range orphans {
		missing[orphans[i].ID] = &orphans[i]
	}
	for i := range copies {
		copied[copies[i].ID] = &copies[i]
	}
	type same struct {
		print string
		size  int64
		root  int64
	}
	groups := map[same][]int{} // the pairs of each, by their place
	for i, p := range pairs {
		o := missing[p.Missing]
		k := same{o.Fingerprint, o.Size, copied[p.Copy].RootID}
		groups[k] = append(groups[k], i)
	}
	for _, group := range groups {
		if len(group) < 2 {
			continue
		}
		free := make([]db.Reunion, len(group))
		for i, at := range group {
			free[i] = pairs[at]
		}
		got := map[int]db.Reunion{}
		for _, like := range []func(o *db.Orphan, c *db.FileCopy) bool{
			func(o *db.Orphan, c *db.FileCopy) bool { return c.RelPath == o.RelPath },
			func(o *db.Orphan, c *db.FileCopy) bool { return path.Base(c.RelPath) == path.Base(o.RelPath) },
			func(*db.Orphan, *db.FileCopy) bool { return true },
		} {
			for _, at := range group {
				if _, ok := got[at]; ok {
					continue
				}
				o := missing[pairs[at].Missing]
				i := slices.IndexFunc(free, func(r db.Reunion) bool { return like(o, copied[r.Copy]) && !bound(o.ID, r.Copy) })
				if i < 0 {
					continue
				}
				r := free[i]
				free = slices.Delete(free, i, i+1)
				r.Missing = o.ID
				got[at] = r
			}
		}
		if len(got) < len(group) {
			continue // one would be left with a copy that is bound
		}
		for at, r := range got {
			pairs[at] = r
		}
	}
	return pairs
}

// FindCopies finds the same files elsewhere for files whose folders, the
// roots of leaving, are about to be taken out of their library: as
// reunite does for missing files, the nearest first. A file that has no
// copy goes for good, with what hangs on its item, so more is taken for a
// copy than there: one that is not on disk now, but that a scan found with
// that fingerprint, or with its name and size where it was never read. Its
// folder may be away, or it was moved again since, and the next scan tells. One that a library of another sort
// holds, home videos beside films and shows, comes last. Of more identical
// files than are left elsewhere, those that got none are told of one that
// another got. moved are the paths that folders are given in the same
// change, by root.
func FindCopies(ctx context.Context, d *db.DB, files []db.Orphan, leaving []int64, moved map[int64]string) ([]db.Reunion, error) {
	copies, err := d.CopiesOf(ctx, files, leaving...)
	if err != nil || len(copies) == 0 {
		return nil, err
	}
	video := map[int64]bool{}
	for _, o := range files {
		video[o.ID] = o.Video
	}
	home := map[int64]bool{}
	for i, c := range copies {
		home[c.ID] = c.Video
		if p, ok := moved[c.RootID]; ok {
			copies[i].RootPath = p
		}
	}
	found, taken := map[int64]bool{}, map[int64]bool{}
	var pairs []db.Reunion
	for _, sameSort := range []bool{true, false} {
		rest := slices.DeleteFunc(slices.Clone(files), func(o db.Orphan) bool { return found[o.ID] })
		if len(rest) == 0 {
			break
		}
		more, err := pair(ctx, rest, copies, func(missing, copied int64) bool {
			return taken[copied] || (video[missing] == home[copied]) != sameSort
		})
		if err != nil {
			return nil, err
		}
		for _, p := range more {
			found[p.Missing], taken[p.Copy] = true, true
		}
		pairs = append(pairs, more...)
	}
	// The rest are looked for among the copies that were not seen: known by
	// their fingerprint, those that the last scan found before those that it
	// did not; or, where they were never read, by their size and their name;
	// and last, those that another file got.
	bySize := map[int64][]*db.FileCopy{}
	for i := range copies {
		bySize[copies[i].Size] = append(bySize[copies[i].Size], &copies[i])
	}
	for i, is := range []func(o db.Orphan, c *db.FileCopy) bool{
		func(o db.Orphan, c *db.FileCopy) bool {
			return !taken[c.ID] && c.Fingerprint == o.Fingerprint && !c.Missing
		},
		func(o db.Orphan, c *db.FileCopy) bool { return !taken[c.ID] && c.Fingerprint == o.Fingerprint },
		func(o db.Orphan, c *db.FileCopy) bool {
			return !taken[c.ID] && (c.Fingerprint == "" || c.Fingerprint == unread) && path.Base(c.RelPath) == path.Base(o.RelPath)
		},
		func(o db.Orphan, c *db.FileCopy) bool { return taken[c.ID] && c.Fingerprint == o.Fingerprint },
	} {
		var more []db.Reunion
		for near := db.SameRoot; near <= db.Elsewhere; near++ {
			for _, o := range files {
				if found[o.ID] {
					continue
				}
				var best *db.FileCopy
				for _, c := range bySize[o.Size] {
					if is(o, c) && c.Nearness(o) == near && (best == nil || c.Nearer(best, o)) {
						best = c
					}
				}
				if best != nil {
					found[o.ID], taken[best.ID] = true, true
					more = append(more, db.Reunion{Missing: o.ID, Copy: best.ID, Size: best.Size, MtimeNS: best.MtimeNS})
				}
			}
		}
		if i < 2 {
			more = byName(more, files, copies, func(int64, int64) bool { return false })
		}
		pairs = append(pairs, more...)
	}
	return pairs, nil
}
