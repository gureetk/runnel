// SPDX-License-Identifier: GPL-3.0-or-later

// Package meta brings what is not in the files themselves: artwork, and
// from stage 4 matching and metadata (docs/06-library-and-metadata.md,
// sections 6 to 8).
package meta

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gureetk/runnel/internal/config"
	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/meta/tmdb"
	"github.com/gureetk/runnel/internal/parse"
	"github.com/gureetk/runnel/internal/scan"
	"github.com/gureetk/runnel/internal/tasks"
)

// Widths are the widths kept of each kind of image
// (docs/06-library-and-metadata.md, section 8).
var Widths = map[string][]int{"poster": {342, 500}, "backdrop": {780, 1280}, "thumb": {440, 780}, "logo": {500}}

// providerSize is the size of TMDB's image downloaded for each kind: the
// smallest of its sizes that is as wide as the kind's widest width, or
// its original where none is (section 8 there).
var providerSize = map[string]string{"poster": "w500", "backdrop": "w1280", "logo": "w500", "thumb": "original"}

// maxImage is the most an image's download may be.
const maxImage = 32 << 20

// maxPixels is the most an image that is scaled may hold: more than a
// camera's or a scanner's picture needs, and less than a small file can
// be made to decode to.
var maxPixels int64 = 100_000_000

// kindsFor are the kinds of local image each type of item takes.
var kindsFor = map[string][]string{
	"movie": {"poster", "backdrop", "logo"}, "series": {"poster", "backdrop", "logo"},
	"season": {"poster"}, "episode": {"thumb"}, "video": {"thumb"},
}

// Artwork makes items' images from the image files in their folders: it
// finds them after a scan, and scales each once with an ffmpeg child.
type Artwork struct {
	db      *db.DB
	dir     string // images/ in the data directory
	ffmpeg  string // "" when it cannot be found: nothing is scaled
	ffprobe string
	log     *slog.Logger
	now     func() time.Time
	http    *http.Client
	base    string // where the provider's images are
	// Queued is called after image work was queued.
	Queued func()
	// Lost, when set, is told of the items whose local images went, so
	// that the provider's images are fetched in their place.
	Lost func(ctx context.Context, items []int64)
}

// NewArtwork keeps images under dataDir/images, made by the ffmpeg and
// ffprobe at the paths given.
func NewArtwork(d *db.DB, dataDir, ffmpeg, ffprobe string, log *slog.Logger) *Artwork {
	return &Artwork{db: d, dir: filepath.Join(dataDir, "images"), ffmpeg: ffmpeg, ffprobe: ffprobe, log: log, now: time.Now,
		http: &http.Client{Timeout: time.Minute}, base: tmdb.ImageBase}
}

// SetImageBase points the provider's images at another address, for
// tests.
func (a *Artwork) SetImageBase(base string) { a.base = base }

// Path is where an image's file of one width is kept.
func (a *Artwork) Path(key, kind string, width int) string {
	return filepath.Join(a.dir, key[:2], key+"_"+strconv.Itoa(width)+extension(kind))
}

// extension is the format an image is kept in: PNG for a logo, which
// needs its transparency, JPEG for the rest.
func extension(kind string) string {
	if kind == "logo" {
		return ".png"
	}
	return ".jpg"
}

// codecOf is the codec of the files kept for a kind of image, as ffprobe
// names it.
func codecOf(kind string) string {
	if kind == "logo" {
		return "png"
	}
	return "mjpeg"
}

// slot is an item's image of one kind.
type slot struct {
	item int64
	kind string
}

// owner is an item whose images a folder holds, with the base names its
// images' names may begin with: "" for a name alone.
type owner struct {
	item  int64
	typ   string
	bases []string
}

