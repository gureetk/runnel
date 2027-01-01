// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/gureetk/runnel/internal/away"
	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/library"
	"github.com/gureetk/runnel/internal/model"
	"github.com/gureetk/runnel/internal/scan"
)

// Scans is what the API asks of the scanner.
type Scans interface {
	// Request asks for a scan of a library, or of all with 0. It does
	// not wait.
	Request(libraryID int64)
	// RequestByAdmin is Request for a scan that an admin asked for: what
	// could not be read is tried again.
	RequestByAdmin(libraryID int64)
	// RequestApply asks for a scan of a library whose build may make go,
	// without being held, what an admin read on its held build: below
	// each folder of allow, as many items as it says (D59). It does not
	// wait.
	RequestApply(libraryID int64, allow db.Allowed)
	// RequestFolders asks for a scan of some folders of a root, given
	// relative to it. It does not wait.
	RequestFolders(rootID int64, folders []string)
	// Walking reports whether a scan is going through a library's
	// folders now, or building its items from them.
	Walking(libraryID int64) bool
	// Forget is told of folders that were removed: they are no longer
	// watched.
	Forget(rootIDs []int64)
}

type rootBody struct {
	ID        int64  `json:"id"`
	Path      string `json:"path"`
	Available bool   `json:"available"`
}

type adminLibraryBody struct {
	ID        int64      `json:"id"`
	Name      string     `json:"name"`
	Kind      string     `json:"kind"`
	Profile   string     `json:"profile"`
	NewOnHome bool       `json:"new_on_home"`
	Roots     []rootBody `json:"roots"`
}

func adminLibraryJSON(l model.Library) adminLibraryBody {
	b := adminLibraryBody{ID: l.ID, Name: l.Name, Kind: l.Kind, Profile: l.Profile, NewOnHome: l.NewOnHome, Roots: []rootBody{}}
	for _, r := range l.Roots {
		b.Roots = append(b.Roots, rootBody{ID: r.ID, Path: r.Path, Available: r.Available})
	}
	return b
}

type createLibraryRequest struct {
	Name      string   `json:"name"`
	Kind      string   `json:"kind"`
	Profile   string   `json:"profile"`
	NewOnHome *bool    `json:"new_on_home"`
	Roots     []string `json:"roots"`
}

// handleCreateLibrary is POST /admin/libraries (docs/04-api.md, section
// 8.2). The new library's first scan starts at once.
func (s *Server) handleCreateLibrary(w http.ResponseWriter, r *http.Request) {
	var req createLibraryRequest
	if !s.decode(w, r, &req) {
		return
	}
	if req.Profile == "" {
		req.Profile = "default"
	}
	switch {
	case !validName(req.Name):
		s.fail(w, r, http.StatusBadRequest, "bad_request", "a name has 1 to 40 characters, no control characters, and no space at either end")
		return
	case req.Kind != "movies" && req.Kind != "shows" && req.Kind != "mixed" && req.Kind != "videos":
		s.fail(w, r, http.StatusBadRequest, "bad_request", `kind is "movies", "shows", "mixed" or "videos"`)
		return
	case req.Profile != "default" && req.Profile != "anime":
		s.fail(w, r, http.StatusBadRequest, "bad_request", `profile is "default" or "anime"`)
		return
	case req.Kind == "videos" && req.Profile != "default":
		s.fail(w, r, http.StatusBadRequest, "bad_request", "a home-videos library matches nothing, so it has the default profile only")
		return
	case len(req.Roots) == 0 || len(req.Roots) > 32:
		s.fail(w, r, http.StatusBadRequest, "bad_request", "a library has 1 to 32 folders")
		return
	}
	if !s.validFolders(w, r, req.Roots) {
		return
	}

	lib, err := s.db.AddLibrary(r.Context(), db.NewLibrary{Name: req.Name, Kind: req.Kind, Profile: req.Profile, Roots: req.Roots,
		NewOnHome: req.NewOnHome == nil || *req.NewOnHome}, s.now().UnixMilli())
	switch {
	case errors.Is(err, db.ErrNameTaken):
		s.fail(w, r, http.StatusConflict, "conflict", "a library with that name exists")
		return
	case errors.Is(err, db.ErrRootOverlap):
		s.fail(w, r, http.StatusConflict, "conflict", "a folder is, contains or lies inside one that a library already scans")
		return
	case err != nil:
		s.internal(w, r, err)
		return
	}
	if s.scans != nil {
		s.scans.Request(lib.ID)
	}
	writeJSON(w, http.StatusCreated, adminLibraryJSON(lib))
}

