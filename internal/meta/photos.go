// SPDX-License-Identifier: GPL-3.0-or-later

package meta

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/meta/tmdb"
	"github.com/gureetk/runnel/internal/tasks"
)

// photoSize is the size of TMDB's people's photos that is downloaded:
// 632 pixels high, 421 wide at 2:3, as wide as the widest width kept
// (docs/06-library-and-metadata.md, sections 6.4 and 8).
const photoSize = "h632"

// The bounds on fetching a photo for a request, which needs no token
// (docs/04-api.md, section 6).
const (
	// PhotoSlots is how many photos are downloaded at once.
	PhotoSlots = 2
	// photoTimeout is how long one download and its scaling may take.
	photoTimeout = 15 * time.Second
	// slotWait is how long a request waits for a slot before it is told
	// to come back.
	slotWait = 15 * time.Second
	// busyRetry is when a request that found every slot taken is told to
	// come back.
	busyRetry = 5 * time.Second
	// photoRetry is how long a photo that could not be fetched is not
	// tried again (P7).
	photoRetry = 24 * time.Hour
	// photoQueue is the most photos that are being fetched or wait for a
	// slot at once: each request that began one may have gone away.
	photoQueue = 64
	// photoPause is how long no photo is downloaded after the provider
	// could not be reached or failed, and the most a 429 may ask.
	photoPause    = time.Minute
	photoPauseMax = time.Hour
)

// imagePath is the shape of a provider's path of an image: one file name
// below the size, nothing that could change the address.
var imagePath = regexp.MustCompile(`^/[A-Za-z0-9_-]+\.[A-Za-z0-9]+$`)

// ImagePath reports whether ref, as a provider gave it, is an image's path
// that may be added to the provider's address.
func ImagePath(ref string) bool { return imagePath.MatchString(ref) }

// Photos fetches a person's photo the first time a client asks for it
// (D33), and never before: matching downloads none.
type Photos struct {
	// Gate is the playback gate: a photo is scaled while no playback is
	// starting (D72). nil is no gate.
	Gate interface{ Wait(context.Context) error }

	art  *Artwork
	key  tmdb.KeySource
	log  *slog.Logger
	http *http.Client
	now  func() time.Time

	slots chan struct{}
	// gateWait is how long a photo waits at the gate before the requests
	// for it are told to come back.
	gateWait time.Duration

	mu     sync.Mutex
	active map[string]*photoCall // the download of each key under way
	until  time.Time             // no download before this
}

// photoCall is one download, which every request for its key waits on.
type photoCall struct {
	done chan struct{}
	ok   bool
	wait time.Duration // > 0: come back after it
}

// NewPhotos fetches photos into the artwork's folder, while a metadata
// key is set.
func NewPhotos(art *Artwork, key tmdb.KeySource, log *slog.Logger) *Photos {
	return &Photos{art: art, key: key, log: log, now: time.Now,
		http:     &http.Client{Timeout: photoTimeout},
		slots:    make(chan struct{}, PhotoSlots),
		gateWait: slotWait,
		active:   map[string]*photoCall{},
	}
}

// Photo answers whether the photo of key is on disk, fetching it first
// when it may. With ok false and wait 0 there is no such photo, now or
// for a day; a wait asks the client to come back after it, as while the
// provider cannot be asked.
//
// Only a key that a person's row holds is fetched, from the path the
// provider's credits gave. One download runs for a key at a time, and at
// most PhotoSlots at once. A try that fails is not repeated for a day.
// One that met a provider it could not reach, or that answered 429 or an
// error of its own, is no failure of the photo: it stops every download
// for a minute, or for what a 429 asks, and is not counted.
func (p *Photos) Photo(ctx context.Context, key string) (ok bool, wait time.Duration) {
	ph, err := p.art.db.PhotoOf(ctx, key)
	if err != nil {
		if !errors.Is(err, db.ErrNotFound) && ctx.Err() == nil {
			p.log.Error("cannot read a person's photo", "err", err)
		}
		return false, 0
	}
	if ph.FetchedAt > 0 && p.there(key) {
		return true, 0
	}
	now := p.now()
	if ph.TriedAt > 0 && now.Sub(time.UnixMilli(ph.TriedAt)) < photoRetry {
		return false, 0
	}
	if !ImagePath(ph.Ref) || p.art.ffmpeg == "" || p.art.ffprobe == "" {
		return false, 0
	}
	if k, err := p.key(ctx); err != nil || k == "" {
		return false, 0 // without a key nothing is fetched
	}
	p.mu.Lock()
	if left := p.until.Sub(now); left > 0 {
		p.mu.Unlock()
		return false, left
	}
	call, running := p.active[key]
	if !running && len(p.active) >= photoQueue {
		p.mu.Unlock()
		return false, busyRetry
	}
	if !running {
		call = &photoCall{done: make(chan struct{})}
		p.active[key] = call
		// The download goes on when the request that began it goes away:
		// another may be waiting for it, and its result is kept.
		go p.fetch(key, ph, call)
	}
	p.mu.Unlock()
	select {
	case <-call.done:
		return call.ok, call.wait
	case <-ctx.Done():
		return false, 0
	}
}

