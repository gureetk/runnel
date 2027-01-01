// SPDX-License-Identifier: GPL-3.0-or-later

// Package api serves the HTTP API of docs/04-api.md under /api/v1: the
// handlers, the middleware and the JSON shapes.
package api

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gureetk/runnel/internal/auth"
	"github.com/gureetk/runnel/internal/away"
	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/meta/tmdb"
	"github.com/gureetk/runnel/internal/web"
)

// Prefix is where the API lives.
const Prefix = "/api/v1"

// jsonDeadline is how long a JSON route has to respond
// (docs/02-architecture.md, section 9).
const jsonDeadline = 15 * time.Second

// How long the calls of administration that can take longer than
// jsonDeadline have for their work (docs/02-architecture.md, section 9).
// The subcommands wait as long (cmd/runnel/client.go).
const (
	// BackupLimit is for a copy of the whole database, read back to check
	// it, which also waits for a copy that is being made.
	BackupLimit = 10 * time.Minute
	// EncodersLimit is for the check of the encoders: a listing and twelve
	// encodes of at most 3 s each, each again when memory ran out, and as
	// much for a check before it.
	EncodersLimit = 4 * time.Minute
	// LibraryLimit is for what may delete every item of a folder or a
	// library, with what hangs on them, or open folders on disks that are
	// asleep (folderLimit) and follow the links of others (db.LinksLimit).
	LibraryLimit = 2 * time.Minute
	// ChangeLimit is for a change to a library. A folder that is taken out
	// is looked for file by file elsewhere first, and its titles follow
	// their files: 50,000 files took 9 s in a development sandbox, and
	// 87 s on an eighth of one of its processors
	// (docs/06-library-and-metadata.md, section 2.1). Browsers give a call
	// up after 5 minutes.
	ChangeLimit = 4 * time.Minute
	// ReportLimit is for the parse report, which reads and plans a library
	// as a build does.
	ReportLimit = 2 * time.Minute
	// JellyfinLimit is for a call that asks a Jellyfin server twice.
	JellyfinLimit = time.Minute
	// foldersLimit is for the folder browser, which opens each folder
	// inside one.
	foldersLimit = time.Minute
)

// Info holds the facts about this server that do not change while it runs.
type Info struct {
	// Name is shown by clients: the environment's, or the host name, which
	// an admin's setting replaces unless NameFromEnv is set.
	Name        string
	NameFromEnv bool
	Version     string
	InstanceID  string
	// Epoch is the change feed's epoch, which this start made, and
	// CarriesOn the epochs it carries on from, each with the sequence
	// value its clean stop left (db.StartEpoch; D60, D73). A copy of the
	// library carries on from its sequence value when it is of Epoch, or
	// of one of CarriesOn at or below that one's value, and of no other.
	Epoch     string
	CarriesOn map[string]int64
}