// task is what an image task is about: a local file, or a provider's
// image.
type task struct {
	Item   int64  `json:"item"`
	Kind   string `json:"kind"`
	Root   int64  `json:"root,omitempty"`
	Path   string `json:"path,omitempty"`   // below the root
	Source string `json:"source,omitempty"` // the provider: tmdb; or frame, a frame of a home video
	Ref    string `json:"ref,omitempty"`    // the provider's path of the image
	File   int64  `json:"file,omitempty"`   // a frame's file
	// Of is the title a provider's image was wanted for: it is written
	// onto the item only while the item is still that one.
	Of *db.Title `json:"of,omitempty"`
}

// providerKey is the key of a provider's image, by the provider and its
// path (section 8 there).
func (a *Artwork) providerKey(ctx context.Context, source, ref string) (string, error) {
	return a.db.ImageKey(ctx, source+":"+ref)
}

// Want queues the download of a provider's image of an item, unless the
// item has a local image of that kind, which comes first, or has this one
// already with its files. A thumb waits behind every other image, until
// its season is opened (Hurry).
func (a *Artwork) Want(ctx context.Context, libraryID, itemID int64, kind, ref string, of ...db.Title) error {
	if ref == "" {
		return nil
	}
	image, err := a.providerKey(ctx, "tmdb", ref)
	if err != nil {
		return err
	}
	wanted, set, err := a.db.ImageWanted(ctx, itemID, kind, image)
	if err != nil || !wanted && (set.Key == "" || a.filesThere(set, kind)) {
		return err
	}
	job := task{Item: itemID, Kind: kind, Source: "tmdb", Ref: ref}
	if len(of) > 0 {
		title := of[0]
		title.Item = itemID
		job.Of = &title
	}
	payload, _ := json.Marshal(job)
	var runAfter int64
	if kind == "thumb" {
		runAfter = 1
	}
	key := "tmdb:" + strconv.FormatInt(itemID, 10) + ":" + kind
	if err := a.db.QueueTask(ctx, "image", key, libraryID, string(payload), runAfter, a.now().UnixMilli()); err != nil {
		return err
	}
	if a.Queued != nil {
		a.Queued()
	}
	return nil
}

// Hurry moves a season's episodes' thumbs to the front of the image work,
// as when a client opens the season.
func (a *Artwork) Hurry(ctx context.Context, seasonID int64) {
	if err := a.db.HurryThumbs(ctx, seasonID); err != nil && ctx.Err() == nil {
		a.log.Error("cannot move a season's thumbs forward", "season", seasonID, "err", err)
	}
}

// Sync gives a library's items the local images that a scan of one of
// its roots found (docs/06-library-and-metadata.md, section 4.8): it
// queues a task for each image that is new or changed, and removes the
// images whose files went. Only images whose paths the scan looked at
// are removed.
func (a *Artwork) Sync(ctx context.Context, libraryID, rootID int64, inScope func(rel string) bool, found []db.LocalSource) error {
	want, err := a.match(ctx, libraryID, rootID, found)
	if err != nil {
		return err
	}
	have, err := a.db.LocalImages(ctx, libraryID)
	if err != nil {
		return err
	}
	kept := map[slot]bool{}
	var gone []int64
	for _, im := range have {
		s := slot{im.ItemID, im.Kind}
		w, wanted := want[s]
		switch {
		case wanted && w == im.Source && a.filesThere(db.ImageSet{Key: im.Key, Widths: im.Widths}, im.Kind):
			// Unchanged, and its files are there: a deleted images folder
			// is made again by the next scan.
			kept[s] = true
		case !wanted && im.Source.Root == rootID && inScope(im.Source.Path),
			!wanted && im.Orphan && im.Root == rootID && inScope(im.Folder+"/"):
			// Its file went, or the folder that held it was taken out of
			// the library and the item followed its files here without it.
			gone = append(gone, im.ID)
		}
	}
	queued := false
	for s, src := range want {
		if kept[s] {
			continue
		}
		payload, _ := json.Marshal(task{Item: s.item, Kind: s.kind, Root: src.Root, Path: src.Path})
		key := "image:" + strconv.FormatInt(s.item, 10) + ":" + s.kind
		if err := a.db.AddTask(ctx, "image", key, libraryID, string(payload), a.now().UnixMilli()); err != nil {
			return err
		}
		queued = true
	}
	if len(gone) > 0 {
		keys, err := a.db.RemoveImages(ctx, gone)
		if err != nil {
			return err
		}
		a.removeFiles(keys)
		if a.Lost != nil {
			var items []int64
			for _, im := range have {
				if slices.Contains(gone, im.ID) {
					items = append(items, im.ItemID)
				}
			}
			a.Lost(ctx, items)
		}
	}
	if queued && a.Queued != nil {
		a.Queued()
	}
	// A home video without a local thumb shows a frame of its file.
	return a.wantFrames(ctx, rootID, 0, func(w db.FrameWanted) bool {
		_, local := want[slot{w.ItemID, "thumb"}]
		return !local && inScope(w.Path)
	})
}

