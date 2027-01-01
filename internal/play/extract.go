// SPDX-License-Identifier: GPL-3.0-or-later

package play

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gureetk/runnel/internal/config"
)

// What an extraction may take (docs/05-playback.md, section 10).
const (
	// extractsAtOnce is how many extractions run at once, for every file.
	extractsAtOnce = 2
	// DefaultExtractWait is how long an extraction waits for a playback's
	// start to be over, and for its turn, before it is given up as busy.
	DefaultExtractWait = 15 * time.Second
	// fontsTime is how long the pass over a file's attachments has. It
	// reads the file's header and its attachments.
	fontsTime = 2 * time.Minute
	// subsTime is how long the pass over a file's text subtitle tracks
	// has. It reads the whole file.
	subsTime = 30 * time.Minute
)

var (
	// ErrWaited is an extraction that waited DefaultExtractWait for the
	// playback gate or its turn, and was given up.
	ErrWaited = errors.New("playbacks are starting, or other files are being extracted")
	// ErrChanged is a file whose content on disk is not what was scanned:
	// its fingerprint differs.
	ErrChanged = errors.New("the file has changed since it was scanned")
	// ErrGone is a file that cannot be opened.
	ErrGone = errors.New("the file cannot be opened")
)

// ExtractError is ffmpeg that could not extract what was asked.
type ExtractError struct {
	// Message is what ffmpeg said, or what was missing after it.
	Message string
}

func (e *ExtractError) Error() string { return "ffmpeg could not extract: " + e.Message }

// Waiter is the playback gate, as an extraction waits at it.
type Waiter interface {
	// Wait returns once no playback is starting, or with ctx's error.
	Wait(ctx context.Context) error
}

// TextSubtitle reports whether a subtitle codec, as ffprobe names it, is
// text that ffmpeg can write as ASS. Pictures (PGS, VobSub, DVB) are not.
func TextSubtitle(codec string) bool {
	switch codec {
	case "ass", "ssa", "subrip", "webvtt", "mov_text", "text":
		return true
	}
	return false
}

// Extractable is a file whose attachments and text subtitle tracks can be
// extracted, as its probe found them.
type Extractable struct {
	ID          int64
	Path        string
	Fingerprint string
	// Packets is the index of a stream with packets, the video's or else
	// the first audio stream's: the pass over the attachments copies one
	// packet of it to an output that keeps nothing, and stops.
	Packets int
	// Attachments are the file's attachments, by stream index, with
	// their sizes as probed.
	Attachments map[int]int64
	// Texts are the file's text subtitle tracks, by stream index, with
	// their codecs.
	Texts map[int]string
}

// ExtractsConfig is what Extracts are made with.
type ExtractsConfig struct {
	FFmpeg string
	// Dir is the cache's folder, subs/ in the data directory.
	Dir string
	// Cap is the most the cache holds, in bytes. Zero holds without a
	// limit.
	Cap int64
	// Gate is the playback gate: an extraction starts only while no
	// playback is starting. Nil waits for nothing.
	Gate Waiter
	// Fingerprint is the scan's fingerprint of a file, which tells a file
	// replaced since it was scanned.
	Fingerprint func(path string) (string, error)
	// Wait is how long an extraction waits for the gate and for its turn:
	// DefaultExtractWait when zero.
	Wait time.Duration
	Log  *slog.Logger
}

// Extracts copies a file's attachments and its text subtitle tracks out of
// it with ffmpeg, once, into a cache on disk, so that a client can fetch
// them as files (docs/04-api.md, section 7.9; D67). The first request for
// one of a file's attachments makes a pass that copies all of them, which
// reads the file's header and the attachments; the first for one of its
// text subtitle tracks makes a pass that writes each of them as ASS,
// which reads the whole file. A pass is queued work: it waits for the
// playback gate (D72), and at most extractsAtOnce run at once. A file
// that is replaced has a new fingerprint and so a new folder.
type Extracts struct {
	ffmpeg      string
	dir         string
	cap         int64
	gate        Waiter
	fingerprint func(string) (string, error)
	wait        time.Duration
	log         *slog.Logger
	turns       chan struct{}

	base context.Context // ended by Close
	stop context.CancelFunc
	wg   sync.WaitGroup

	mu      sync.Mutex
	running map[string]*extraction // by folder and pass
	ran     int                    // passes that ran ffmpeg, for tests
}

// extraction is a pass under way, which every request for it waits on.
type extraction struct {
	done chan struct{}
	err  error // set before done is closed
}