// Config is what the API is built from.
type Config struct {
	Info
	// AdminTokenHash is the hash of the local admin token that the server
	// wrote into its data directory at start. Nil takes no admin token.
	AdminTokenHash []byte
	// MediaKey signs media tokens (auth.LoadMediaKey). Nil makes a key
	// that lasts as long as this API does.
	MediaKey []byte
	// Now is the clock: time.Now outside tests.
	Now func() time.Time
	// Scans is the scanner, which admin calls ask to scan.
	Scans Scans
	// Gate is the playback gate, which a starting playback holds. Nil
	// holds nothing.
	Gate Gate
	// Images is where images' files are kept. Nil serves none.
	Images Images
	// Photos fetches a person's photo when it is first asked for. Nil
	// fetches none.
	Photos Photos
	// Work is the background queue, which admin calls look at and wake.
	// Nil has nothing paused by a provider.
	Work Work
	// Imports runs the Jellyfin import. Nil runs none.
	Imports Imports
	// Encoders is what the server found it can encode. Nil encodes
	// nothing.
	Encoders Encoders
	// Slots is how many transcodes run at once (RUNNEL_TRANSCODE_SLOTS);
	// one when zero. AutoSlots lets in as many as the machine keeps up
	// with instead, at most play.MaxSlots (D76).
	Slots     int
	AutoSlots bool
	// Transcodes runs the ffmpeg children of transcodes. Nil transcodes
	// nothing.
	Transcodes Transcodes
	// Extracts copies a file's fonts and text subtitle tracks out of it.
	// Nil extracts nothing.
	Extracts Extracts
	// Metadata checks a new metadata key with the provider. Nil can check
	// none, and a key cannot be set.
	Metadata Metadata
	// TMDBKey is the environment's metadata key (RUNNEL_TMDB_KEY), which
	// locks the setting.
	TMDBKey string
	// Language is the language and the country that metadata is fetched in
	// (RUNNEL_LANGUAGE); en-US when empty.
	Language string
	// Fetches queues the fetching of metadata. Nil fetches nothing, and
	// a refresh answers 409.
	Fetches Fetches
	// Matches searches the provider for an item's candidates. Nil
	// searches for none.
	Matches Matches
	// Anime downloads the anime profile's files once an admin agrees.
	// Nil downloads none.
	Anime AnimeFiles
	// LogLines gives the server's last log lines, the newest last
	// (logtail.Ring). Nil gives none.
	LogLines func() []string
	// StartedAt is when the server started; the API's own start when zero.
	StartedAt time.Time
	// Web serves the web interface at every address outside /api/, /img/
	// and /healthz (docs/02-architecture.md, section 9). Nil serves none.
	Web http.Handler
	// Updates is the check for a newer release (D47). Nil is a check the
	// environment turned off.
	Updates Updates
	// Proxies are the reverse proxies whose word on a client's address is
	// taken (RUNNEL_TRUSTED_PROXIES). None takes nobody's.
	Proxies []netip.Prefix
	// Install is how the server was installed, as RUNNEL_INSTALL says:
	// "service" when empty, or "container".
	Install string
	// Named is told the server's name when an admin changes it, if it is set.
	Named func(name string)
	// ProviderImages is where the posters of candidates in a match by hand
	// are, before a size and the poster's path: TMDB's image address when
	// empty, a stand-in's in a development build (section 12 there).
	ProviderImages string
}

// Server is the API. Build one with New and serve its Handler.
type Server struct {
	db         *db.DB
	log        *slog.Logger
	info       Info
	adminHash  []byte
	mediaKey   []byte // signs media tokens
	now        func() time.Time
	scans      Scans
	gate       Gate
	images     Images
	photos     Photos
	work       Work
	imports    Imports
	encoders   Encoders
	updates    Updates
	backups    Backups
	install    string
	named      func(string)
	slots      int
	autoSlots  bool
	transcodes Transcodes
	extracts   Extracts
	metadata   Metadata
	fetches    Fetches
	matches    Matches
	anime      AnimeFiles
	envKey     string
	language   string
	logLines   func() []string
	startedAt  time.Time
	web        http.Handler
	posters    string // the provider's image address, for candidates' posters
	mux        *http.ServeMux
	patterns   []string      // the routes, as added
	deadline   time.Duration // for JSON routes: jsonDeadline, shorter in tests

	minClient     map[string]clientMin // the oldest version of each official client that is served
	minClientText map[string]string    // the same, as GET /server gives it

	warm          warmups
	sessions      sessions         // playbacks that report progress
	streams       transcodeStreams // transcodes
	firstByteHold time.Duration    // firstByteHold, shorter in tests
	prepareHold   time.Duration    // prepareHold, shorter in tests
	warmLife      time.Duration    // warmLife, shorter in tests

	logins *auth.Limiter // wrong passwords, by address
	names  *auth.Limiter // wrong passwords, by the name or the person they were for (D112)

	away        *away.Folders      // the folders being opened and listed, and those whose links the database follows
	openFolder  func(string) error // openFolder, another in tests
	folderLimit time.Duration      // folderLimit, shorter in tests
	// listFolder is listFolder, another in tests.
	listFolder func(context.Context, string) (fsFolders, error)

	pairStarts  *auth.Limiter // pairings started, by address
	pairLookups *auth.Limiter // pairing codes looked up or approved, by token
	pairWaits   pairWaits     // the pairings that wait, by address
	setupCodes  *auth.Limiter // wrong setup codes, by address

	proxies []netip.Prefix // the proxies whose X-Forwarded-For is read (clientAddr)

	touchMu sync.Mutex
	touched map[int64]int64 // token id -> when its use was last written

	failures loggedFailures // what the playback log was told of lately
	failing  chan struct{}  // holds one for each failure that is being logged

	idem idempotency // the answers of calls that took an Idempotency-Key

	changesMu   sync.Mutex
	changesRows int // rows /changes wrote since memory was last handed back

	quiet quiet // hands memory back when no request is being answered

	jellyfinHTTP *http.Client // for the import's calls; nil times out after a minute
}

