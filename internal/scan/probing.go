// SPDX-License-Identifier: GPL-3.0-or-later

package scan

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/probe"
	"github.com/gureetk/runnel/internal/tasks"
)

// ProbeWorkers is how many files are probed at once: as many as the
// prober has children (docs/02-architecture.md, section 5).
const ProbeWorkers = 2

// noFFprobeWait is how long probing waits after ffprobe could not be run,
// before it tries again.
const noFFprobeWait = time.Minute

// Probes is the background queue's probe work: one task probes one file
// and stores what ffprobe read, with the file's fingerprint
// (docs/06-library-and-metadata.md, sections 3 and 9). It logs each pass
// over the queued probes: its start, its progress every 30 seconds, and
// its end.
type Probes struct {
	db     *db.DB
	prober *probe.Prober
	log    *slog.Logger
	now    func() time.Time

	mu         sync.Mutex
	start      time.Time
	started    bool // the pass's first line is logged
	lastLog    time.Time
	probed     atomic.Int64
	unreadable atomic.Int64
	noFFprobe  atomic.Bool // logged; cleared by the next probe that runs

	// inflight holds the files being probed, each with a channel closed
	// when its probe ends. A scan queues again the probe of a file that
	// is being probed, as the scan at start does after the probe's
	// version is raised; the second run waits for the first, and then
	// finds nothing to do unless the file changed.
	inflightMu sync.Mutex
	inflight   map[int64]chan struct{}

	// Probed, when set, is told of each file whose probe was saved: a home
	// video's frame waits for its file's duration.
	Probed func(ctx context.Context, fileID int64)
}

// NewProbes makes the probe work, run by prober.
func NewProbes(d *db.DB, prober *probe.Prober, log *slog.Logger) *Probes {
	return &Probes{db: d, prober: prober, log: log, now: time.Now}
}

// Kind is the queue's kind for probes.
func (p *Probes) Kind() tasks.Kind {
	return tasks.Kind{Name: "probe", Limit: ProbeWorkers, Run: p.run, Begin: p.begin, End: p.end}
}

func (p *Probes) begin() {
	p.mu.Lock()
	p.start, p.started = p.now(), false
	p.mu.Unlock()
	p.probed.Store(0)
	p.unreadable.Store(0)
}

// logStart logs a pass's first line once it has read a file, so that a
// pass that only waited for ffprobe logs nothing.
func (p *Probes) logStart(ctx context.Context) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	if !p.started {
		p.started, p.lastLog = true, now
		// This run's task still counts as running.
		left, _ := p.db.CountTasks(ctx, "probe", "queued", "running")
		p.log.Info("probing", "files", left)
		return
	}
	if now.Sub(p.lastLog) >= 30*time.Second {
		p.lastLog = now
		left, _ := p.db.CountTasks(ctx, "probe", "queued", "running")
		p.log.Info("probing", "done", p.probed.Load()+p.unreadable.Load(), "left", left)
	}
}

func (p *Probes) end() {
	p.mu.Lock()
	started, start := p.started, p.start
	p.mu.Unlock()
	if !started {
		return
	}
	p.log.Info("probing done", "probed", p.probed.Load(), "unreadable", p.unreadable.Load(),
		"ms", p.now().Sub(start).Milliseconds())
	// A pass allocates as it goes; give what it freed back before idling.
	db.FreeMemory()
}