// handleScan is POST /admin/scan: {"library_id": 2}, or {} for every
// library; and {"library_id": 2, "allow_removes": 30} to let through
// the build of the library that is held, when 30 is what it says would
// go: the number stands for the record the admin read, and the build is
// let through as far as that record, folder by folder (docs/04-api.md,
// section 8.2).
func (s *Server) handleScan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		LibraryID    *int64 `json:"library_id"`
		AllowRemoves *int   `json:"allow_removes"`
	}
	if !s.decodeOptional(w, r, &req) {
		return
	}
	if req.AllowRemoves != nil && (req.LibraryID == nil || *req.AllowRemoves < 1) {
		s.fail(w, r, http.StatusBadRequest, "bad_request", "allow_removes is a number above 0, and goes with library_id")
		return
	}
	id := int64(0)
	var allow db.Allowed
	if req.LibraryID != nil {
		id = *req.LibraryID
		held, err := s.db.HeldOf(r.Context(), id)
		if errors.Is(err, db.ErrNotFound) {
			s.fail(w, r, http.StatusNotFound, "not_found", "no such library")
			return
		} else if err != nil {
			s.internal(w, r, err)
			return
		}
		// Only what is held now is let through, and only by its own
		// number: an answer to a record that has changed since it was
		// read, or to none, lets nothing through.
		switch {
		case req.AllowRemoves == nil:
		case held == nil:
			s.fail(w, r, http.StatusConflict, "conflict", "nothing is held for this library")
			return
		case held.Removes() != *req.AllowRemoves:
			s.fail(w, r, http.StatusConflict, "conflict",
				fmt.Sprintf("what is held has changed: %d items would go now. Read it again", held.Removes()))
			return
		default:
			allow = held.Folders
		}
	}
	switch {
	case s.scans == nil:
	case allow != nil:
		s.log.Info("an admin lets a held build through", "library", id, "allow_removes", *req.AllowRemoves)
		s.scans.RequestApply(id, allow)
	default:
		s.scans.RequestByAdmin(id)
	}
	writeJSON(w, http.StatusAccepted, struct{}{})
}

// folderLimit is how long the folders a call lists have to open, together.
// A disk that was asleep has started by then; a network mount whose server
// is gone may never answer.
const folderLimit = 30 * time.Second

// validFolders answers 400 and reports false unless every path is an
// absolute path to a folder that the server can read, and 503 when it had no
// room to look.
func (s *Server) validFolders(w http.ResponseWriter, r *http.Request, paths []string) bool {
	ctx, cancel := context.WithTimeout(r.Context(), s.folderLimit)
	defer cancel()
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			s.fail(w, r, http.StatusBadRequest, "bad_request", "a folder is an absolute path: "+p)
			return false
		}
		_, err := away.Do(ctx, s.away, "open "+p, func(context.Context) (struct{}, error) { return struct{}{}, s.openFolder(p) })
		if errors.Is(err, away.ErrFull) {
			s.fail(w, r, http.StatusServiceUnavailable, "unavailable", "the server still waits for other folders that do not open, as when a disk or a network mount is away, and could not look at this one: "+p)
			return false
		} else if errors.Is(err, context.DeadlineExceeded) {
			s.fail(w, r, http.StatusBadRequest, "bad_request", "the folder did not open in time, as when its disk or its network mount is away: "+p)
			return false
		} else if err != nil {
			s.fail(w, r, http.StatusBadRequest, "bad_request", "not a folder this server can open: "+p)
			return false
		}
	}
	return true
}