// Probed is told that a file was probed: a home video that it plays, and
// that has no local thumb, is given a frame of it. A frame needs the
// file's duration, which only its probe gives.
func (a *Artwork) Probed(ctx context.Context, fileID int64) {
	if err := a.wantFrames(ctx, 0, fileID, nil); err != nil && ctx.Err() == nil {
		a.log.Error("cannot queue a frame of a video", "file", fileID, "err", err)
	}
}

// wantFrames queues a frame for each home video of a root, or of a file,
// that has no frame of its file as it is now, or whose frame's files are
// gone, and that keep, when it is not nil, says it wants one.
func (a *Artwork) wantFrames(ctx context.Context, rootID, fileID int64, keep func(db.FrameWanted) bool) error {
	wanted, err := a.db.FramesWanted(ctx, rootID, fileID)
	if err != nil {
		return err
	}
	queued := false
	for _, w := range wanted {
		if keep != nil && !keep(w) {
			continue
		}
		frame, err := a.frameKey(ctx, w.Fingerprint)
		if err != nil {
			return err
		}
		if w.FrameKey == frame && a.filesThere(db.ImageSet{Key: w.FrameKey, Widths: w.FrameWidths}, "thumb") {
			continue
		}
		payload, _ := json.Marshal(task{Item: w.ItemID, Kind: "thumb", Source: "frame", File: w.FileID})
		// Frames wait behind the images already queued, as stills do.
		key := "frame:" + strconv.FormatInt(w.ItemID, 10)
		if err := a.db.QueueTask(ctx, "image", key, w.LibraryID, string(payload), 1, a.now().UnixMilli()); err != nil {
			return err
		}
		queued = true
	}
	if queued && a.Queued != nil {
		a.Queued()
	}
	return nil
}

// frameKey is the key of a frame of a file with this fingerprint.
func (a *Artwork) frameKey(ctx context.Context, fingerprint string) (string, error) {
	return a.db.ImageKey(ctx, "frame:"+fingerprint)
}

// FramePlace is how far into a video its frame is taken: a tenth of its
// duration, past a fade from black at the start.
const FramePlace = 10