// New builds the API on an open database.
func New(d *db.DB, log *slog.Logger, c Config) *Server {
	now := c.Now
	if now == nil {
		now = time.Now
	}
	var gate Gate = noGate{}
	if c.Gate != nil {
		gate = c.Gate
	}
	s := &Server{
		db:            d,
		log:           log,
		info:          c.Info,
		adminHash:     c.AdminTokenHash,
		mediaKey:      c.MediaKey,
		now:           now,
		scans:         c.Scans,
		gate:          gate,
		images:        c.Images,
		photos:        c.Photos,
		work:          c.Work,
		imports:       c.Imports,
		encoders:      c.Encoders,
		updates:       c.Updates,
		backups:       d,
		install:       cmp.Or(c.Install, "service"),
		named:         c.Named,
		slots:         max(c.Slots, 1),
		autoSlots:     c.AutoSlots,
		transcodes:    c.Transcodes,
		extracts:      c.Extracts,
		metadata:      c.Metadata,
		fetches:       c.Fetches,
		matches:       c.Matches,
		anime:         c.Anime,
		envKey:        c.TMDBKey,
		language:      cmp.Or(c.Language, tmdb.Language),
		streams:       transcodeStreams{running: map[*transcodeStream]bool{}, last: map[sessionKey]*transcodeStream{}},
		failing:       make(chan struct{}, failuresWaiting),
		logLines:      c.LogLines,
		startedAt:     c.StartedAt,
		web:           c.Web,
		posters:       cmp.Or(c.ProviderImages, tmdb.ImageBase),
		mux:           http.NewServeMux(),
		deadline:      jsonDeadline,
		warm:          warmups{by: map[int64]*warmup{}, last: map[int64]int64{}},
		sessions:      sessions{by: map[sessionKey]*session{}},
		firstByteHold: firstByteHold,
		prepareHold:   prepareHold,
		warmLife:      warmLife,
		away:          d.Away,
		openFolder:    openFolder,
		listFolder:    listFolder,
		folderLimit:   folderLimit,
		logins:        auth.NewLimiter(loginTries, time.Minute, now),
		names:         auth.NewLimiter(nameTries, nameWindow, now),
		proxies:       c.Proxies,
		pairWaits:     pairWaits{by: map[string]pairWait{}},
		pairStarts:    auth.NewLimiter(pairStartsMinute, time.Minute, now),
		pairLookups:   auth.NewLimiter(pairLookupMinute, time.Minute, now),
		setupCodes:    auth.NewLimiter(setupTries, time.Minute, now),
		touched:       map[int64]int64{},
		quiet:         quiet{after: quietAfter, free: db.FreeMemory},
	}
	if s.startedAt.IsZero() {
		s.startedAt = now()
	}
	if s.mediaKey == nil {
		s.mediaKey = auth.NewMediaKey()
	}
	s.setMinClient(minClients)
	s.routes()
	return s
}