// openFolder reads one name from the folder at p, and nothing of what it
// names, so that no link in it is followed. That takes the permission to
// list the folder, and p with "/." after it the one to go into it.
func openFolder(p string) error {
	if fi, err := os.Stat(p + "/."); err != nil {
		return err
	} else if !fi.IsDir() {
		return syscall.ENOTDIR
	}
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Readdirnames(1); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

type scanStateBody struct {
	State string `json:"state"`
	Done  *int   `json:"done,omitempty"`
	Total *int   `json:"total,omitempty"`
}

type lastScanBody struct {
	At      int64   `json:"at"`
	MS      int64   `json:"ms"`
	Added   int     `json:"added"`
	Changed int     `json:"changed"`
	Removed int     `json:"removed"`
	Error   *string `json:"error"`
}

type adminRootBody struct {
	ID        int64         `json:"id"`
	Path      string        `json:"path"`
	Available bool          `json:"available"`
	LastScan  *lastScanBody `json:"last_scan"`
}

type libraryStateBody struct {
	ID        int64           `json:"id"`
	Name      string          `json:"name"`
	Kind      string          `json:"kind"`
	Profile   string          `json:"profile"`
	NewOnHome bool            `json:"new_on_home"`
	Items     int             `json:"items"`
	Scan      scanStateBody   `json:"scan"`
	Held      *heldBody       `json:"held"`
	Roots     []adminRootBody `json:"roots"`
}

// heldBody is a build that is held for an admin (D59): it would make
// removes items go at once, and wrote nothing.
type heldBody struct {
	Since    int64             `json:"since"`
	Removes  int               `json:"removes"`
	Folders  []heldFolderBody  `json:"folders"`
	Examples []heldExampleBody `json:"examples"`
}

type heldFolderBody struct {
	RootID  int64  `json:"root_id"`
	Path    string `json:"path"`
	Removes int    `json:"removes"`
}

type heldExampleBody struct {
	Type    string  `json:"type"`
	Title   string  `json:"title"`
	Path    string  `json:"path"`
	Removes int     `json:"removes"`
	Into    *string `json:"into"`
}

// heldJSON is a library's held build as GET /admin/libraries gives it,
// with paths on the server for the folders below the library's own.
func heldJSON(h *db.Held, roots []db.AdminRoot) *heldBody {
	if h == nil {
		return nil
	}
	under := func(root int64, rel string) string {
		for _, r := range roots {
			if r.ID == root {
				return filepath.Join(r.Path, filepath.FromSlash(rel))
			}
		}
		return rel
	}
	b := &heldBody{Since: h.Since, Removes: h.Removes(), Folders: []heldFolderBody{}, Examples: []heldExampleBody{}}
	for _, f := range h.Folders {
		b.Folders = append(b.Folders, heldFolderBody{RootID: f.Root, Path: under(f.Root, f.Top), Removes: f.Removes})
	}
	for _, x := range h.Examples {
		e := heldExampleBody{Type: x.Type, Title: x.Title, Path: under(x.Root, x.Key), Removes: x.Removes}
		if x.Into != "" {
			into := under(x.Root, x.Into)
			e.Into = &into
		}
		b.Examples = append(b.Examples, e)
	}
	return b
}

// handleAdminLibraries is GET /admin/libraries: the libraries with their
// folders, what a scan does now, and each folder's last scan
// (docs/04-api.md, section 8.2).
func (s *Server) handleAdminLibraries(w http.ResponseWriter, r *http.Request) {
	libs, err := s.db.AdminLibraries(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	work, err := s.db.WorkOf(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	probing := map[int64]db.Work{}
	for _, wk := range work {
		if wk.Kind == "probe" && wk.Queued+wk.Running > 0 {
			probing[wk.LibraryID] = wk
		}
	}
	body := struct {
		Libraries []libraryStateBody `json:"libraries"`
	}{Libraries: []libraryStateBody{}}
	for _, l := range libs {
		b := libraryStateBody{ID: l.ID, Name: l.Name, Kind: l.Kind, Profile: l.Profile, NewOnHome: l.NewOnHome, Items: l.Items,
			Scan: scanStateBody{State: "idle"}, Held: heldJSON(l.Held, l.Roots), Roots: []adminRootBody{}}
		failed := false
		for _, root := range l.Roots {
			rb := adminRootBody{ID: root.ID, Path: root.Path, Available: root.Available}
			if ls := root.LastScan; ls != nil {
				rb.LastScan = &lastScanBody{At: ls.At, MS: ls.MS, Added: ls.Added, Changed: ls.Changed, Removed: ls.Removed,
					Error: strOrNil(ls.Error)}
				failed = failed || ls.Error != ""
			}
			b.Roots = append(b.Roots, rb)
		}
		wk, isProbing := probing[l.ID]
		switch {
		case s.scans != nil && s.scans.Walking(l.ID):
			b.Scan.State = "walking"
		case isProbing:
			b.Scan = scanStateBody{State: "probing", Done: &wk.Done, Total: &wk.Total}
		case failed:
			b.Scan.State = "failed"
		}
		body.Libraries = append(body.Libraries, b)
	}
	writeJSON(w, http.StatusOK, body)
}

// handleChangeLibrary is PATCH /admin/libraries/{id}: a new name or
// profile, a films or a shows library made mixed, folders added and
// folders removed, all at once or none of it (docs/04-api.md, section
// 8.2). A library added to, or made mixed, is scanned at once.
func (s *Server) handleChangeLibrary(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r, "library")
	if !ok {
		return
	}
	var req map[string]json.RawMessage
	if !s.decode(w, r, &req) {
		return
	}
	var c db.LibraryChange
	var folders []string // that it adds or moves to, opened together
	field := func(k string, v any) bool {
		if err := json.Unmarshal(req[k], v); err != nil {
			s.fail(w, r, http.StatusBadRequest, "bad_request", k+" is not what this call takes")
			return false
		}
		return true
	}
	for k := range req {
		switch k {
		case "name":
			if !field(k, &c.Name) {
				return
			}
			if c.Name == nil || !validName(*c.Name) {
				s.fail(w, r, http.StatusBadRequest, "bad_request", "a name has 1 to 40 characters, no control characters, and no space at either end")
				return
			}
		case "profile":
			if !field(k, &c.Profile) {
				return
			}
			if c.Profile == nil || (*c.Profile != "default" && *c.Profile != "anime") {
				s.fail(w, r, http.StatusBadRequest, "bad_request", `profile is "default" or "anime"`)
				return
			}
		case "add_roots":
			if !field(k, &c.AddRoots) {
				return
			}
			folders = append(folders, c.AddRoots...)
		case "remove_roots":
			if !field(k, &c.RemoveRoots) {
				return
			}
		case "move_roots":
			var moves []struct {
				ID   *int64  `json:"id"`
				Path *string `json:"path"`
			}
			if !field(k, &moves) {
				return
			}
			for _, m := range moves {
				if m.ID == nil || m.Path == nil {
					s.fail(w, r, http.StatusBadRequest, "bad_request", "move_roots lists folders, each by its id, with the path it is at now")
					return
				}
				c.MoveRoots, folders = append(c.MoveRoots, db.RootMove{ID: *m.ID, Path: *m.Path}), append(folders, *m.Path)
			}
		case "new_on_home":
			if !field(k, &c.NewOnHome) {
				return
			}
			if c.NewOnHome == nil {
				s.fail(w, r, http.StatusBadRequest, "bad_request", "new_on_home is true or false")
				return
			}
		case "kind":
			if !field(k, &c.Kind) {
				return
			}
			if c.Kind == nil {
				s.fail(w, r, http.StatusBadRequest, "bad_request", `kind is "mixed", for a films or a shows library`)
				return
			}
		default:
			s.fail(w, r, http.StatusBadRequest, "bad_request", "a library's changes are name, kind, profile, new_on_home, add_roots, remove_roots and move_roots")
			return
		}
	}
	if !s.validFolders(w, r, folders) {
		return
	}
	var before model.Library
	if c.Kind != nil || c.Profile != nil {
		var err error
		if before, err = s.db.Library(r.Context(), id, db.AllAccess()); errors.Is(err, db.ErrNotFound) {
			s.fail(w, r, http.StatusNotFound, "not_found", "no such library")
			return
		} else if err != nil {
			s.internal(w, r, err)
			return
		}
	}
	// Files that were not probed yet are read to know them by. Half of the
	// call's time is for that, so that there is time left for the change,
	// or to say that there was none.
	find := func(ctx context.Context, d *db.DB, files []db.Orphan, leaving []int64, moved map[int64]string) ([]db.Reunion, error) {
		if end, ok := ctx.Deadline(); ok {
			half, cancel := context.WithTimeout(ctx, time.Until(end)/2)
			defer cancel()
			ctx = half
		}
		return scan.FindCopies(ctx, d, files, leaving, moved)
	}
	lib, followed, err := library.Change(r.Context(), s.db, id, c, find, s.now().UnixMilli())
	switch {
	case errors.Is(err, db.ErrNotFound):
		s.fail(w, r, http.StatusNotFound, "not_found", "no such library")
		return
	case errors.Is(err, db.ErrNameTaken):
		s.fail(w, r, http.StatusConflict, "conflict", "a library with that name exists")
		return
	case errors.Is(err, db.ErrKindChange):
		s.fail(w, r, http.StatusBadRequest, "bad_request", "a films or a shows library can become mixed, and no other change of kind is allowed")
		return
	case errors.Is(err, db.ErrVideosProfile):
		s.fail(w, r, http.StatusBadRequest, "bad_request", "a home-videos library matches nothing, so it has the default profile only")
		return
	case errors.Is(err, db.ErrRootOverlap):
		s.fail(w, r, http.StatusConflict, "conflict", "a folder is, contains or lies inside one that a library already scans")
		return
	case errors.Is(err, db.ErrNoSuchRoot):
		s.fail(w, r, http.StatusBadRequest, "bad_request", "a folder to remove or to move is not one of this library's, or is named twice")
		return
	case errors.Is(err, db.ErrRootCount):
		s.fail(w, r, http.StatusBadRequest, "bad_request", "a library has 1 to 32 folders")
		return
	case errors.Is(err, db.ErrFollowHeld):
		s.fail(w, r, http.StatusConflict, "conflict",
			"files of this folder were moved to where a scan's changes are held for you: put that right, or let it through, and take the folder out after")
		return
	case errors.Is(err, db.ErrFollowAstray):
		s.fail(w, r, http.StatusConflict, "conflict",
			"files of this folder were moved to where they are not read as the titles they were: several as one, as when a video lies beside their folders, or as none, as episodes in no folder of their own. Nothing was changed. Put that right, scan, and take the folder out after. If several are one title, put any file into the folder that goes and scan first")
		return
	case err != nil && len(c.RemoveRoots) > 0 && (errors.Is(err, context.DeadlineExceeded) || errors.Is(r.Context().Err(), context.DeadlineExceeded)):
		w.Header().Set("Retry-After", "60")
		s.fail(w, r, http.StatusServiceUnavailable, "busy",
			"the files that were moved out of this folder are still being read, or a library is still being built: nothing was changed. Try again in a few minutes")
		return
	case err != nil:
		s.internal(w, r, err)
		return
	}
	if followed.Files > 0 {
		s.log.Info("the titles of a folder that was taken out followed their files", "library", id, "files", followed.Files, "to", followed.Libraries)
	}
	// A folder that was removed is watched no more, and neither is the
	// path a moved folder had: the scan that follows watches it where it
	// is now. One that was added again as it was removed is still there.
	gone := slices.DeleteFunc(slices.Clone(c.RemoveRoots), func(rid int64) bool {
		return slices.ContainsFunc(lib.Roots, func(r model.Root) bool { return r.ID == rid })
	})
	for _, m := range c.MoveRoots {
		gone = append(gone, m.ID)
	}
	if s.scans != nil && len(gone) > 0 {
		s.scans.Forget(gone)
	}
	// Folders added or moved are scanned, and a library of a new kind is
	// read again by it: a scan builds its items. So is a library that
	// lost a folder: its collections are made again from the films it has
	// left. So is one whose profile changed, which numbers its series by
	// Anime-Lists or stops doing so.
	profile := c.Profile != nil && lib.Profile != before.Profile
	if s.scans != nil && (len(c.AddRoots) > 0 || len(c.MoveRoots) > 0 || len(c.RemoveRoots) > 0 || (before.Kind != "" && lib.Kind != before.Kind) || profile) {
		s.scans.Request(id)
	}
	// So is another library that the titles of a removed folder followed
	// their files to.
	for _, l := range followed.Libraries {
		if s.scans != nil && l != id {
			s.scans.Request(l)
		}
	}
	if profile && lib.Profile == "anime" {
		// The change is made, however little of the call's time is left.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), s.deadline/2)
		defer cancel()
		s.searchAnime(ctx, id)
	}
	writeJSON(w, http.StatusOK, adminLibraryJSON(lib))
}

// searchAnime searches again, the files first, for everything without a
// match in a library that has just become anime, with the anime files
// held; without them, their download does that. The change is saved
// already, so what fails here is only logged.
func (s *Server) searchAnime(ctx context.Context, libraryID int64) {
	if s.matches == nil {
		return
	}
	held, err := s.db.AnimeHeld(ctx)
	if err == nil && held {
		_, err = s.matches.QueueAnime(ctx, libraryID)
	}
	if err != nil {
		s.log.Error("cannot queue searches after a change of profile", "library", libraryID, "err", err)
	}
}

// handleDeleteLibrary is DELETE /admin/libraries/{id}: the library goes,
// with its items and everyone's watch state for them.
func (s *Server) handleDeleteLibrary(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r, "library")
	if !ok {
		return
	}
	roots, err := s.db.DeleteLibrary(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		s.fail(w, r, http.StatusNotFound, "not_found", "no such library")
		return
	} else if err != nil {
		s.internal(w, r, err)
		return
	}
	if s.scans != nil && len(roots) > 0 {
		s.scans.Forget(roots)
	}
	w.WriteHeader(http.StatusNoContent)
}

// fsMaxFolders is the most folders GET /admin/fs lists, and fsCountCap how
// many entries of one it counts: a folder with more says fsCountCap. A
// variable, for a test to lower.
const fsMaxFolders = 500

var fsCountCap = 100_000

type fsFolderBody struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Entries  *int   `json:"entries"`
	Readable bool   `json:"readable"`
}