// there is whether every width of the photo of key is on disk.
func (p *Photos) there(key string) bool {
	for _, w := range db.PhotoWidths {
		if _, err := os.Stat(p.art.Path(key, "photo", w)); err != nil {
			return false
		}
	}
	return true
}

// fetch downloads one photo, crops and scales it, and records how that
// went.
func (p *Photos) fetch(key string, ph db.Photo, call *photoCall) {
	defer func() {
		p.mu.Lock()
		delete(p.active, key)
		p.mu.Unlock()
		close(call.done)
	}()
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	case <-time.After(slotWait):
		call.wait = busyRetry
		return
	}
	p.mu.Lock()
	left := p.until.Sub(p.now())
	p.mu.Unlock()
	if left > 0 { // a download that failed while this one waited
		call.wait = left
		return
	}
	color, err := p.take(key, ph.Ref)
	now := p.now()
	var pause *tasks.Pause
	var down *photoDown
	switch {
	case errors.Is(err, errBusy):
		call.wait = busyRetry
		return
	case err == nil:
		if err := p.art.db.SetPhoto(context.Background(), key, ph.Ref, color, now.UnixMilli()); err != nil {
			p.log.Error("cannot record a person's photo", "err", err)
		}
		call.ok = true
		return
	case errors.As(err, &pause):
		// ffmpeg or ffprobe cannot be run: not the photo's fault.
		p.log.Error("cannot scale a person's photo", "err", err)
		return
	case errors.As(err, &down):
		p.mu.Lock()
		p.until = now.Add(down.wait)
		p.mu.Unlock()
		call.wait = down.wait
		p.log.Warn("people's photos cannot be fetched now", "for", down.wait.String(), "err", err)
		return
	}
	p.log.Warn("a person's photo could not be fetched", "person", ph.PersonID, "err", err)
	if err := p.art.db.PhotoFailed(context.Background(), key, ph.Ref, now.UnixMilli()); err != nil {
		p.log.Error("cannot record a person's photo that failed", "err", err)
	}
}

// errBusy is a playback that was starting for as long as a photo waits.
var errBusy = errors.New("photo: a playback is starting")

// take downloads the photo at ref, waits at the gate and writes it at
// every width kept, and returns its average colour.
func (p *Photos) take(key, ref string) (color string, err error) {
	if err := os.MkdirAll(filepath.Join(p.art.dir, key[:2]), 0o755); err != nil {
		return "", err
	}
	// The download goes to the image folder as it arrives, and is removed
	// once scaled.
	file := filepath.Join(p.art.dir, key[:2], fmt.Sprintf("%s.download%x%s", key, rand.Uint64(), path.Ext(ref)))
	defer os.Remove(file)
	ctx, cancel := context.WithTimeout(context.Background(), photoTimeout)
	defer cancel()
	if err := p.download(ctx, ref, file); err != nil {
		return "", err
	}
	if p.Gate != nil {
		wait, stop := context.WithTimeout(context.Background(), p.gateWait)
		defer stop()
		if p.Gate.Wait(wait) != nil {
			return "", errBusy
		}
	}
	ctx, cancel = context.WithTimeout(context.Background(), photoTimeout)
	defer cancel()
	return p.scale(ctx, key, file)
}

// photoDown is a failure of the provider rather than of the photo: it
// could not be reached, or answered 429 or an error of its own. wait is
// how long no photo is downloaded after it.
type photoDown struct {
	err  error
	wait time.Duration
}