func (s *Server) routes() {
	s.handle("GET "+Prefix+"/server", s.json(s.handleServer))
	s.handle("POST "+Prefix+"/auth/login", s.json(s.handleLogin))
	s.handle("POST "+Prefix+"/setup", s.json(s.handleSetup))
	s.handle("POST "+Prefix+"/auth/pair/start", s.json(s.handlePairStart))
	s.handle("GET "+Prefix+"/auth/pair/{code}", s.json(s.signedInOrLocal(s.handlePairLookup)))
	s.handle("POST "+Prefix+"/auth/pair/approve", s.json(s.signedInOrLocal(s.handlePairApprove)))
	s.handle("POST "+Prefix+"/auth/pair/poll", s.json(s.handlePairPoll))
	s.handle("GET "+Prefix+"/auth/me", s.json(s.signedIn(s.handleMe)))
	s.handle("POST "+Prefix+"/auth/logout", s.json(s.signedIn(s.handleLogout)))
	s.handle("POST "+Prefix+"/auth/media-token", s.json(s.signedIn(s.handleMediaToken)))
	s.handle("PUT "+Prefix+"/auth/me/password", s.json(s.signedIn(s.handleSetMyPassword)))
	s.handle("GET "+Prefix+"/auth/me/devices", s.json(s.signedIn(s.handleMyDevices)))
	s.handle("DELETE "+Prefix+"/auth/me/devices/{id}", s.json(s.signedIn(s.handleSignOutDevice)))

	s.handle("GET "+Prefix+"/libraries", s.json(s.signedIn(s.handleLibraries)))
	s.handle("GET "+Prefix+"/items", s.json(s.signedIn(s.handleItems)))
	s.handle("GET "+Prefix+"/items/letters", s.json(s.signedIn(s.handleLetters)))
	s.handle("GET "+Prefix+"/items/folders", s.json(s.signedIn(s.handleFolders)))
	s.handle("GET "+Prefix+"/home", s.json(s.signedIn(s.handleHome)))
	s.handle("GET "+Prefix+"/home/pick", s.json(s.signedIn(s.handleHomePick)))
	s.handle("GET "+Prefix+"/search", s.json(s.signedIn(s.handleSearch)))
	s.handle("GET "+Prefix+"/genres", s.json(s.signedIn(s.handleGenres)))
	s.handle("GET "+Prefix+"/changes", s.json(s.signedIn(s.handleChanges)))
	s.handle("GET "+Prefix+"/items/{id}", s.json(s.signedIn(s.handleItem)))
	s.handle("GET "+Prefix+"/people/{id}", s.json(s.signedIn(s.handlePerson)))
	s.handle("GET "+Prefix+"/files/{id}", s.json(s.signedIn(s.handleFile)))
	s.handle("GET "+Prefix+"/files/{id}/raw", s.media(s.handleRaw))
	s.handle("GET "+Prefix+"/files/{id}/external/{external_id}", s.media(s.handleExternal))
	s.handle("GET "+Prefix+"/files/{id}/transcode.mkv", s.media(s.handleTranscode))
	s.handle("GET "+Prefix+"/files/{id}/video.mp4", s.media(s.handleVideo))
	s.handle("GET "+Prefix+"/files/{id}/audio.mp4", s.media(s.handleAudio))
	s.handle("GET "+Prefix+"/files/{id}/attachments/{idx}", s.media(s.handleAttachment))
	s.handle("GET "+Prefix+"/files/{id}/subs/{name}", s.media(s.handleSubtitle))
	s.handle("POST "+Prefix+"/files/{id}/prepare", s.json(s.signedIn(s.handlePrepare)))
	s.handle("POST "+Prefix+"/progress", s.json(s.signedIn(s.handleProgress)))
	s.handle("PUT "+Prefix+"/items/{id}/played", s.json(s.signedIn(s.idempotent(s.handlePlayed(true)))))
	s.handle("DELETE "+Prefix+"/items/{id}/played", s.json(s.signedIn(s.idempotent(s.handlePlayed(false)))))
	s.handle("PUT "+Prefix+"/items/played", s.json(s.signedIn(s.idempotent(s.handlePlayedMany))))
	s.handle("PUT "+Prefix+"/items/state", s.json(s.signedIn(s.handleRestore)))
	s.handle("PUT "+Prefix+"/items/{id}/list", s.json(s.signedIn(s.handleListed(true))))
	s.handle("DELETE "+Prefix+"/items/{id}/list", s.json(s.signedIn(s.handleListed(false))))
	s.handle("PUT "+Prefix+"/items/{id}/prefs", s.json(s.signedIn(s.handleItemPrefs(false))))
	s.handle("DELETE "+Prefix+"/items/{id}/prefs", s.json(s.signedIn(s.handleItemPrefs(true))))
	s.handle("PUT "+Prefix+"/libraries/{id}/prefs", s.json(s.signedIn(s.handleLibraryPrefs(false))))
	s.handle("DELETE "+Prefix+"/libraries/{id}/prefs", s.json(s.signedIn(s.handleLibraryPrefs(true))))
	s.handle("GET "+Prefix+"/auth/me/prefs", s.json(s.signedIn(s.handleMyPrefs)))
	s.handle("PUT "+Prefix+"/auth/me/prefs", s.json(s.signedIn(s.handleSetMyPrefs)))
	s.handle("GET "+Prefix+"/img/{key}/{w}", http.HandlerFunc(s.handleImage))

	s.handle("GET "+Prefix+"/admin/users", s.json(s.admin(s.handleAdminUsers)))
	s.handle("POST "+Prefix+"/admin/users", s.json(s.admin(s.handleCreateUser)))
	s.handle("PATCH "+Prefix+"/admin/users/{id}", s.json(s.admin(s.handleChangeUser)))
	s.handle("DELETE "+Prefix+"/admin/users/{id}", s.json(s.admin(s.handleDeleteUser)))
	s.handle("GET "+Prefix+"/admin/tokens", s.json(s.admin(s.handleAdminTokens)))
	s.handle("DELETE "+Prefix+"/admin/tokens/{id}", s.json(s.admin(s.handleRevokeToken)))
	s.handle("GET "+Prefix+"/admin/pairings", s.json(s.admin(s.handleAdminPairings)))
	s.handle("GET "+Prefix+"/admin/setup-code", s.json(s.admin(s.handleSetupCode)))
	s.handle("GET "+Prefix+"/admin/settings", s.json(s.admin(s.handleSettings)))
	s.handle("PATCH "+Prefix+"/admin/settings", s.json(s.admin(s.handlePatchSettings)))
	s.handle("GET "+Prefix+"/admin/libraries", s.json(s.admin(s.handleAdminLibraries)))
	s.handle("POST "+Prefix+"/admin/libraries", s.slow(LibraryLimit, s.admin(s.handleCreateLibrary)))
	s.handle("PATCH "+Prefix+"/admin/libraries/{id}", s.slow(ChangeLimit, s.admin(s.handleChangeLibrary)))
	s.handle("DELETE "+Prefix+"/admin/libraries/{id}", s.slow(LibraryLimit, s.admin(s.handleDeleteLibrary)))
	s.handle("GET "+Prefix+"/admin/fs", s.slow(foldersLimit, s.admin(s.handleFS)))
	s.handle("GET "+Prefix+"/admin/tasks", s.json(s.admin(s.handleTasks)))
	s.handle("POST "+Prefix+"/admin/tasks/cancel", s.json(s.admin(s.handleWork(false))))
	s.handle("POST "+Prefix+"/admin/tasks/retry", s.json(s.admin(s.handleWork(true))))
	s.handle("POST "+Prefix+"/admin/scan", s.json(s.admin(s.handleScan)))
	s.handle("POST "+Prefix+"/admin/libraries/{id}/refresh", s.json(s.admin(s.handleRefreshLibrary)))
	s.handle("GET "+Prefix+"/admin/parse-report", s.slow(ReportLimit, s.admin(s.handleParseReport)))
	s.handle("POST "+Prefix+"/admin/items/{id}/refresh", s.json(s.admin(s.handleRefreshItem)))
	s.handle("GET "+Prefix+"/admin/review", s.json(s.admin(s.handleReview)))
	s.handle("GET "+Prefix+"/admin/items/{id}/candidates", s.json(s.admin(s.handleCandidates)))
	s.handle("GET "+Prefix+"/admin/items/{id}/match", s.json(s.admin(s.handleMatchNow)))
	s.handle("PUT "+Prefix+"/admin/items/{id}/match", s.json(s.admin(s.handleMatch)))
	s.handle("DELETE "+Prefix+"/admin/items/{id}/match", s.json(s.admin(s.handleForgetMatch)))
	s.handle("GET "+Prefix+"/admin/items/{id}/unlisted", s.json(s.admin(s.handleUnlisted)))
	s.handle("PUT "+Prefix+"/admin/items/{id}/unlisted", s.json(s.admin(s.handleLeaveUnlisted)))
	s.handle("POST "+Prefix+"/admin/import/jellyfin/users", s.slow(JellyfinLimit, s.admin(s.handleJellyfinUsers)))
	s.handle("POST "+Prefix+"/admin/import/jellyfin", s.slow(JellyfinLimit, s.admin(s.handleStartImport)))
	s.handle("GET "+Prefix+"/admin/import/jellyfin", s.json(s.admin(s.handleImportReport)))
	s.handle("GET "+Prefix+"/admin/playlog", s.json(s.admin(s.handlePlaylog)))
	s.handle("GET "+Prefix+"/admin/log", s.json(s.admin(s.handleLog)))
	s.handle("GET "+Prefix+"/admin/stats", s.json(s.admin(s.handleStats)))
	s.handle("GET "+Prefix+"/admin/sessions", s.json(s.admin(s.handleSessions)))
	s.handle("DELETE "+Prefix+"/admin/sessions/{session}", s.json(s.admin(s.handleStopSession)))
	s.handle("GET "+Prefix+"/admin/encoders", s.json(s.admin(s.handleEncoders)))
	s.handle("GET "+Prefix+"/admin/update", s.json(s.admin(s.handleUpdate)))
	s.handle("POST "+Prefix+"/admin/encoders/check", s.slow(EncodersLimit, s.admin(s.handleCheckEncoders)))
	s.handle("POST "+Prefix+"/admin/backup", s.slow(BackupLimit, s.admin(s.handleBackup)))

	s.handle("GET "+healthPath, http.HandlerFunc(s.handleHealth))

	// What docs/04-api.md describes and a later stage builds (D61). Not
	// kept in s.patterns: a test holds those to the document.
	for _, pattern := range unbuilt {
		s.mux.Handle(pattern, s.media(s.noRoute))
	}
}