// fsFolders is a folder on the server with the folders inside it.
type fsFolders struct {
	Path      string         `json:"path"`
	Parent    *string        `json:"parent"`
	Truncated bool           `json:"truncated"`
	Folders   []fsFolderBody `json:"folders"`
}

var (
	errNoFolder   = errors.New("not a folder on the server")
	errUnreadable = errors.New("the server cannot read this folder")
)

// handleFS is GET /admin/fs: the folders inside a folder on the server,
// by name, for choosing a library's folders (docs/04-api.md, section
// 8.2).
func (s *Server) handleFS(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	for k := range q {
		if k != "path" {
			s.fail(w, r, http.StatusBadRequest, "bad_request", "the parameter is path")
			return
		}
	}
	p := q.Get("path")
	if p == "" {
		p = "/"
	}
	if !filepath.IsAbs(p) {
		s.fail(w, r, http.StatusBadRequest, "bad_request", "path is an absolute path")
		return
	}
	p = filepath.Clean(p)
	body, err := away.Do(r.Context(), s.away, "list "+p, func(ctx context.Context) (fsFolders, error) { return s.listFolder(ctx, p) })
	switch {
	case errors.Is(err, away.ErrFull):
		s.fail(w, r, http.StatusServiceUnavailable, "unavailable", "the server still waits for other folders that do not open, as when a disk or a network mount is away, and could not look at this one")
	case s.outOfTime(w, r): // and a client that went is not answered
	case err != nil:
		s.fail(w, r, http.StatusNotFound, "not_found", err.Error())
	default:
		writeJSON(w, http.StatusOK, body)
	}
}

