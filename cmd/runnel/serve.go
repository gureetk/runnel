// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/gureetk/runnel/internal/api"
	"github.com/gureetk/runnel/internal/auth"
	"github.com/gureetk/runnel/internal/config"
	"github.com/gureetk/runnel/internal/contain"
	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/discover"
	"github.com/gureetk/runnel/internal/library"
	"github.com/gureetk/runnel/internal/logtail"
	"github.com/gureetk/runnel/internal/meta"
	"github.com/gureetk/runnel/internal/meta/jellyfin"
	"github.com/gureetk/runnel/internal/meta/tmdb"
	"github.com/gureetk/runnel/internal/play"
	"github.com/gureetk/runnel/internal/probe"
	"github.com/gureetk/runnel/internal/scan"
	"github.com/gureetk/runnel/internal/tasks"
	"github.com/gureetk/runnel/internal/update"
	"github.com/gureetk/runnel/internal/web"
)

// shutdownHTTP is how long open requests get to finish after SIGTERM. What
// is still open then, such as a player's stream, is cut, so that the whole
// shutdown takes under 5 seconds (docs/02-architecture.md, section 5).
const shutdownHTTP = 3 * time.Second

func serve(args []string, stderr io.Writer) int {
	if len(args) > 0 {
		fmt.Fprintln(stderr, "runnel serve takes no arguments: its settings are RUNNEL_ environment variables")
		return 2
	}
	cfg, err := config.FromEnv(os.Getenv)
	if err != nil {
		fmt.Fprintf(stderr, "runnel: %v\n", err)
		return 1
	}
	// What goes to standard error is also kept, its last lines, for an
	// admin to read in the web interface.
	last := &logtail.Ring{}
	log := slog.New(last.Handler(stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	if err := runServer(ctx, cfg, log, last); err != nil {
		log.Error("stopped", "err", err)
		return 1
	}
	return 0
}

// runServer runs the server until ctx ends, then shuts it down in order:
// stop taking requests, cut what is still open, close the database once
// its writer is done.
func runServer(ctx context.Context, cfg config.Config, log *slog.Logger, last *logtail.Ring) error {
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return fmt.Errorf("data directory: %w", err)
	}
	// One server to a data directory: a second one stops here, before it
	// has opened the database or made a token.
	unlock, err := lockDataDir(cfg.DataDir, log)
	if err != nil {
		return err
	}
	defer unlock()
	// The address is taken before anything is changed: a start that cannot
	// listen, with the port in use or an address that is not the machine's,
	// stops here and leaves the data directory as it found it, with the
	// admin token and the change feed's epoch of the run before. A
	// connection made while the rest starts waits to be accepted.
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	defer ln.Close()
	database, err := db.Open(ctx, filepath.Join(cfg.DataDir, "runnel.db"))
	if err != nil {
		return err
	}
	defer database.Close()
	// The rule for links in a library, before anything reads a file of one
	// (D78). The data directory is never read through a library.
	database.Links = contain.New(cfg.FollowLinks, cfg.DataDir)
	if cfg.FollowLinks {
		log.Info("links that lead out of a library folder are followed", "setting", "RUNNEL_FOLLOW_LINKS")
	}
	if len(cfg.TrustedProxies) > 0 {
		log.Info("a client's address is taken from X-Forwarded-For on requests from these proxies", "proxies", cfg.TrustedProxies, "setting", "RUNNEL_TRUSTED_PROXIES")
	}
	if database.Backup != "" {
		log.Info("database copied before its migrations", "copy", database.Backup, "schema", db.SchemaVersion())
	}
	for _, l := range database.Loose {
		log.Warn("a file of the database could be read by others, and could not be made private", "file", l)
	}
	// The files that hold secrets are private whatever the directory's mode.
	// A directory that others can enter is the one an operator made by hand,
	// or a bind mount: it is left as it is, and said.
	if fi, err := os.Stat(cfg.DataDir); err == nil && fi.Mode().Perm()&0o077 != 0 {
		log.Warn("the data directory can be entered by others; its files with secrets are private, but it is best readable by its own user only",
			"dir", cfg.DataDir, "mode", fmt.Sprintf("%04o", fi.Mode().Perm()))
	}

	// The change feed's epoch, before anything can take a sequence value:
	// a new one at every start, which carries on from the epoch before
	// when the database says that the run before closed it and it is
	// where that left it, and from none otherwise (D60, D73).
	// database.Close records this run's clean stop.
	epoch, err := database.StartEpoch(ctx)
	if err != nil {
		return err
	}
	logEpoch(log, epoch)

	started := time.Now()
	instanceID, err := database.InstanceID(ctx)
	if err != nil {
		return err
	}
	name := cfg.Name
	if name == "" {
		if name, err = os.Hostname(); err != nil || name == "" {
			name = "runnel"
		}
	}
	// A new local admin token at every start, for the subcommands.
	adminHash, err := auth.WriteAdminToken(cfg.DataDir)
	if err != nil {
		return err
	}
	// The key that signs media tokens is kept from start to start, so that
	// a media token outlives a restart (D62).
	mediaKey, err := auth.LoadMediaKey(cfg.DataDir)
	if err != nil {
		return err
	}
	// Without a person, the first run needs the setup code (D35): the one
	// an earlier start made, or a new one.
	setupCode, err := database.SetupCode(ctx, auth.NewSetupCode)
	if err != nil {
		return err
	}
	if setupCode != "" {
		log.Warn("no person exists yet: open the server's address and enter the setup code, or run runnel user add",
			"setup_code", auth.ShowSetupCode(setupCode))
	}

	// The background queue, paused while a playback starts, and the probes
	// it runs. Without ffprobe the server still indexes, and probes
	// nothing: the probes wait in the queue.
	gate := tasks.NewGate()
	queue := tasks.New(database, gate, log)
	ffprobe := cfg.FFprobe
	var probes *scan.Probes
	if ffprobe == "" {
		ffprobe, _ = exec.LookPath("ffprobe")
	}
	if ffprobe == "" {
		log.Warn("ffprobe is not on PATH: nothing will be probed; set RUNNEL_FFPROBE to its path")
	} else {
		probes = scan.NewProbes(database, probe.New(ffprobe, scan.ProbeWorkers), log)
		queue.Register(probes.Kind())
	}
	// Images are scaled by an ffmpeg child, and need ffprobe for their
	// size.
	ffmpeg := cfg.FFmpeg
	if ffmpeg == "" {
		ffmpeg, _ = exec.LookPath("ffmpeg")
	}
	if ffmpeg == "" {
		log.Warn("ffmpeg is not on PATH: images in library folders are not shown; set RUNNEL_FFMPEG to its path")
	}
	artwork := meta.NewArtwork(database, cfg.DataDir, ffmpeg, ffprobe, log)
	// Images kept from before their keys had a secret are given new ones,
	// before anything serves them or makes more (D83).
	if err := artwork.Rekey(ctx); err != nil {
		return err
	}
	artwork.Queued = queue.Wake
	queue.Register(artwork.Kind())
	if probes != nil {
		// A home video's frame is queued once its file is probed.
		probes.Probed = artwork.Probed
	}
	// The Jellyfin import is a task of its own, which waits at the gate
	// between pages too.
	importer := jellyfin.NewImporter(database, cfg.DataDir, gate, log)
	importer.Queued = queue.Wake
	queue.Register(importer.Kind())
	if err := importer.Recover(ctx); err != nil {
		log.Error("cannot end the Jellyfin import that the last stop cut short", "err", err)
	}

	// The metadata provider's client, with the environment's key or the
	// one an admin set (docs/06-library-and-metadata.md, section 6.4), and
	// the fetches of metadata it makes, queued after each build, after an
	// import that wrote ids, each night, and when a new key is set
	// (section 6.3 there).
	keys := tmdb.Stored(database, cfg.TMDBKey)
	metadata := tmdb.New(database, keys, version, log)
	// A development build may talk to a stand-in for TMDB, named when it
	// was linked (docs/02-architecture.md, section 12).
	var standin standIn
	if providerStandIn != "" {
		if standin, err = parseStandIn(providerStandIn); err != nil {
			return fmt.Errorf("this build's stand-in for TMDB: %w", err)
		}
		metadata.SetBase(standin.api)
		artwork.SetImageBase(standin.images)
		log.Warn("this is a development build: it talks to a stand-in for TMDB, not to TMDB", "address", standin.origin)
	}
	fetcher := meta.NewFetcher(database, metadata, keys, log)
	fetcher.Queued = queue.Wake
	fetcher.Resume = func() { queue.Resume("fetch"); queue.Resume("match") }
	queue.Register(fetcher.Kind())
	// What has no match is searched for by its title and year, whenever
	// fetches are queued, and what a search matches is fetched (section
	// 6.2 there).
	matcher := meta.NewMatcher(database, metadata, keys, log)
	matcher.Queued = queue.Wake
	matcher.Matched = fetcher.Fetch
	queue.Register(matcher.Kind())
	fetcher.Match = matcher
	// The language of titles and details, and the country of age ratings
	// (section 6.3 there; D120). Where it changed, everything fetched is
	// due again.
	fetcher.Locale = tmdb.Locale(cfg.Language)
	matcher.Locale = fetcher.Locale
	// The titles kept as they are sorted and searched, by a release that
	// folded them otherwise or not at all, are folded before anything
	// reads or builds them, once (D119).
	folding := time.Now()
	folded, err := database.FoldTitles(ctx, fetcher.AliasesKept, fetcher.Stale())
	if err != nil {
		return err
	}
	if folded.Resorted > 0 {
		log.Info("titles are sorted and searched without accents now", "items", folded.Items, "resorted", folded.Resorted, "took", time.Since(folding).Round(time.Millisecond))
	}
	if err := fetcher.SetLanguage(ctx); err != nil {
		return err
	}
	// A running count whose seasons' counts changed is built again, which
	// maps it to the provider's seasons (section 6.5 there).
	fetcher.Remap = func(ctx context.Context, libraryID, seriesID int64) error {
		scope, err := database.ScopeOfItem(ctx, seriesID)
		if err != nil {
			return err
		}
		start := time.Now()
		res, err := library.BuildIn(ctx, database, libraryID, scope, time.Now().UnixMilli())
		if err == nil {
			logBuild(log, libraryID, scope, nil, res, time.Since(start))
		}
		return err
	}
	// What is fetched asks for its images; an item whose local image went
	// is fetched again from the cache, so that the provider's takes its
	// place (section 8 there).
	fetcher.Images = artwork
	artwork.Lost = fetcher.Again
	// The anime profile's two files, downloaded only once an admin agrees
	// (D54), each night when due. When they change, the anime libraries
	// are matched by them again, and their running counts mapped anew
	// (section 6.5 there).
	anime := meta.NewAnime(database, log)
	anime.Queued = queue.Wake
	anime.Changed = meta.AnimeChanged(database, matcher, fetcher.Remap)
	queue.Register(anime.Kind())
	// People's photos are fetched when a client first asks for one, and
	// never by matching (section 8 there; D33).
	photos := meta.NewPhotos(artwork, keys, log)
	photos.Gate = gate
	importer.Matched = func(ctx context.Context) {
		if _, err := fetcher.Queue(ctx, 0, false); err != nil && ctx.Err() == nil {
			log.Error("cannot queue fetches after the import", "err", err)
		}
	}

	scanner := scan.New(database, log)
	scanner.Queued = queue.Wake
	scanner.Images = artwork.Sync
	// The watcher follows each root the scanner has checked, and asks it
	// to scan what changed.
	watcher := scan.NewWatcher(scanner, log)
	scanner.Checked = watcher.Watch
	scanner.Forgotten = watcher.Forget
	// A build never deletes an item: what no file makes any more is marked
	// gone, and kept for 30 days. One that would make many items go at
	// once writes nothing below the top folders where they would go, and
	// is held there on its library, until an admin lets the build after a
	// scan through. The rest of what it read is built (D59; section 5
	// there).
	scanner.Built = func(ctx context.Context, libraryID int64, scope db.Scope, allow db.Allowed) error {
		start := time.Now()
		res, err := library.BuildWith(ctx, database, libraryID, db.BuildOptions{Scope: scope, Allow: allow}, time.Now().UnixMilli())
		if err != nil {
			return err
		}
		logBuild(log, libraryID, scope, allow, res, time.Since(start))
		if res.Settled > 0 {
			queue.Wake()
		}
		if err := fetcher.Built(ctx, libraryID); err != nil && ctx.Err() == nil {
			log.Error("cannot sync collections or queue fetches after a build", "library", libraryID, "err", err)
		}
		return nil
	}
	// At start and each night, first the database is copied, so that the
	// copy holds what the rest of this is about to delete (D65). Then the
	// delete markers older than 90 days go, with what only they could tell
	// (docs/03-data-model.md, section 5), and so do the provider's answers
	// and what was read from them onto items, when not fetched again for
	// 180 days (section 4 there; D53), and last the files of images that
	// nothing names any more. The walk that follows titles those items from
	// their names again.
	scanner.Nightly = func(ctx context.Context) {
		nightlyCopy(ctx, database, gate, cfg.NightlyBackup, log)
		if p, err := database.Prune(ctx, time.Now().UnixMilli()); err != nil {
			log.Error("pruning failed", "err", err)
		} else if p.Tombstones+p.Listings+p.Prefs > 0 {
			log.Info("pruned", "tombstones", p.Tombstones, "listings", p.Listings, "prefs", p.Prefs, "floor", p.Floor)
		}
		if n, err := database.PruneCache(ctx, time.Now().Add(-tmdb.Kept).UnixMilli()); err != nil && ctx.Err() == nil {
			log.Error("cannot prune the provider cache", "err", err)
		} else if n > 0 {
			log.Info("pruned the provider cache", "answers", n)
		}
		if n, err := database.DropStale(ctx, time.Now().Add(-tmdb.Kept).UnixMilli()); err != nil && ctx.Err() == nil {
			log.Error("cannot drop metadata not refreshed for 180 days", "err", err)
		} else if n > 0 {
			log.Info("dropped metadata not refreshed for 180 days", "items", n)
		}
		if n, err := photos.Drop(ctx, time.Now().Add(-tmdb.Kept)); err != nil && ctx.Err() == nil {
			log.Error("cannot drop people's photos fetched 180 days ago", "err", err)
		} else if n > 0 {
			log.Info("dropped people's photos fetched 180 days ago", "people", n)
		}
		if n, err := database.DropUncredited(ctx); err != nil && ctx.Err() == nil {
			log.Error("cannot drop people without credits", "err", err)
		} else if n > 0 {
			log.Info("dropped people without credits", "people", n)
		}
		// After what may leave a file that nothing names.
		if n, err := artwork.Sweep(ctx); err != nil && ctx.Err() == nil {
			log.Error("cannot delete unused image files", "err", err)
		} else if n > 0 {
			log.Info("deleted unused image files", "files", n)
		}
		if _, err := anime.Queue(ctx); err != nil && ctx.Err() == nil {
			log.Error("cannot queue the anime files' download", "err", err)
		}
		if n, err := fetcher.Queue(ctx, 0, true); err != nil && ctx.Err() == nil {
			log.Error("cannot queue the nightly fetches", "err", err)
		} else if n > 0 {
			log.Info("fetches queued", "items", n)
		}
	}
	// After that walk, the items that have been gone for 30 days are
	// removed for good, with their watch state (D59). Not before it: a
	// server that was stopped for a while first reads what was put right
	// meanwhile, and takes those items back.
	scanner.Walked = func(ctx context.Context) { sweepGone(ctx, database, time.Now(), log) }
	background, stopBackground := context.WithCancel(context.Background())
	defer stopBackground()
	scanning := make(chan struct{})
	go func() {
		defer close(scanning)
		scanner.Run(background)
	}()
	queueing := make(chan struct{})
	go func() {
		defer close(queueing)
		if err := queue.Run(background); err != nil {
			log.Error("background work stopped", "err", err)
		}
	}()
	watching := make(chan struct{})
	go func() {
		defer close(watching)
		watcher.Run(background)
	}()

	// What the server can encode, checked before it listens, so that the
	// first GET /server already says (docs/05-playback.md, section 8).
	encoders := play.NewEncoders(encoderCheck(cfg, ffmpeg))
	checkStart := time.Now()
	checked, _ := encoders.Check(ctx)
	logEncoders(log, cfg, checked, time.Since(checkStart))
	transcoder := play.NewTranscoder(play.TranscoderConfig{FFmpeg: ffmpeg, Slots: cfg.TranscodeSlots,
		MaxRSS: int64(cfg.FFmpegMaxRSSMB) << 20, Log: log}, encoders)
	// A check on request waits for no transcode: it would take the GPU.
	encoders.Busy = func() bool { return transcoder.Running() > 0 }
	// A file's fonts and text subtitle tracks, copied out of it once when
	// a client first asks, beside the sidecars and in the same cap
	// (docs/02-architecture.md, section 7; D67). It waits at the gate.
	extracts, err := play.NewExtracts(play.ExtractsConfig{FFmpeg: ffmpeg, Dir: filepath.Join(cfg.DataDir, "subs"),
		Cap: int64(cfg.SidecarCacheMB) << 20, Gate: gate, Fingerprint: scan.Fingerprint, Log: log})
	if err != nil {
		return err
	}

	// The web interface, as this binary carries it (docs/02-architecture.md,
	// section 12).
	pages, err := web.New(web.Files())
	if err != nil {
		return err
	}
	if !pages.Built() {
		log.Warn("this build has no web interface: its address shows how to build it")
	}
	if standin.origin != "" {
		pages.SetImageOrigin(standin.origin)
	}

	// The check for a newer release (D47): five minutes after the start,
	// then once a day, unless the environment turns it off.
	var updates api.Updates
	// checking ends when the update check has stopped. Nil, which is never
	// ready to receive from, when there is none: shutdown waits only for
	// a check that was started.
	var checking chan struct{}
	if cfg.UpdateCheck {
		base, first := update.GitHub, updateFirst
		if releasesStandIn != "" {
			si, err := parseStandIn(releasesStandIn)
			if err != nil {
				return fmt.Errorf("this build's stand-in for GitHub: %w", err)
			}
			// A development build asks its stand-in soon, so that a check
			// of the pages need not wait five minutes.
			base, first = si.origin, min(first, 2*time.Second)
			log.Warn("this is a development build: it asks a stand-in for GitHub for releases, not GitHub", "address", base)
		}
		checker := update.New(base, version, log)
		updates = checker
		checking = make(chan struct{})
		go func() {
			defer close(checking)
			checker.Run(background, first)
		}()
	}

	// The announcement on the local network, which needs the server's name
	// and so is made once the API can say it (P6).
	var announcer *discover.Announcer
	server := api.New(database, log, api.Config{
		Info:           api.Info{Name: name, NameFromEnv: cfg.Name != "", Version: version, InstanceID: instanceID, Epoch: epoch.ID, CarriesOn: epoch.CarriesOn()},
		AdminTokenHash: adminHash,
		MediaKey:       mediaKey,
		Scans:          scanner,
		Gate:           gate,
		Images:         artwork,
		Photos:         photos,
		Work:           queue,
		Imports:        importer,
		Encoders:       encoders,
		Slots:          cfg.TranscodeSlots,
		AutoSlots:      cfg.TranscodeSlots == 0,
		Transcodes:     transcoder,
		Extracts:       extracts,
		Metadata:       metadata,
		TMDBKey:        cfg.TMDBKey,
		Language:       cfg.Language,
		Fetches:        fetcher,
		Matches:        matcher,
		Anime:          anime,
		LogLines:       last.Lines,
		StartedAt:      started,
		Web:            pages,
		ProviderImages: standin.images,
		Updates:        updates,
		Install:        cfg.Install,
		Named: func(name string) {
			if announcer != nil {
				announcer.Rename(name)
			}
		},
		Proxies: cfg.TrustedProxies,
	})
	// A playback that sends no report for five minutes is closed as if it
	// had stopped (D64).
	closing := make(chan struct{})
	go func() {
		defer close(closing)
		server.CloseSilent(background)
	}()
	srv := &http.Server{
		Handler: server.Handler(),
		// A transcode that ends before the file's end resets its
		// connection (docs/04-api.md, section 7.3).
		ConnContext:       api.ConnContext,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       2 * time.Minute,
		// No WriteTimeout: a player keeps a file's stream open for as long
		// as it plays. JSON routes set their own deadline.
		ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	log.Info("listening", "addr", ln.Addr().String(), "version", version,
		"data", cfg.DataDir, "schema", db.SchemaVersion())

	// announcing ends when the local network has been told that the server
	// goes, which is done as soon as it is asked to stop. Nil when it is not
	// announced.
	var announcing chan struct{}
	announce, stopAnnouncing := context.WithCancel(ctx)
	defer stopAnnouncing()
	if cfg.Discovery {
		if set, err := server.Name(ctx); err == nil {
			name = set
		} else if ctx.Err() == nil {
			log.Error("cannot read the server's name: it is announced by the machine's", "err", err)
		}
		announcer = discover.New(discover.Config{Name: name, Version: version, ID: instanceID,
			Listen: ln.Addr().(*net.TCPAddr).AddrPort(), Log: log})
		announcing = make(chan struct{})
		go func() {
			defer close(announcing)
			announcer.Run(announce)
		}()
	}

	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}

	log.Info("stopping")
	start := time.Now()
	// Every ffmpeg child goes first, which ends the streams it fed, and
	// their connections are reset.
	transcoder.Close()
	server.EndStreams()
	extracts.Close()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownHTTP)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		srv.Close()
	}
	if err := <-served; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	log.Debug("requests stopped", "ms", time.Since(start).Milliseconds())
	// Stop the scanner and the queue: ffprobe children are killed, and a
	// write in progress ends before the database closes.
	stopBackground()
	<-scanning
	<-queueing
	<-watching
	if checking != nil {
		<-checking
	}
	<-closing
	if announcing != nil {
		<-announcing
	}
	// The rows of the playback log that waited for the scan's writes.
	server.FinishFailures()
	log.Debug("background work stopped", "ms", time.Since(start).Milliseconds())
	if err := database.Close(); err != nil {
		return err
	}
	log.Info("stopped", "ms", time.Since(start).Milliseconds())
	return nil
}