// The two passes over a file.
const (
	passFonts = "attachments"
	passSubs  = "subtitles"
)

// NewExtracts makes the cache's folder if it is not there, and removes
// what a pass that was cut short left in it.
func NewExtracts(c ExtractsConfig) (*Extracts, error) {
	if err := os.MkdirAll(c.Dir, 0o700); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(c.Dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".part-") {
			_ = os.RemoveAll(filepath.Join(c.Dir, e.Name()))
		}
	}
	if c.Log == nil {
		c.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	base, stop := context.WithCancel(context.Background())
	return &Extracts{ffmpeg: c.FFmpeg, dir: c.Dir, cap: c.Cap, gate: c.Gate, fingerprint: c.Fingerprint,
		wait: cmp.Or(c.Wait, DefaultExtractWait), log: c.Log, turns: make(chan struct{}, extractsAtOnce),
		base: base, stop: stop, running: map[string]*extraction{}}, nil
}

// Close kills the passes under way, and waits for them.
func (e *Extracts) Close() {
	e.stop()
	e.wg.Wait()
}

// Ran is how many passes ran ffmpeg.
func (e *Extracts) Ran() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ran
}

// Attachment is the path of one of a file's attachments, copied out of it
// byte for byte. It waits for the pass that copies them, while ctx lasts.
func (e *Extracts) Attachment(ctx context.Context, f Extractable, idx int) (string, error) {
	if f.Attachments[idx] <= 0 {
		return "", &ExtractError{Message: "the file has no attachment " + strconv.Itoa(idx) + " with bytes in it"}
	}
	return e.get(ctx, f, passFonts, "a"+strconv.Itoa(idx))
}

// Subtitle is the path of one of a file's text subtitle tracks, written as
// ASS. It waits for the pass that writes them, while ctx lasts.
func (e *Extracts) Subtitle(ctx context.Context, f Extractable, idx int) (string, error) {
	if !TextSubtitle(f.Texts[idx]) {
		return "", &ExtractError{Message: "the file has no text subtitle track " + strconv.Itoa(idx)}
	}
	return e.get(ctx, f, passSubs, strconv.Itoa(idx)+".ass")
}

// fingerprints are what a folder's name may hold: the scan's size, a dash
// and hex.
var fingerprints = regexp.MustCompile(`^[0-9]+-[0-9a-f]+$`)

// folder is where a file's extracted files are kept: its id and its
// fingerprint, so that a file replaced has another.
func (e *Extracts) folder(f Extractable) string {
	return filepath.Join(e.dir, strconv.FormatInt(f.ID, 10)+"-"+f.Fingerprint)
}

func (e *Extracts) get(ctx context.Context, f Extractable, pass, name string) (string, error) {
	if !fingerprints.MatchString(f.Fingerprint) {
		return "", ErrChanged
	}
	path := filepath.Join(e.folder(f), name)
	if e.kept(path) {
		return path, nil
	}
	x := e.start(f, pass)
	select {
	case <-x.done:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if x.err != nil {
		return "", x.err
	}
	if !e.kept(path) {
		return "", &ExtractError{Message: name + " was not among what ffmpeg wrote"}
	}
	return path, nil
}

// kept reports whether a file is in the cache, and marks its folder as
// used now, so that the cache's cap removes it last.
func (e *Extracts) kept(path string) bool {
	if _, err := os.Stat(path); err != nil {
		return false
	}
	now := time.Now()
	_ = os.Chtimes(filepath.Dir(path), now, now)
	return true
}

// start joins the pass under way over a file, or starts one. A pass goes
// on when the requests that wait for it go, so that the next finds its
// files.
func (e *Extracts) start(f Extractable, pass string) *extraction {
	key := e.folder(f) + "/" + pass
	e.mu.Lock()
	defer e.mu.Unlock()
	if x := e.running[key]; x != nil {
		return x
	}
	x := &extraction{done: make(chan struct{})}
	e.running[key] = x
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		x.err = e.run(f, pass)
		e.mu.Lock()
		delete(e.running, key)
		e.mu.Unlock()
		close(x.done)
	}()
	return x
}