func (e *photoDown) Error() string { return e.err.Error() }

// download writes the photo at ref to file.
func (p *Photos) download(ctx context.Context, ref, file string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.art.base+photoSize+ref, nil)
	if err != nil {
		return err
	}
	resp, err := p.http.Do(req)
	if err != nil {
		return &photoDown{fmt.Errorf("photo: %w", err), photoPause}
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return &photoDown{errors.New("photo: the provider answered 429"), retryAfter(resp.Header.Get("Retry-After"), p.now())}
	case resp.StatusCode >= 500:
		return &photoDown{fmt.Errorf("photo: the provider answered %d", resp.StatusCode), photoPause}
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("photo: the provider answered %d", resp.StatusCode)
	}
	err = writeAtMost(file, resp.Body, maxImage)
	// A file that cannot be written is this machine's trouble, and an
	// image too large the photo's: the rest is a download cut short.
	var local *fs.PathError
	if err == nil || errors.Is(err, errTooLarge) || errors.As(err, &local) {
		return err
	}
	return &photoDown{fmt.Errorf("photo: %w", err), photoPause}
}

// scale writes the downloaded photo at every width kept, cropped to 2:3,
// and reads its average colour, in one run of ffmpeg.
func (p *Photos) scale(ctx context.Context, key, file string) (color string, err error) {
	if _, _, _, err := p.art.size(ctx, file); err != nil {
		return "", err
	}
	graph := "[0:v:0]crop=w='min(iw,trunc(ih*2/3))':h='min(ih,trunc(iw*3/2))',split=" + strconv.Itoa(len(db.PhotoWidths)+1)
	for i := range db.PhotoWidths {
		graph += "[in" + strconv.Itoa(i) + "]"
	}
	graph += "[in];[in]scale=1:1:flags=area[colour]"
	for i, w := range db.PhotoWidths {
		h := int(float64(w)/db.PhotoAspect + 0.5)
		graph += fmt.Sprintf(";[in%d]scale=%d:%d[out%d]", i, w, h, i)
	}
	args := []string{"-v", "error", "-nostdin", "-y", "-i", file, "-filter_complex", graph}
	tmps := make([]string, len(db.PhotoWidths))
	for i, w := range db.PhotoWidths {
		tmps[i] = fmt.Sprintf("%s.tmp%x.jpg", p.art.Path(key, "photo", w), rand.Uint64())
		defer os.Remove(tmps[i]) // nothing once it is renamed
		args = append(args, "-map", "[out"+strconv.Itoa(i)+"]", "-frames:v", "1", "-q:v", "3", tmps[i])
	}
	args = append(args, "-map", "[colour]", "-frames:v", "1", "-f", "rawvideo", "-pix_fmt", "rgb24", "pipe:1")
	rgb, err := p.art.ffrun(ctx, p.art.ffmpeg, args...)
	if err != nil {
		return "", err
	}
	for i, w := range db.PhotoWidths {
		if err := os.Rename(tmps[i], p.art.Path(key, "photo", w)); err != nil {
			return "", err
		}
	}
	if len(rgb) < 3 {
		return "", nil // no colour: the photo is there without one
	}
	return fmt.Sprintf("#%02x%02x%02x", rgb[0], rgb[1], rgb[2]), nil
}

// retryAfter is how long a 429 asks to wait, in seconds or until a date:
// a minute without one, an hour at most.
func retryAfter(h string, now time.Time) time.Duration {
	d := photoPause
	if s, err := strconv.Atoi(strings.TrimSpace(h)); err == nil && s >= 0 {
		d = time.Duration(min(s, int(photoPauseMax/time.Second))) * time.Second
	} else if t, err := http.ParseTime(h); err == nil {
		d = t.Sub(now)
	}
	return min(max(d, time.Second), photoPauseMax)
}

// Drop deletes the people's photos fetched before before (D53), so that
// the next request fetches each again, and returns how many went.
func (p *Photos) Drop(ctx context.Context, before time.Time) (int, error) {
	keys, err := p.art.db.DropStalePhotos(ctx, before.UnixMilli())
	if err != nil {
		return 0, err
	}
	p.art.removeFiles(keys)
	return len(keys), nil
}