// runFrame takes a frame of a home video's file, a tenth of the way in,
// scales it as a thumb and stores it as the video's thumb, with the file's
// fingerprint as its ref. A video that has a local thumb now, or whose
// file is gone or changed, leaves nothing to do: a new probe of the file
// queues its frame again.
func (a *Artwork) runFrame(ctx context.Context, job task) error {
	wanted, err := a.db.FramesWanted(ctx, 0, job.File)
	if err != nil {
		return err
	}
	var w *db.FrameWanted
	for i := range wanted {
		if wanted[i].ItemID == job.Item {
			w = &wanted[i]
		}
	}
	if w == nil {
		return nil
	}
	key, err := a.frameKey(ctx, w.Fingerprint)
	if err != nil {
		return err
	}
	if w.FrameKey == key && a.filesThere(db.ImageSet{Key: key, Widths: w.FrameWidths}, "thumb") {
		return nil
	}
	if a.ffmpeg == "" || a.ffprobe == "" {
		return &tasks.Pause{Err: errors.New("ffmpeg and ffprobe are needed to take a frame of a video"), For: noToolWait}
	}
	root, err := a.db.RootPath(ctx, w.RootID)
	if errors.Is(err, db.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	file := filepath.Join(root, filepath.FromSlash(w.Path))
	if !strings.HasPrefix(file, strings.TrimSuffix(root, "/")+"/") || a.refused(root, file) {
		return nil
	}
	if err := os.MkdirAll(filepath.Join(a.dir, key[:2]), 0o755); err != nil {
		return err
	}
	frame := filepath.Join(a.dir, key[:2], fmt.Sprintf("%s.frame%x.jpg", key, rand.Uint64()))
	defer os.Remove(frame)
	// 0:V:0 is the first video stream that is not a cover picture.
	take := func(from ...string) error {
		args := append([]string{"-v", "error", "-nostdin", "-y"}, from...)
		_, err := a.ffrun(ctx, a.ffmpeg, append(args, "-i", file, "-map", "0:V:0", "-frames:v", "1", "-q:v", "2", frame)...)
		return err
	}
	err = take("-ss", strconv.FormatFloat(float64(w.DurationMS/FramePlace)/1000, 'f', 3, 64))
	// A video of one frame, or of a few, may have none that far in: its
	// first is taken.
	if fi, serr := os.Stat(frame); serr != nil || fi.Size() == 0 {
		err = take()
	}
	if err != nil {
		return err
	}
	set, err := a.scale(ctx, frame, key, "thumb", true)
	if err != nil {
		return err
	}
	gone, err := a.db.SetProviderImage(ctx, w.ItemID, "thumb", "frame", set, w.Fingerprint)
	if err != nil {
		return err
	}
	a.removeFiles(gone)
	return nil
}

// match finds, for each item of the library, the image file of each kind
// it takes: in a film's or a series' folder, by the names of section 4.8
// alone or after its video's base name and a dash; in a season's folder,
// its poster; beside an episode, the episode's base name and "-thumb".
// Where a folder holds several of one kind, the most preferred name is
// taken.
//
// Only the items of the top folders that hold the images found are read:
// an image belongs to an item of its own top folder, whose key begins
// with it. An image at the top of the root, beside a lone film, reads the
// whole root; a scan finds one only when it walks the whole root.
func (a *Artwork) match(ctx context.Context, libraryID, rootID int64, found []db.LocalSource) (map[slot]db.LocalSource, error) {
	scope := db.Scope{rootID: {}}
	for _, src := range found {
		if !strings.Contains(src.Path, "/") {
			scope.Whole(rootID)
			break
		}
		scope.Add(rootID, db.Top(src.Path))
	}
	items, err := a.db.LibraryItemsIn(ctx, libraryID, scope)
	if err != nil {
		return nil, err
	}
	files, err := a.db.LibraryFilesIn(ctx, libraryID, scope)
	if err != nil {
		return nil, err
	}
	relOf := map[int64]string{}
	for _, f := range files {
		relOf[f.ID] = f.RelPath
	}
	owners := map[string][]owner{}  // folder -> the items whose images it holds
	seasons := map[[2]int64]int64{} // series id, season -> season item
	seriesKey := map[int64]string{}
	for _, it := range items {
		switch it.Type {
		case "series":
			if it.RootID == rootID {
				seriesKey[it.ID] = it.PathKey
				owners[it.PathKey] = append(owners[it.PathKey], owner{it.ID, "series", []string{""}})
			}
		case "season":
			seasons[[2]int64{it.SeriesID, int64(it.Season)}] = it.ID
		}
	}
	for _, it := range items {
		switch it.Type {
		case "movie":
			if it.RootID != rootID {
				continue
			}
			var bases []string
			for _, f := range it.FileIDs {
				bases = append(bases, parse.Base(relOf[f]))
			}
			if dir := path.Dir(it.PathKey); it.PathKey == relOf[firstOf(it.FileIDs)] && dir == "." {
				owners[""] = append(owners[""], owner{it.ID, "movie", bases}) // a lone file: its base name, then a dash
			} else {
				owners[it.PathKey] = append(owners[it.PathKey], owner{it.ID, "movie", append([]string{""}, bases...)})
			}
		case "episode":
			if _, ok := seriesKey[it.SeriesID]; !ok {
				continue
			}
			for _, f := range it.FileIDs {
				rel := relOf[f]
				dir := path.Dir(rel)
				if dir == "." {
					dir = ""
				}
				owners[dir] = append(owners[dir], owner{it.ID, "episode", []string{parse.Base(rel)}})
			}
		case "video":
			// A home video's thumb is beside its file, named for it, as an
			// episode's is.
			if it.RootID != rootID {
				continue
			}
			dir := path.Dir(it.PathKey)
			if dir == "." {
				dir = ""
			}
			owners[dir] = append(owners[dir], owner{it.ID, "video", []string{parse.Base(it.PathKey)}})
		}
	}
	// Season folders: a folder of a series whose name is a season's.
	for series, key := range seriesKey {
		for _, src := range found {
			dir := path.Dir(src.Path)
			if path.Dir(dir) != key {
				continue
			}
			if n, ok := parse.SeasonFolder(path.Base(dir)); ok {
				if id, ok := seasons[[2]int64{series, int64(n)}]; ok && !hasOwner(owners[dir], id) {
					owners[dir] = append(owners[dir], owner{id, "season", []string{""}})
				}
			}
		}
	}

	best := map[slot]db.LocalSource{}
	rank := map[slot]int{}
	for _, src := range found {
		dir := path.Dir(src.Path)
		if dir == "." {
			dir = ""
		}
		kind, prefix, r, ok := parse.LocalImage(path.Base(src.Path))
		if !ok {
			continue
		}
		for _, o := range owners[dir] {
			if !slices.Contains(kindsFor[o.typ], kind) || !slices.Contains(o.bases, prefix) {
				continue
			}
			if (o.typ == "episode" || o.typ == "video") && prefix == "" {
				continue // an episode's image, and a home video's, is named for it
			}
			s := slot{o.item, kind}
			if old, ok := rank[s]; !ok || r < old || (r == old && src.Path < best[s].Path) {
				best[s], rank[s] = src, r
			}
		}
	}
	return best, nil
}

func firstOf(ids []int64) int64 {
	if len(ids) == 0 {
		return 0
	}
	return ids[0]
}

func hasOwner(list []owner, id int64) bool {
	for _, o := range list {
		if o.item == id {
			return true
		}
	}
	return false
}

// Kind is the queue's kind for images.
func (a *Artwork) Kind() tasks.Kind {
	return tasks.Kind{Name: "image", Limit: 2, Run: a.run}
}

// noToolWait is how long image work waits after ffmpeg or ffprobe could
// not be run.
const noToolWait = time.Minute

// run makes one image: it reads the file's fingerprint for its key,
// scales the file to the kind's widths, works out its colour and aspect
// ratio, and stores it as the item's image of that kind. A file that is
// gone leaves nothing to do: the next scan removes its image.
func (a *Artwork) run(ctx context.Context, t db.Task) error {
	var job task
	if err := json.Unmarshal([]byte(t.Payload), &job); err != nil {
		return fmt.Errorf("image task %s: %w", t.Key, err)
	}
	if job.Source == "frame" {
		return a.runFrame(ctx, job)
	}
	if job.Source != "" {
		return a.runProvider(ctx, job)
	}
	root, err := a.db.RootPath(ctx, job.Root)
	if errors.Is(err, db.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	file := filepath.Join(root, filepath.FromSlash(job.Path))
	if !strings.HasPrefix(file, strings.TrimSuffix(root, "/")+"/") || a.refused(root, file) {
		return nil
	}
	fi, err := os.Stat(file)
	if err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	fp, err := scan.Fingerprint(file)
	if err != nil {
		return nil
	}
	key, err := a.db.ImageKey(ctx, "local:"+fp)
	if err != nil {
		return err
	}
	src := db.LocalSource{Root: job.Root, Path: job.Path, Size: fi.Size(), MtimeNS: fi.ModTime().UnixNano()}

	set, ok, err := a.db.ImageOfItem(ctx, job.Item, job.Kind, key)
	if err != nil {
		return err
	}
	if !ok || !a.filesThere(set, job.Kind) {
		if a.ffmpeg == "" || a.ffprobe == "" {
			return &tasks.Pause{Err: errors.New("ffmpeg and ffprobe are needed to scale images"), For: noToolWait}
		}
		if set, err = a.scale(ctx, file, key, job.Kind, false); err != nil {
			return err
		}
	}
	gone, err := a.db.SetLocalImage(ctx, job.Item, job.Kind, set, src)
	if err != nil {
		return err
	}
	a.removeFiles(gone)
	return nil
}

// runProvider downloads a provider's image into the image folder,
// scales it as a local file is scaled, and stores it as the item's image
// of that kind. One the provider does not have leaves nothing to do; one
// the item no longer wants is not downloaded.
func (a *Artwork) runProvider(ctx context.Context, job task) error {
	key, err := a.providerKey(ctx, job.Source, job.Ref)
	if err != nil {
		return err
	}
	// The path is added to the provider's address: one that is not a file's
	// name below the size is not asked for.
	if !ImagePath(job.Ref) {
		a.log.Warn("image: the provider's path is not one of an image", "item", job.Item, "kind", job.Kind)
		return nil
	}
	wanted, set, err := a.db.ImageWanted(ctx, job.Item, job.Kind, key)
	if err != nil {
		return err
	}
	if !wanted && (set.Key == "" || a.filesThere(set, job.Kind)) {
		return nil
	}
	if a.ffmpeg == "" || a.ffprobe == "" {
		return &tasks.Pause{Err: errors.New("ffmpeg and ffprobe are needed to scale images"), For: noToolWait}
	}
	if err := os.MkdirAll(filepath.Join(a.dir, key[:2]), 0o755); err != nil {
		return err
	}
	file := filepath.Join(a.dir, key[:2], fmt.Sprintf("%s.download%x%s", key, rand.Uint64(), path.Ext(job.Ref)))
	defer os.Remove(file)
	found, err := a.download(ctx, a.base+providerSize[job.Kind]+job.Ref, file)
	if err != nil || !found {
		return err
	}
	if set, err = a.scale(ctx, file, key, job.Kind, true); err != nil {
		return err
	}
	var of []db.Title
	if job.Of != nil {
		of = append(of, *job.Of)
	}
	gone, err := a.db.SetProviderImage(ctx, job.Item, job.Kind, job.Source, set, job.Ref, of...)
	if err != nil {
		return err
	}
	a.removeFiles(gone)
	return nil
}

// download writes an image to file, as it arrives: found is false for one
// the provider does not have.
func (a *Artwork) download(ctx context.Context, url, file string) (found bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false, err
	}
	resp, err := a.http.Do(req)
	if err != nil {
		return false, fmt.Errorf("image: %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return false, nil
	case resp.StatusCode != http.StatusOK:
		return false, fmt.Errorf("image: the provider answered %d", resp.StatusCode)
	}
	err = writeAtMost(file, resp.Body, maxImage)
	return err == nil, err
}

// errTooLarge is a download larger than an image may be.
var errTooLarge = fmt.Errorf("image: larger than %d bytes", maxImage)

// writeAtMost writes what r gives to file, as it arrives, and fails with
// errTooLarge past limit bytes.
func writeAtMost(file string, r io.Reader, limit int64) error {
	f, err := os.Create(file)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, limit+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > limit {
		err = errTooLarge
	}
	return err
}

// refused reports whether the rule for links (D78) keeps a file of a library
// from being read: it is reached through a link out of the root's folder, or
// into the data directory. It says so in the log.
func (a *Artwork) refused(root, file string) bool {
	err := a.db.Links.Check(root, file)
	if err != nil {
		a.log.Warn("image: the file is not read", "path", file, "err", err)
	}
	return err != nil
}

func (a *Artwork) filesThere(set db.ImageSet, kind string) bool {
	for _, w := range set.Widths {
		if _, err := os.Stat(a.Path(set.Key, kind, w)); err != nil {
			return false
		}
	}
	return len(set.Widths) > 0
}

// scale writes the image at each width of its kind, none wider than the
// file itself, and reads its colour from the smallest. With asIs, a file
// already of a width and in the kind's format is kept as it is: a
// provider's download, which needs no encoding again.
func (a *Artwork) scale(ctx context.Context, file, key, kind string, asIs bool) (db.ImageSet, error) {
	w, h, codec, err := a.size(ctx, file)
	if err != nil {
		return db.ImageSet{}, err
	}
	set := db.ImageSet{Key: key, Aspect: float64(w) / float64(h)}
	for _, target := range Widths[kind] {
		if width := min(target, w); !slices.Contains(set.Widths, width) {
			set.Widths = append(set.Widths, width)
		}
	}
	slices.Sort(set.Widths)
	if err := os.MkdirAll(filepath.Join(a.dir, key[:2]), 0o755); err != nil {
		return db.ImageSet{}, err
	}
	for _, width := range set.Widths {
		out := a.Path(key, kind, width)
		// Two items may show one picture, whose image tasks then write the
		// same key at once: each writes a file of its own and renames it.
		tmp := fmt.Sprintf("%s.tmp%x%s", out, rand.Uint64(), extension(kind))
		// A file already of that width and format is kept as it is, not
		// encoded again.
		if asIs && width == w && codec == codecOf(kind) {
			if err := copyFile(file, tmp); err != nil {
				os.Remove(tmp)
				return db.ImageSet{}, err
			}
			if err := os.Rename(tmp, out); err != nil {
				return db.ImageSet{}, err
			}
			continue
		}
		args := []string{"-v", "error", "-nostdin", "-y", "-i", file, "-vf", "scale=" + strconv.Itoa(width) + ":-1", "-frames:v", "1"}
		if kind != "logo" {
			args = append(args, "-q:v", "3")
		}
		if _, err := a.ffrun(ctx, a.ffmpeg, append(args, tmp)...); err != nil {
			os.Remove(tmp)
			return db.ImageSet{}, err
		}
		if err := os.Rename(tmp, out); err != nil {
			return db.ImageSet{}, err
		}
	}
	// The colour: the smallest width, averaged to one pixel.
	rgb, err := a.ffrun(ctx, a.ffmpeg, "-v", "error", "-nostdin", "-i", a.Path(key, kind, set.Widths[0]),
		"-vf", "scale=1:1:flags=area", "-frames:v", "1", "-f", "rawvideo", "-pix_fmt", "rgb24", "pipe:1")
	if err == nil && len(rgb) >= 3 {
		set.Color = fmt.Sprintf("#%02x%02x%02x", rgb[0], rgb[1], rgb[2])
	}
	return set, nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// size is an image's width and height, and the codec that its content is,
// whatever its name says. One of more than maxPixels is refused before
// anything decodes it whole.
func (a *Artwork) size(ctx context.Context, file string) (width, height int, codec string, err error) {
	out, err := a.ffrun(ctx, a.ffprobe, "-v", "error", "-select_streams", "v:0",
		"-show_entries", "stream=codec_name,width,height", "-of", "default=noprint_wrappers=1", file)
	if err != nil {
		return 0, 0, "", err
	}
	for _, line := range strings.Fields(string(out)) {
		switch k, v, _ := strings.Cut(line, "="); k {
		case "codec_name":
			codec = v
		case "width":
			width, _ = strconv.Atoi(v)
		case "height":
			height, _ = strconv.Atoi(v)
		}
	}
	if width <= 0 || height <= 0 {
		return 0, 0, "", fmt.Errorf("image %s: ffprobe read no size", file)
	}
	if int64(width)*int64(height) > maxPixels {
		return 0, 0, "", fmt.Errorf("image %s: %d by %d pixels is more than is scaled", file, width, height)
	}
	return width, height, codec, nil
}

// ffrun runs ffmpeg or ffprobe for at most a minute, and returns what it
// printed. One that cannot be run pauses image work.
func (a *Artwork) ffrun(ctx context.Context, bin string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = config.ChildEnv()
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := config.RunChild(cmd)
	var exit *exec.ExitError
	switch {
	case err == nil:
		return stdout.Bytes(), nil
	case errors.As(err, &exit):
		return nil, fmt.Errorf("%s: %s", filepath.Base(bin), strings.TrimSpace(stderr.String()))
	case ctx.Err() != nil:
		return nil, fmt.Errorf("%s: %w", filepath.Base(bin), ctx.Err())
	default:
		return nil, &tasks.Pause{Err: fmt.Errorf("%s cannot be run: %w", bin, err), For: noToolWait}
	}
}

// sweepAge is how old an image's file must be before Sweep may delete it:
// an image task writes its files before the row that names them.
const sweepAge = time.Hour

// Sweep deletes the files of keys that no image and no person's photo has
// any more: those of items that went with a build, a removed folder or a
// removed library (docs/03-data-model.md, section 4). It reads one of
// the 256 folders of images/ at a time, and returns how many files it
// deleted.
func (a *Artwork) Sweep(ctx context.Context) (int, error) {
	dirs, err := os.ReadDir(a.dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	// Nothing is swept for a while after images were given new keys: their
	// files under the old keys are no image's, and are wanted still (Rekey).
	// A time far ahead, from a clock that was wrong, does not count.
	if at, err := a.db.ImagesRekeyedAt(ctx); err != nil {
		return 0, err
	} else if at != 0 && a.now().Sub(time.UnixMilli(at)).Abs() < oldKeysKept {
		return 0, nil
	}
	old := a.now().Add(-sweepAge)
	deleted := 0
	for _, d := range dirs {
		if !d.IsDir() || len(d.Name()) != 2 {
			continue
		}
		if err := ctx.Err(); err != nil {
			return deleted, err
		}
		dir := filepath.Join(a.dir, d.Name())
		entries, err := os.ReadDir(dir)
		if err != nil {
			return deleted, err
		}
		files := map[string][]string{}
		for _, e := range entries {
			name := e.Name()
			if len(name) < 34 || !strings.HasPrefix(name, d.Name()) {
				continue
			}
			// What a download left when the server stopped during it is no
			// image's, whoever has the key.
			partial := strings.HasPrefix(name[32:], ".download")
			if name[32] != '_' && !partial {
				continue
			}
			if fi, err := e.Info(); err != nil || fi.ModTime().After(old) {
				continue
			}
			if partial {
				if os.Remove(filepath.Join(dir, name)) == nil {
					deleted++
				}
				continue
			}
			files[name[:32]] = append(files[name[:32]], name)
		}
		if len(files) == 0 {
			continue
		}
		used, err := a.db.KeysInUse(ctx, slices.Collect(maps.Keys(files)))
		if err != nil {
			return deleted, err
		}
		for key, names := range files {
			if used[key] {
				continue
			}
			for _, name := range names {
				if os.Remove(filepath.Join(dir, name)) == nil {
					deleted++
				}
			}
		}
	}
	return deleted, nil
}

// removeFiles deletes the files of images that no item has any more.
func (a *Artwork) removeFiles(keys []string) {
	for _, key := range keys {
		matches, _ := filepath.Glob(filepath.Join(a.dir, key[:2], key+"_*"))
		for _, m := range matches {
			os.Remove(m)
		}
	}
}