// handle adds a route, and keeps its pattern, which a test holds to the
// endpoints of docs/04-api.md.
func (s *Server) handle(pattern string, h http.Handler) {
	s.patterns = append(s.patterns, pattern)
	s.mux.Handle(pattern, h)
}

// Handler is the whole server: every route inside the middleware that every
// request passes through, and the web interface at every other address.
func (s *Server) Handler() http.Handler {
	return s.base(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.web != nil && !web.Reserved(r.URL.Path) {
			s.web.ServeHTTP(w, r)
			return
		}
		if s.refuseOldClient(w, r) {
			return
		}
		// A request no route takes, under /api/, gets the API's error
		// shape. Anything else is left to the mux.
		if _, pattern := s.mux.Handler(r); pattern == "" && (r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/")) {
			s.fail(w, r, http.StatusNotFound, "not_found", "no such endpoint")
			return
		}
		s.mux.ServeHTTP(w, r)
	}))
}

// writeJSON sends v with the given status. It is not to be stored by a
// cache, unless the handler said otherwise. The status goes out with the
// body, once v is encoded: json's Encoder writes nothing until the whole
// value is (encoding/json, Go 1.24). A value that cannot be encoded is a
// bug, and panics with nothing sent, so that the request is answered 500
// internal with the id of its log line (base), and not the status with an
// empty body.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if status >= http.StatusBadRequest {
		// What was set for the answer asked for is not its refusal's: a
		// client that kept the tag with a refusal would be answered 304.
		w.Header().Del("ETag")
		w.Header().Del("Cache-Control")
	}
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "no-store")
	}
	hw := &headerOnWrite{w: w, status: status}
	if err := json.NewEncoder(hw).Encode(v); err != nil && !hw.sent {
		panic(fmt.Errorf("an answer could not be written as JSON: %w", err))
	}
}