// logEpoch says which epoch this start made for the change feed, and
// whether it carries on from the one before. One that does not costs each
// app one full copy of the library, so it is a warning: it is how an admin
// learns of a stop that was not clean, or of a database that is not as the
// server left it.
func logEpoch(log *slog.Logger, e db.Epoch) {
	const again = "the change feed starts again, and every app fetches its copy of the library again: "
	switch e.Why {
	case db.EpochCarriesOn:
		log.Info("the change feed carries on", "epoch", e.ID, "from", e.Before[len(e.Before)-1].Epoch, "seq", e.Seq)
	case db.EpochFirst:
		log.Info("the change feed has its first epoch", "epoch", e.ID)
	case db.EpochNotStopped:
		log.Warn(again+"the database holds no record of a clean stop. The server was killed or lost power, and its last changes may be lost, "+
			"or a copy of the database made while it ran was put back", "epoch", e.ID, "seq", e.Seq)
	case db.EpochSequence:
		log.Warn(again+"the database is not where the last clean stop left it: something else has written to it", "epoch", e.ID, "seq", e.Seq, "stopped_at", e.StoppedAt)
	}
}

// nightlyCopy copies the database into backup/ as each night's work begins,
// before the walk and before the cleanup deletes anything, unless the
// setting says not to (RUNNEL_NIGHTLY_BACKUP; D65). It waits at the playback
// gate as background work does, since reading and writing the whole file is
// work a starting playback should not compete with. At the server's start it
// copies only when the newest nightly copy is older than a day, so that
// restarts do not push the week's copies out.
func nightlyCopy(ctx context.Context, database *db.DB, gate interface{ Wait(context.Context) error }, enabled bool, log *slog.Logger) {
	if !enabled {
		return
	}
	if err := gate.Wait(ctx); err != nil {
		return
	}
	c, made, err := database.NightlyBackup(ctx, time.Now())
	switch {
	case err != nil:
		if ctx.Err() == nil {
			log.Error("cannot copy the database for the night", "err", err)
		}
	case made:
		log.Info("database copied for the night", "copy", c.Path, "bytes", c.Size, "schema", c.Schema)
	}
}