// listFolder reads the folder at p, a cleaned path, and each folder in it,
// and nothing deeper, until ctx ends.
func listFolder(ctx context.Context, p string) (fsFolders, error) {
	body := fsFolders{Path: p, Folders: []fsFolderBody{}}
	if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
		return body, errNoFolder
	}
	names, err := folderNames(ctx, p)
	if err != nil {
		return body, errUnreadable
	}
	slices.Sort(names)
	if p != "/" {
		parent := filepath.Dir(p)
		body.Parent = &parent
	}
	if len(names) > fsMaxFolders {
		names, body.Truncated = names[:fsMaxFolders], true
	}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return body, err // the request is over: nobody reads the rest
		}
		child := filepath.Join(p, name)
		f := fsFolderBody{Name: name, Path: child}
		if n, err := countEntries(ctx, child, fsCountCap); err == nil {
			f.Entries, f.Readable = &n, true
		}
		body.Folders = append(body.Folders, f)
	}
	return body, nil
}

// outOfTime reports whether a request is over before its folders were
// read, and answers one whose time ran out. A client that went reads no
// answer.
func (s *Server) outOfTime(w http.ResponseWriter, r *http.Request) bool {
	err := r.Context().Err()
	if errors.Is(err, context.DeadlineExceeded) {
		s.fail(w, r, http.StatusServiceUnavailable, "unavailable", "the folders did not open in time, as when a disk or a network mount is away")
	}
	return err != nil
}

// folderNames lists the folders in dir, and the links to folders, leaving
// out names that begin with a dot. It reads the folder in batches, so a
// large one is never held whole.
func folderNames(ctx context.Context, dir string) ([]string, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var names []string
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		batch, err := f.ReadDir(256)
		for _, e := range batch {
			name := e.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			switch {
			case e.IsDir():
				names = append(names, name)
			case e.Type()&os.ModeSymlink != 0:
				if fi, err := os.Stat(filepath.Join(dir, name)); err == nil && fi.IsDir() {
					names = append(names, name)
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return names, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// countEntries counts what is directly inside a folder, in batches, up to
// limit entries, and stops when ctx ends.
func countEntries(ctx context.Context, dir string, limit int) (int, error) {
	f, err := os.Open(dir)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	n := 0
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		batch, err := f.Readdirnames(256)
		n += len(batch)
		if n >= limit {
			return limit, nil
		}
		if errors.Is(err, io.EOF) {
			return n, nil
		}
		if err != nil {
			return 0, err
		}
	}
}