// run takes a turn, waits for the playback gate, and runs ffmpeg for one
// pass over a file. Both waits together last e.wait at most.
func (e *Extracts) run(f Extractable, pass string) error {
	waiting, cancel := context.WithTimeout(e.base, e.wait)
	defer cancel()
	select {
	case e.turns <- struct{}{}:
	case <-waiting.Done():
		return e.waited()
	}
	defer func() { <-e.turns }()
	if e.gate != nil {
		if err := e.gate.Wait(waiting); err != nil {
			return e.waited()
		}
	}
	// The file is read only now that no playback is starting: the
	// fingerprint reads its first and last 64 KiB.
	if e.fingerprint != nil {
		fp, err := e.fingerprint(f.Path)
		switch {
		case err != nil:
			return ErrGone
		case fp != f.Fingerprint:
			return ErrChanged
		}
	}
	return e.extract(f, pass)
}

// waited is a wait that ended: the server stops, or the wait was too long.
func (e *Extracts) waited() error {
	if e.base.Err() != nil {
		return ErrClosed
	}
	return ErrWaited
}

// extract runs ffmpeg into a folder of its own, then moves what it wrote
// into the file's folder, each file whole.
func (e *Extracts) extract(f Extractable, pass string) error {
	tmp, err := os.MkdirTemp(e.dir, ".part-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	args, names, sizes := extractArgs(f, pass, tmp)
	if len(names) == 0 {
		return nil // nothing to extract: each request answers that it is not there
	}
	limit := fontsTime
	if pass == passSubs {
		limit = subsTime
	}
	ctx, cancel := context.WithTimeout(e.base, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, e.ffmpeg, args...)
	cmd.Env = config.ChildEnv()
	stderr := &tail{}
	cmd.Stderr = stderr
	e.mu.Lock()
	e.ran++
	e.mu.Unlock()
	started := time.Now()
	err = config.RunChild(cmd)
	switch {
	case e.base.Err() != nil:
		return ErrClosed
	case ctx.Err() != nil:
		return &ExtractError{Message: "ffmpeg took more than " + limit.String() + ", and was killed"}
	case err != nil:
		return &ExtractError{Message: firstAndLast(stderr.String(), err)}
	}
	for i, name := range names {
		fi, err := os.Stat(filepath.Join(tmp, name))
		if err != nil {
			return &ExtractError{Message: "ffmpeg wrote no " + name}
		}
		if sizes[i] > 0 && fi.Size() != sizes[i] {
			return &ExtractError{Message: fmt.Sprintf("%s is %d bytes, and the probe found %d", name, fi.Size(), sizes[i])}
		}
	}
	dir := e.folder(f)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	var bytes int64
	for _, name := range names {
		if err := os.Rename(filepath.Join(tmp, name), filepath.Join(dir, name)); err != nil {
			return err
		}
		if fi, err := os.Stat(filepath.Join(dir, name)); err == nil {
			bytes += fi.Size()
		}
	}
	e.log.Info("extracted", "file", f.ID, "what", pass, "files", len(names), "bytes", bytes,
		"ms", time.Since(started).Milliseconds())
	e.prune(dir)
	return nil
}

// The bounds of a conversion of a subtitle file beside a video: what is
// read of it, what is taken from ffmpeg, and how long it has.
const (
	subtitleFileMax = 4 << 20
	convertTime     = 30 * time.Second
)

// Convert reads the subtitle file at path, in ffmpeg's format "srt" or
// "webvtt", and answers it as ASS (docs/04-api.md, section 7.9). It is
// small and read at once, so it is not queued or kept. The format is named,
// so that ffmpeg never guesses one that could open something else. A file
// that is not UTF-8 is read as Windows-1252, which most old files are: a
// guess.
func (e *Extracts) Convert(ctx context.Context, path, format string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, ErrGone
	}
	defer f.Close()
	text, err := io.ReadAll(io.LimitReader(f, subtitleFileMax+1))
	switch {
	case err != nil:
		return nil, ErrGone
	case len(text) > subtitleFileMax:
		return nil, &ExtractError{Message: "the file is larger than a subtitle file should be"}
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin"}
	utf16 := len(text) >= 2 && (text[0] == 0xff && text[1] == 0xfe || text[0] == 0xfe && text[1] == 0xff)
	if !utf16 && !utf8.Valid(text) {
		args = append(args, "-sub_charenc", "CP1252")
	}
	args = append(args, "-f", format, "-i", path, "-map", "0:s:0", "-c:s", "ass", "-f", "ass", "pipe:1")
	ctx, cancel := context.WithTimeout(ctx, convertTime)
	defer cancel()
	cmd := exec.CommandContext(ctx, e.ffmpeg, args...)
	cmd.Env = config.ChildEnv()
	stderr := &tail{}
	cmd.Stderr = stderr
	out := &capped{max: subtitleFileMax}
	cmd.Stdout = out
	switch err := config.RunChild(cmd); {
	case out.over:
		return nil, &ExtractError{Message: "the track is larger than a subtitle track should be"}
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil:
		return nil, &ExtractError{Message: firstAndLast(stderr.String(), err)}
	}
	return out.b, nil
}

// capped keeps what is written to it, up to max bytes, and fails past them.
type capped struct {
	b    []byte
	max  int
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	if len(c.b)+len(p) > c.max {
		c.over = true
		return 0, errors.New("too much")
	}
	c.b = append(c.b, p...)
	return len(p), nil
}

// extractArgs is ffmpeg's arguments for a pass, with the names of the
// files it writes into tmp, and the size each must have, 0 where it is not
// known. An attachment that the probe found empty is left out.
func extractArgs(f Extractable, pass, tmp string) (args, names []string, sizes []int64) {
	args = []string{"-hide_banner", "-loglevel", "error", "-nostdin"}
	if pass == passFonts {
		// The attachments are read with the file's header. The output is
		// what makes ffmpeg exit with 0: one packet of one stream, kept
		// nowhere. ffmpeg 8 reads the whole file to its end when the
		// attachments themselves are mapped, and 6.1 does not.
		for _, idx := range sortedKeys(f.Attachments) {
			if f.Attachments[idx] <= 0 {
				continue
			}
			name := "a" + strconv.Itoa(idx)
			args = append(args, "-dump_attachment:"+strconv.Itoa(idx), filepath.Join(tmp, name))
			names, sizes = append(names, name), append(sizes, f.Attachments[idx])
		}
		args = append(args, "-i", f.Path, "-map", "0:"+strconv.Itoa(f.Packets), "-c", "copy", "-frames", "1", "-f", "null", "-")
		return args, names, sizes
	}
	// Each text track to an ASS file of its own, in one read of the file,
	// its times the file's own less its start time, as a transcode's stream
	// has them (docs/05-playback.md, section 4.1).
	args = append(args, "-copyts", "-start_at_zero", "-i", f.Path)
	for _, idx := range sortedKeys(f.Texts) {
		codec := f.Texts[idx]
		if !TextSubtitle(codec) {
			continue
		}
		name := strconv.Itoa(idx) + ".ass"
		args = append(args, "-map", "0:"+strconv.Itoa(idx))
		if codec == "ass" {
			args = append(args, "-c", "copy")
		} else {
			args = append(args, "-c", "ass")
		}
		args = append(args, "-f", "ass", filepath.Join(tmp, name))
		names, sizes = append(names, name), append(sizes, 0)
	}
	return args, names, sizes
}

func sortedKeys[V any](m map[int]V) []int {
	keys := make([]int, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// firstAndLast is ffmpeg's first and last lines of error, without
// addresses, or how it ended.
func firstAndLast(said string, err error) string {
	var lines []string
	for _, line := range strings.Split(said, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, pointer.ReplaceAllString(line, "]"))
		}
	}
	switch {
	case len(lines) == 0:
		return err.Error()
	case len(lines) == 1:
		return lines[0]
	}
	return lines[0] + " … " + lines[len(lines)-1]
}

// prune removes the folders used longest ago while the cache is over its
// cap, never the one just written.
func (e *Extracts) prune(keep string) {
	if e.cap <= 0 {
		return
	}
	entries, err := os.ReadDir(e.dir)
	if err != nil {
		return
	}
	type folder struct {
		path  string
		used  time.Time
		bytes int64
	}
	var folders []folder
	var total int64
	for _, d := range entries {
		if !d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			continue
		}
		path := filepath.Join(e.dir, d.Name())
		fi, err := d.Info()
		if err != nil {
			continue
		}
		fl := folder{path: path, used: fi.ModTime()}
		files, _ := os.ReadDir(path)
		for _, file := range files {
			if info, err := file.Info(); err == nil {
				fl.bytes += info.Size()
			}
		}
		total += fl.bytes
		folders = append(folders, fl)
	}
	slices.SortFunc(folders, func(a, b folder) int { return a.used.Compare(b.used) })
	for _, fl := range folders {
		if total <= e.cap {
			return
		}
		if fl.path == keep {
			continue
		}
		if err := os.RemoveAll(fl.path); err == nil {
			total -= fl.bytes
			e.log.Debug("extracted files removed for the cache's cap", "folder", filepath.Base(fl.path), "bytes", fl.bytes)
		}
	}
}