// encoderCheck is the check of what this server can encode, with the
// settings of docs/02-architecture.md, section 6.
func encoderCheck(cfg config.Config, ffmpeg string) play.Check {
	return play.Check{FFmpeg: ffmpeg, HWAccel: cfg.HWAccel, Device: cfg.VAAPIDevice}
}

// logEncoders says what the check found. A GPU that was asked for and does
// not work is a warning; one that is simply not there is not.
func logEncoders(log *slog.Logger, cfg config.Config, res play.Result, took time.Duration) {
	// Transcodes at once: a number set, or auto, as many as the machine
	// keeps up with (D76).
	slots := "auto"
	if cfg.TranscodeSlots > 0 {
		slots = strconv.Itoa(cfg.TranscodeSlots)
	}
	attrs := []any{"hw", res.HW(), "ms", took.Milliseconds()}
	for _, r := range res.Rows {
		if r.Works {
			attrs = append(attrs, play.RowName(r), "works")
		} else {
			attrs = append(attrs, play.RowName(r), r.Error)
		}
	}
	log.Info("encoders checked", append(attrs, "slots", slots)...)
	video, _ := res.Video()
	switch {
	case len(video) == 0:
		log.Warn("this server can transcode nothing: run runnel doctor to see why")
	case cfg.HWAccel == play.HWVAAPI && res.HW() != "vaapi":
		log.Warn("RUNNEL_HWACCEL is vaapi, and the GPU encodes nothing: transcodes are in software; run runnel doctor to see why")
	}
}