// headerOnWrite sends its status at its first write.
type headerOnWrite struct {
	w      http.ResponseWriter
	status int
	sent   bool
}

func (h *headerOnWrite) Write(p []byte) (int, error) {
	if !h.sent {
		h.sent = true
		h.w.WriteHeader(h.status)
	}
	return h.w.Write(p)
}

// flag reads a boolean parameter of a query, written as JSON writes one:
// true or false, and no other text (docs/04-api.md, section 1). present
// says whether the query has it. ok is false for any other text, which a
// caller answers with 400.
func flag(q url.Values, name string) (value, present, ok bool) {
	if !q.Has(name) {
		return false, false, true
	}
	switch q.Get(name) {
	case "true":
		return true, true, true
	case "false":
		return false, true, true
	}
	return false, true, false
}

type errorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// fail sends an error in the shape of docs/04-api.md, section 1, with a
// code from section 9.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	var b errorBody
	b.Error.Code = code
	b.Error.Message = message
	writeJSON(w, status, b)
}

// internal logs err once, with the request's id, and sends 500 with that id
// in the message so that the log line can be found.
func (s *Server) internal(w http.ResponseWriter, r *http.Request, err error) {
	id := requestID(r.Context())
	s.log.Error("request failed", "id", id, "method", r.Method, "path", r.URL.Path, "err", err)
	s.fail(w, r, http.StatusInternalServerError, "internal", "internal error, logged as "+id)
}