// run probes the file a task names. A file that went, changed or was
// probed since the task was queued leaves nothing to do: the next scan
// sees a change and queues it again.
func (p *Probes) run(ctx context.Context, t db.Task) error {
	fileID := db.FileOfKey(t.Key)
	if err := p.claim(ctx, fileID); err != nil {
		return err
	}
	defer p.release(fileID)
	target, err := p.db.ProbeTargetOf(ctx, fileID, probe.Version)
	if errors.Is(err, db.ErrNotFound) {
		return nil
	}
	if errors.Is(err, db.ErrOutsideRoot) {
		// Reached through a link the rule refuses: not read. The next scan
		// takes the file out of the library.
		p.log.Warn("probe: the file is not read", "file", fileID, "err", err)
		return nil
	}
	if err != nil {
		return err
	}
	fi, err := os.Stat(target.Path)
	if err != nil || fi.Size() != target.Size || fi.ModTime().UnixNano() != target.MtimeNS {
		return nil
	}
	// A file that the server cannot read now, as for want of a permission
	// or on a share that dropped, says nothing about the file: the task
	// fails, and the queue tries it again.
	if err := readable(target.Path); err != nil {
		return fmt.Errorf("probe %s: %w", target.Path, err)
	}
	res, err := p.prober.Probe(ctx, target.Path)
	var u *probe.UnreadableError
	if errors.As(err, &u) {
		if rerr := readable(target.Path); rerr != nil {
			return fmt.Errorf("probe %s: %w", target.Path, rerr)
		}
		if passing(u.Msg) {
			return fmt.Errorf("probe %s: %s", target.Path, u.Msg)
		}
	}
	switch {
	case errors.Is(err, probe.ErrNoFFprobe):
		if !p.noFFprobe.Swap(true) {
			p.log.Error("ffprobe cannot be run; set RUNNEL_FFPROBE to its path. Probing waits and tries again.", "err", err)
		}
		return &tasks.Pause{Err: err, For: noFFprobeWait}
	case errors.As(err, &u):
		p.noFFprobe.Store(false)
		fp, _ := Fingerprint(target.Path)
		if _, err := p.db.SaveProbeError(ctx, target, u.Msg, fp, probe.Version, p.now().UnixMilli()); err != nil {
			return err
		}
		p.logStart(ctx)
		p.unreadable.Add(1)
		p.log.Warn("probe: ffprobe cannot read the file", "file", target.FileID, "path", target.Path, "reason", u.Msg)
		return nil
	case err != nil:
		// Stopped by its timeout, or by the server stopping: the queue
		// tries it again later, or at the next start.
		return fmt.Errorf("probe %s: %w", target.Path, err)
	}
	p.noFFprobe.Store(false)
	fp, err := Fingerprint(target.Path)
	if err != nil {
		fp = ""
	}
	saved, err := p.db.SaveProbe(ctx, target, res, fp, probe.Version, p.now().UnixMilli())
	if err != nil {
		return err
	}
	if saved && p.Probed != nil {
		p.Probed(ctx, target.FileID)
	}
	p.logStart(ctx)
	p.probed.Add(1)
	return nil
}

// readable reports why the server cannot read a file now: it opens it and
// reads its first byte.
func readable(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Read(make([]byte, 1)); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

// passing reports whether what ffprobe said is the system's reason and not
// the file's, which the next try may not meet: the words the C library has
// for a disk, a share or a permission that fails.
func passing(msg string) bool {
	for _, reason := range []string{"Permission denied", "Operation not permitted", "Input/output error", "Stale file handle",
		"Transport endpoint is not connected", "Host is down", "Connection timed out", "No such device",
		"Resource temporarily unavailable"} {
		if strings.Contains(msg, reason) {
			return true
		}
	}
	return false
}

// claim marks a file as being probed, after any other run of its probe
// has ended. It returns the context's error if that ends first.
func (p *Probes) claim(ctx context.Context, fileID int64) error {
	for {
		p.inflightMu.Lock()
		ch, busy := p.inflight[fileID]
		if !busy {
			if p.inflight == nil {
				p.inflight = map[int64]chan struct{}{}
			}
			p.inflight[fileID] = make(chan struct{})
			p.inflightMu.Unlock()
			return nil
		}
		p.inflightMu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// release ends a file's probe, and lets a run that waits for it go on.
func (p *Probes) release(fileID int64) {
	p.inflightMu.Lock()
	close(p.inflight[fileID])
	delete(p.inflight, fileID)
	p.inflightMu.Unlock()
}