// sweepGone removes for good the items that have been gone for 30 days
// at now (db.KeptFor).
func sweepGone(ctx context.Context, database *db.DB, now time.Time, log *slog.Logger) {
	if n, err := database.SweepGone(ctx, now.Add(-db.KeptFor).UnixMilli()); err != nil && ctx.Err() == nil {
		log.Error("cannot remove the items gone for 30 days", "err", err)
	} else if n > 0 {
		log.Info("removed the items gone for 30 days", "items", n)
	}
}

// logBuild says what a build did: of a scan, or of one series whose
// running count was mapped anew. A build that is held builds the rest of
// what it read (docs/06-library-and-metadata.md, section 5), so the line
// counts what it added, changed and removed there in either case.
func logBuild(log *slog.Logger, libraryID int64, scope db.Scope, allow db.Allowed, res db.BuildResult, took time.Duration) {
	attrs := []any{"library", libraryID, "ms", took.Milliseconds(),
		"added", res.Added, "changed", res.Changed, "removed", res.Removed}
	// A build of some folders says how many it was asked to read.
	if folders, whole := scopeSize(scope); scope != nil && !whole {
		attrs = append(attrs, "folders", folders)
	}
	if n := allow.Removes(); n > 0 {
		attrs = append(attrs, "allowed", n)
	}
	if res.Held > 0 {
		log.Warn("some folders were not built: the build would remove many items at once there, and is held for an admin",
			append(attrs, "would_remove", res.Held)...)
		return
	}
	log.Info("items built", attrs...)
}

// scopeSize counts the top folders a build's scope names, and reports
// whether it reads a root whole.
func scopeSize(scope db.Scope) (folders int, whole bool) {
	for _, tops := range scope {
		if tops == nil {
			whole = true
		}
		folders += len(tops)
	}
	return folders, whole
}
