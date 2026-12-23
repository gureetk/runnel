# Architecture

How the server is put together, what it may depend on, how it is configured and run, and how it is tested. The data model is in `03-data-model.md`, the API in `04-api.md`, playback in `05-playback.md`, the library pipeline in `06-library-and-metadata.md`.

**Revised, 20 November 2026,** for the official clients (D23), the design review (D34, D35) and the research that followed it (D38 to D45, P6): the clients in section 1, the web interface and discovery as parts of the server, the two settings kept in the database, the setup code, and what a browser playback costs. The research rigs are not part of the repository (D28).

## 1. Shape

```
Apps: TV, phone, tablet, desktop (mpv inside) ──┐
A browser (the web interface) ──────────────────┼─ HTTP ─► runnel, one process
                                                │           ├─ API: JSON, bearer tokens
                                                │           ├─ the web interface: static files inside the binary
                                                │           ├─ files: byte ranges, copied by the kernel
                                                │           ├─ transcode and remux: ffmpeg children, output relayed
                                                │           ├─ scanner and prober (ffprobe children)
                                                │           ├─ metadata workers; image, sidecar and subtitle caches on disk
                                                │           ├─ a responder that lets apps find the server (proposed, P6)
                                                │           └─ SQLite, one file
```

The clients are Runnel's own (`10-clients.md`). The apps play with mpv and can take any file as it is. A browser is fed MP4 made on request (`05-playback.md`, section 13).

## 2. Principles

1. **Thin server, capable client.** The server states facts about files. The client chooses how to play them. No device profiles on the server.
2. **Expensive work happens at scan time or in the background**, never between Play and the first frame.
3. **One process, one database file, one data directory.** ffmpeg and ffprobe run only as children and only when needed.
4. **Memory is bounded by construction.** Small SQLite caches, nothing library-sized held in memory, provider responses parsed as streams, no image decoding in the server process, a cap on every child.
5. **Read-only towards the media.** The server never writes into a library folder. Jellyfin, or anything else, can run beside it on the same files.
6. **Playback first.** Background work that uses the CPU or the disks pauses while a playback starts. Matching and fetching from the metadata provider go on (section 5; D72).

## 3. Language and dependencies

Go, 1.24 or newer. Decided on 20 November 2026; the measurements behind it are in the research notes, section 5.2.

A third-party module needs a reason written into `08-decisions.md`. The standard library covers the rest:

| Need | From |
|---|---|
| HTTP server and routing, with method and path patterns | `net/http` |
| JSON | `encoding/json` |
| Logging | `log/slog` |
| Password hashing | `crypto/pbkdf2` with SHA-256 |
| Tokens and ids | `crypto/rand` |
| Compression | `compress/gzip` |
| Migrations and static files in the binary | `embed` |
| Child processes | `os/exec` |
| SQLite | `github.com/mattn/go-sqlite3`, built with the `sqlite_fts5` tag. It needs cgo. This is the driver the prototypes were measured with. |
| File watching | `golang.org/x/sys/unix` for inotify |
| Being found on the local network | A small multicast DNS responder of the server's own, on `net`. Proposed and not prototyped (P6). A module would need a decision. |
| The web interface | Not a Go dependency. It is built with Node into static files (Svelte, TypeScript, Vite: D41) and embedded with `embed`. Node is needed to build, never to run. Its own dependencies are below. |

**The web interface's dependencies** (`web/package.json`, from stage 5). One reaches the page: Svelte, whose runtime is compiled into the page's script (D41). The others build or check it, and none of their code is served. `web/package-lock.json` is committed, and `npm ci --ignore-scripts` installs exactly what it names without running any package's scripts. Its unit tests run on Node's own test runner, with no test framework.

| Package | Version | For | Licence |
|---|---|---|---|
| `svelte` | 5.59.2 | The components; its runtime is part of the page | MIT |
| `vite` | 8.4.0 | Bundles the page into files whose names carry a hash of their content | MIT |
| `@sveltejs/vite-plugin-svelte` | 7.3.2 | Compiles the components for Vite | MIT |
| `typescript` | 6.0.3 | Type checks, through `svelte-check` (which does not take TypeScript 7 yet) | Apache-2.0 |
| `svelte-check` | 4.7.8 | Type and accessibility checks of the components | MIT |
| `@types/node` | 26.6.6 | Node's types, for the build scripts, the tests and Vite's settings | MIT |

They bring 41 more packages with them, for Vite's bundler (Rolldown) and its CSS tool (Lightning CSS, MPL-2.0), all used at build time only. The page also ships the Figtree typeface, under the SIL Open Font License 1.1 (D55). `licences.txt`, served with the page and linked from Settings, About, carries Svelte's licence and the typeface's, and the licences of what the server is built with: the SQLite driver, SQLite, and Go's own libraries. Those come from `web/scripts/server-licences.txt`, which a test holds to the licence of every module `go.mod` requires and to Go's.

The pure-Go SQLite driver would remove cgo. It was not measured, because it could not be downloaded in the test sandbox. The driver is used through `database/sql` only, so trying it later is a small change.

## 4. Layout

```
cmd/runnel/            main: subcommands, wiring, signals
internal/config/       flags and environment
internal/contain/      the rule for a library's links: which files reached through a link may be read (D78)
internal/db/           open, pragmas, migrations, the write lock, the sequence, handing back what SQLite frees
internal/db/migrations/  0001_init.sql, …
internal/model/        plain structs shared between packages
internal/scan/         walking, comparing, watching, fingerprints
internal/probe/        running ffprobe and mapping its output
internal/parse/        names: films, episodes, versions, parts, extras, external tracks
internal/library/      building items from files
internal/meta/         matching, providers, the provider cache, artwork, the Jellyfin import
internal/play/         sessions, the ffmpeg argument builder, relaying, warm-up, sidecars
internal/auth/         users, tokens, media tokens, pairing
internal/api/          handlers, middleware, JSON shapes, ETags
internal/tasks/        the background queue and its workers
internal/discover/     the responder that announces the server on the local network (stage 6)
internal/web/          the handler that serves the web interface, and dist/, the built files it embeds (stage 5)
internal/testmedia/    small media files made with ffmpeg's test sources, for tests only
internal/meta/jellyfin/standin/  a stand-in Jellyfin server that answers the import's calls, for tests only
web/                   the web interface's source: src/ (components, pages, styles, fonts, brand files), public/ (files with fixed names), scripts/ (packing and checks) (stage 5)
deploy/                the systemd unit
docs/                  these documents, in their public editions
```

Rules for the code:

- SQL lives in `internal/db` and nowhere else. Other packages call functions, not queries.
- `internal/play` builds ffmpeg arguments as arrays. Nothing ever builds a shell string.
- Packages do not hold global state. `main` builds one of each and passes them down.
- A `context.Context` is the first parameter of anything that waits.
- Errors are wrapped with `%w` and logged once, where they are handled.
- Times are Unix milliseconds everywhere, including in memory.
- Every source file starts with `// SPDX-License-Identifier: GPL-3.0-or-later` (D38), in the file's own comment style.
- Where the apps live, in this repository or in their own, is decided when stage 6 starts. The server and the web interface are here.

## 5. Processes and concurrency

| What | How many | Notes |
|---|---|---|
| HTTP handlers | One goroutine per request | The standard server. |
| Database writer | One connection, one user at a time | Every write is `BEGIN IMMEDIATE`. Writers queue in the process, not in SQLite. |
| Database readers | Up to 4 connections | WAL lets them read during a write. |
| Item builds | One at a time for each library | A build reads a library's files, plans its items, and writes them in a transaction of its own. The reading is not in the transaction, so two builds of one library that overlapped could write one from what the other had made stale. A build waits for the other of its library (`db.LockBuild`); builds of different libraries do not wait for each other. |
| Scanner | One | One root at a time. Each night, before its walk, it first copies the database (D65; `03-data-model.md`, section 7). |
| Watcher | One goroutine | Reads inotify's events, and gathers the folders that changed for 5 seconds before it asks for their scan (`06-library-and-metadata.md`, section 2.2). |
| Task workers | A few, by kind | See `06-library-and-metadata.md`, section 9. |
| ffprobe children | Up to 2 | Short-lived, about 54 MB each. The first probe also runs `ffprobe -pix_fmts` once, for the bit depths of pixel formats. A video whose transfer is PQ is read a second time, one frame decoded for HDR10+ (`06-library-and-metadata.md`, section 3). |
| ffmpeg children | One per stream, plus one warm-up, plus up to 2 extractions | See `05-playback.md`, section 4.4. A browser playback has two streams, video and audio. A stream that only copies takes no transcode slot. An extraction copies a file's fonts or its text subtitle tracks out of it, once, when a client first asks for one (`05-playback.md`, section 10.1). |
| Discovery responder | One goroutine | Answers multicast DNS for one service. Stage 6. |
| Update check | One goroutine | One request to GitHub five minutes after start, then one a day, unless `RUNNEL_UPDATE_CHECK=off` (D47; section 12.1). Stage 5. |

**The playback gate.** A counter of sessions that are starting. While it is above zero, task workers finish what they hold and take no new work that uses the CPU or the disks: probes, images and frames, the anime profile's files, the Jellyfin import and the nightly copy of the database wait. So does the extraction of a file's fonts and subtitle tracks, which runs on a client's request and not from the queue, but waits at the gate the same way (D67; `05-playback.md`, section 10.1). So does the scaling of a person's photo, which a client's request starts too: its download goes on, and its ffmpeg run waits (D83; `06-library-and-metadata.md`, section 8). Work that waits on the metadata provider over the network goes on: `match` and `fetch` (`06-library-and-metadata.md`, section 9). It is not free: each answer costs the server about 6 ms of CPU in the sandbox, and a write to the database. D72 has what that costs a start, and what a kind of work must be to go on: it asks a provider and writes the answer into the database, starts no child, and reads nothing from a library's disks. The gate is the queue's: a scan that a changed folder asks for, and the walk each night, do not wait at it. A session counts as starting from its request, or its `prepare`, until 10 seconds after its first byte.

- For direct play the request is `GET /files/{id}/raw`, and for a transcode `GET /files/{id}/transcode.mkv`. Each one holds the gate from its arrival until 10 seconds after its first byte. One that is refused, or sends no body, lets it go when it ends: so does an answer that is no part of the file, such as `416` for a range past its end or `304`, whose small body is not a first byte of a playback (checked in `internal/api/gatewriter_test.go`).
- A `prepare` holds the gate for 5 seconds at most: until the request for its file comes from the same token, which then holds it itself; until the token's next `prepare` replaces it; or until 5 seconds have passed. A `prepare` that is refused holds nothing. Someone who browses asks for a warm-up of each item that keeps the focus, so the gate stays held while they browse and opens 5 seconds after the last; that is why work that only waits on the provider goes on meanwhile, among it the details of the items being browsed.

**Shutdown.** On SIGTERM or an interrupt: kill every ffmpeg child, which ends the streams it fed, each with its connection reset (`04-api.md`, section 7.3); stop accepting requests; stop the other children; let the writer finish its transaction; record in the database, as its last write, that the stop was clean and where the change sequence stood (`03-data-model.md`, section 4); close the database. Within 5 seconds. A request still open after 3 seconds, such as a player's stream, is cut. A server that is killed before it has recorded its stop, or that loses power, leaves a database that records no stop, and the next start's epoch for the change feed carries on from none: every app fetches its copy of the library again (D60, D73).

## 6. Configuration

Flags and environment variables only. There is no configuration file: libraries, users and everything else that changes live in the database and are managed by subcommands or the admin API.

Three settings can also be changed while the server runs, by an admin in the web interface, and are then kept in the database: the server's name and the metadata key (D34), and the agreement to the anime profile's files' download (D54), which has no environment variable. Where the environment sets the name or the key, the environment wins and the web interface shows it as fixed.

| Variable | Default | Meaning |
|---|---|---|
| `RUNNEL_LISTEN` | `:8610` | Address to listen on. The server takes it right after the data directory's lock and before it opens the database, so a start whose address is taken stops there, with the admin token and the change feed's epoch as the run before left them. A connection made while the rest starts waits to be accepted. |
| `RUNNEL_DATA` | `/var/lib/runnel` | Data directory. |
| `RUNNEL_FFMPEG`, `RUNNEL_FFPROBE` | found on `PATH` | Paths to the binaries. Jellyfin's ffmpeg build is a good choice where it is installed, since it is known to work with the GPU there. Without ffprobe the server still scans, says so in its log, and probes nothing. |
| `RUNNEL_HWACCEL` | `auto` | `auto`, `vaapi` or `none` (D50). |
| `RUNNEL_VAAPI_DEVICE` | `/dev/dri/renderD128` | The render device, an absolute path. |
| `RUNNEL_TRANSCODE_SLOTS` | `auto` | Transcodes at once. `auto`: as many as the machine keeps up with, at most 16 (D76; `05-playback.md`, section 4.4). The figures it is judged by, 10 seconds, 10%, room for two streams and 16, are a proposal, to confirm on real hardware. A number from 1 to 16 is a fixed count, and the machine is not judged. |
| `RUNNEL_FFMPEG_MAX_RSS_MB` | `1024` | A child above this is killed, 64 to 65536. |
| `RUNNEL_SIDECAR_CACHE_MB` | `4096` | Size cap of the files the server makes out of a library's files and keeps: the fonts and subtitle tracks it extracts (`subs/`, D67), and from stage 10 the sidecars. 64 to 1048576. The folder used longest ago goes first (`05-playback.md`, section 10.1). |
| `RUNNEL_TMDB_KEY` | none | The metadata key: TMDB's API read access token or its API key (`06-library-and-metadata.md`, section 6.4). It can be set in the web interface instead. Of the wrong form, the server does not start; the error does not repeat it. Without a key nothing is fetched and items keep the titles from their names. |
| `RUNNEL_NAME` | none | The server's name, shown by clients. It can be set in the web interface instead. Without one it is the machine's host name. |
| `RUNNEL_DISCOVERY` | `on` | `off` stops the server from announcing itself on the local network. Proposed (P6), from stage 6, with the responder: nothing reads it yet. |
| `RUNNEL_UPDATE_CHECK` | `on` | `off` stops the daily check for a newer release (D47, from stage 5). |
| `RUNNEL_NIGHTLY_BACKUP` | `on` | `off` stops the copy of the database that the server makes each night, before the walk, and keeps the newest seven (D65; `03-data-model.md`, section 7). The copy before a migration, and the ones an admin asks for with `runnel backup`, do not depend on it. |
| `RUNNEL_INSTALL` | `service` | How the server was installed, for the notice of a newer release: `service`, the systemd service of `deploy/install.sh`, or `container`, which Runnel's image sets (section 11.2; `04-api.md`, section 8.8). From stage 5. |
| `RUNNEL_FOLLOW_LINKS` | `off` | `on` (or `1`) lets a link in a library folder lead out of it. Off, such a link is not scanned and its file is not served; a link into the data directory is never followed (D78; `06-library-and-metadata.md`, section 2.3). |
| `RUNNEL_LOG` | `info` | `debug`, `info`, `warn` or `error`. |

Subcommands of the one binary:

| Command | Does |
|---|---|
| `runnel serve` | Runs the server. |
| `runnel user add <name> [--admin]`, `user passwd <name>`, `user list` | Users. The first user is made here, or in the web interface's first run with the setup code. `passwd` sets a new password with `PATCH /admin/users/{id}`, and the user's devices stay signed in. `list` prints each user with their devices and when they were last active, from `GET /admin/users`. |
| `runnel setup-code` | Prints the setup code, while no user exists (D35), from `GET /admin/setup-code` (`04-api.md`, section 3.4). The server also prints it in its log when it starts without users. |
| `runnel library add --name <n> --kind movies\|shows\|mixed\|videos [--profile anime] --root <path>…`, `library list`, `library change <id> [--name <n>] [--profile default\|anime] [--kind mixed] [--yes]`, `library move-root <folder id> <path>`, `library remove <id> [--yes]` | Libraries. `list` prints each library with its folders, their ids and their last scans, from `GET /admin/libraries`. `change` renames a library, sets its profile, or makes a films or a shows library mixed, with `PATCH /admin/libraries/{id}` (`04-api.md`, section 8.2). `move-root` says that one of a library's folders is at another path now, with `move_roots` of the same call: nothing is removed, and the library is scanned there. |
| `runnel scan [--library <id>]` | Asks the running server to scan. |
| `runnel report [--library <id>] [--class <class>\|all] [--noted]` | Prints how every file's name parsed, by class (`explicit`, `anchored`, `dash`, `guess`, `unnumbered`, `none`), with the count of noted files, then the files that need a look, and the files ffprobe could not read. `--noted` lists only the files with a note (`04-api.md`, section 8.2). |
| `runnel pair approve <code> --user <name> [--full]` | Approves a device that is showing a pairing code, and prints the device's name and client. It finds the user with `GET /admin/users`, the device with `GET /auth/pair/{code}`, and approves with `POST /auth/pair/approve` (`04-api.md`, section 3.3). The device is signed in to browse and to watch, with a `playback` token; `--full` gives it everything that person may do (D62). |
| `runnel backup` | Copies the whole database into `backup/` now, with `POST /admin/backup` (`04-api.md`, section 8.9), and prints the copy's path and size. How to go back to a copy: its own help text, and `03-data-model.md`, section 7. |
| `runnel doctor` | Checks ffmpeg, ffprobe, the render device and what can be encoded, and prints it: the server's own check (`05-playback.md`, section 8), run here with the same settings, without a running server. It also says whether its user can open the render device. It exits with 1 when ffmpeg or ffprobe is missing or nothing can be encoded. |
| `runnel import jellyfin --url <address> [--user <name in Jellyfin>=<name here>]… [--path <from>=<to>]… [--write]`, `import jellyfin users --url <address>` | The one-time import, a dry run without `--write`, and Jellyfin's users for the `--user` map (`06-library-and-metadata.md`, section 7). |
| `runnel version` | |

Subcommands that change data talk to the running server over its API on localhost, with a token kept in the data directory. They never open the database behind the server's back.

- **The local admin token.** At every start the server makes a new random token, writes it to `admin.token` in the data directory, readable by its own user only, and keeps only its hash, in memory. The token is not a row in `tokens`: it belongs to no user, so it also works before the first user exists. The server takes it for the calls of `04-api.md`, section 8, for `GET /admin/setup-code`, which takes nothing else (3.4 there), and for looking up and approving a pairing code, `GET /auth/pair/{code}` and `POST /auth/pair/approve` (3.3 there). It takes it only from its own host: a loopback address, or the address the request arrived at, and not on a request that carries `Forwarded` or `X-Forwarded-For` (section 10).
- **Finding the server.** A subcommand reads the same `RUNNEL_LISTEN` and `RUNNEL_DATA` as the server. It connects to `127.0.0.1` when the server listens on every address. It has to run as the server's user, or as root, to read the token: `sudo -u runnel runnel user add ada`.
- **`runnel user add`** and **`runnel user passwd`** ask for the password twice, without echo, on a terminal. Otherwise they read the first line of standard input. `passwd` finds the user by name, compared without case, before it asks.
- **`runnel library move-root`** takes a folder's id, as `library list` prints it, and the path the folder is at now, and makes a relative path absolute. It finds the folder's library in `GET /admin/libraries`. The folder itself is moved first: the server must be able to open the path. It does not ask, since nothing is removed: the folder's items and everyone's watch state stay as they are.
- **`runnel library add`** takes `--root` once for each folder, and makes a relative path absolute. **`runnel library remove`** asks on a terminal before it removes anything, and needs `--yes` elsewhere. So does **`runnel library change`** before a change of kind, which cannot be undone: a folder read as the other kind is a new item, without the watch state of the old one.
- **`runnel import jellyfin`** asks for the API key without echo on a terminal, or reads it from the first line of standard input. It waits for the import to end and prints its report: how many films and episodes joined, as a share, the series, the provider ids and play states written, and the rows that did not join. **`runnel scan`** does not wait for the scan: the server logs each folder's result, `scan done`, with the time it took and the files added, changed, moved and missing, and then `probing done`. A scan of some folders also gives `folders`, and one that left files alone as still being written gives `being_written`.

## 7. The data directory

```
runnel.db, runnel.db-wal, runnel.db-shm   the database, readable by the service user only (below)
server.lock                               empty; the running server holds a lock on it, so that a second one does not start here
admin.token                               for the subcommands, readable by the service user only; new at every start (section 6)
media.key                                 the key that signs media tokens, readable by the service user only; kept from start to start (section 10)
images/ab/<key>_<width>.jpg               artwork; a logo is .png
sidecar/<file id>-<fingerprint>.mkv       audio-and-subtitle files, a capped cache
subs/<file id>-<fingerprint>/             attached fonts and text subtitle tracks, extracted for clients (D67); in the same cap
import/jellyfin-report.json               the report of the last import or dry run
backup/                                   copies of the whole database: before each migration (the newest three), when asked for (three) and each night (seven) (03 §7)
```

The server makes the directory at its first start, readable by its own user only, if it is not there. A directory that was made by hand, or a bind mount, keeps its own mode, and the server says in its log when others can enter it. What holds secrets does not depend on it: the server makes `runnel.db` with mode 0600 before SQLite opens it, and tightens one that exists, with a `-wal` and `-shm` that an earlier server left. SQLite gives the `-wal` and `-shm` files the mode of the database file [run in a development sandbox, 13 December 2026: a database file made 0600 beforehand gave 0600 to all three]. The copies in `backup/` are made empty and 0600 first, so that no copy is readable by others while it is written. A file that cannot be tightened, because the server's user does not own it, is named in the log. Everything except the database can be deleted and will be rebuilt. A deleted `media.key` is made again at the next start, as a new key: the media tokens given out before it are refused, and a device asks for another. The key is no part of the database or of a copy in `backup/`. `images/` also holds people's photos, which arrive only when a client first asks for one (D33).

**One server to a data directory** (D73). `runnel serve` takes a lock on `server.lock` before it opens the database or writes anything here: `flock(2)`, exclusive and not waited for, held for the life of the process. A second server started on the directory, by hand or by a unit started twice, stops at once with `another runnel server is running on this data directory` and status 1, and has changed nothing: not the database, and not `admin.token`, which the first server's subcommands go on using. The lock is the system's, on the open file, and nothing is written into the file. So the system lets it go when the server ends, however it ends, and a file left behind by a server that was killed locks nothing [run with the built binary in a development sandbox, 5 December 2026: a second server on the first one's address, and on an address of its own; two started at the same moment, eight rounds, of which one served each time; a start after SIGKILL]. The file is left in place: deleting it while the server runs would let a second one start. On a file system that cannot lock, the server says so in its log and starts without one: untested, and so is a directory that two machines reach over a network. The subcommands take no lock: they talk to the running server (section 6).

Putting the directory back from a copy of it, or the database from one of `backup/`, needs no step here beyond stopping the server first: the server sees at its next start that its change sequence went back, and has every app fetch its copy of the library again (`03-data-model.md`, sections 4 and 7).

The server's instance id, its settings and the setup code are rows in the database (`03-data-model.md`, section 4), not files here.

## 8. Memory budget

| Component | Budget | Basis |
|---|---|---|
| Server idle | 10–15 MB | Prototype: 11–14 MB |
| Server under API load | 20–35 MB | Prototype: 22–36 MB after 8,000 requests |
| A direct stream | about 0 extra | Prototype |
| A scan | 13–15 MB peak, inside the above | Prototype |
| A probe | 54 MB per ffprobe child, for a moment | Measured. The second child that decodes the first frame of a PQ video, for HDR10+: 91 MiB at its peak on a generated 4K HEVC file, in the sandbox, 4 December 2026 |
| A transcode | The ffmpeg child: 220–500 MB in software at 1080p. The server itself: about 0 extra | Measured. In the sandbox, 27 November 2026: software H.264 from a 1280×720 AV1 file, the child at 130 MiB at its peak, the server at 18.6 to 19.3 MiB. On real hardware with VAAPI, measured, and kept outside the repository (D28) |
| Transcodes at once (D76) | The server: about 0 extra a stream for timing it and reading the machine. Each ffmpeg child its own, as above; with no number set, none beyond the first is let in while the free memory is below one child's limit, and the first always is | Measured in the sandbox, 6 December 2026, release builds, on generated 1080p films with software encoding, the server serving stand-ins for players: eight streams at once with `RUNNEL_TRANSCODE_SLOTS=8`, the server at 19.8 to 19.9 MiB at its peak in `main` and 19.5 to 20.0 MiB with D76, two runs each; with no number set, nine to twelve at once, 20.4 to 22.0 MiB in seven runs with room for one, one and a half and two streams (`05-playback.md`, section 4.4) |
| A held warm-up | A transcode's memory, no CPU. In the server, its buffer: 4 MiB at most, and never a file's attachments (D67) | Measured. In the sandbox, 27 November 2026, a file without attachments: the server at 23.6 to 24.2 MiB while it was held, from 18.3 to 18.9 before. On 5 December 2026, a file with 30 MB of fonts: the server at 23.0 to 23.3 MiB while it was held, from 18.4 to 19.4 MiB, in five runs. Before D67 the buffer held the attachments too, and the same file took the server to 51.4 to 51.8 MiB in two runs of the build before, the same day (50.3 MiB on 27 November), a known exception to the goal that is gone |
| Extracting a file's fonts or its text subtitle tracks | The ffmpeg child: 184 to 211 MiB at its peak for either pass over a file with 30 MB of fonts, which ffmpeg holds as it opens the file, and 55 to 57 MiB over the same file without them. The server itself: about 0 extra, since what is extracted is written to disk and sent from there | Measured in the sandbox, 5 December 2026, ffmpeg 6.1.1 and 8.0.1 (`05-playback.md`, section 10.1). The server at 19.3 to 19.5 MiB at its peak, sampled every 20 ms, in three runs, while the three 10 MB fonts and the two text tracks of a 238 MB file were extracted and sent |
| A browser playback with the video copied | Two ffmpeg children, 56 to 58 MB each at their peak | Measured in the sandbox, 20 November 2026 |
| The answers kept for an `Idempotency-Key` (D75) | 1 MiB at most, in the server: 256 keys, no answer over 256 KiB, ten minutes each. Inside "under API load" | Measured in the sandbox, 5 December 2026, release builds of `main` and this change alternating, four rounds each, on 316 generated files, each serving its own web interface. 340 marks with a key each, 300 of one item and 40 of 200 ids, which fill the 1 MiB, and the Undo of 109 of them: `main` 24.4 to 25.1 MiB after them, this change 24.6 to 24.7. At the end, after 100 first pages of `/changes` and 200 rounds of every file of the web interface: `main` 24.8 to 25.1 MiB, this change 25.4 to 25.7, 0.3 to 0.9 MiB higher. In two more rounds of this change with its marks sent without a key, 25.4 to 25.5 MiB at the end, so the answers kept are at most 0.3 of that and the rest is not explained. A proposal, to confirm in use |
| The web interface | Its files are part of the binary, which grows by about 200 KiB. Serving them costs no memory that can be measured | Measured in the sandbox, 29 November 2026: see section 9, the first load |
| A first sync of 20,000 items from `/changes` | Inside "under API load" | Measured in the sandbox, 21 November 2026, on generated files: 28.6 to 31.8 MiB at its peak, sampled every 50 ms, with pages of 500 or 2,000. Again on 5 December 2026, six whole syncs in pages of 2,000 of a database of 20,000 items with a probe written for every file, with the peak read from the kernel's high-water mark (`VmHWM`) rather than sampled: the dynamic build at 29.2 to 30.2 MiB, and at 37.0 to 40.0 MiB before D74, over the budget; the static build at 26.8 to 28.8 MiB. With cards that carry `play` (`04-api.md`, section 2.1), the same day and the same way: the dynamic build at 30.5 to 30.9 MiB at its peak and 25.0 to 26.1 MiB at rest 5 s after, where before D74 it read 39.7 to 42.7 and 36.1 to 37.6; the static build within the figures above. A sync took 0.37 to 0.40 s with `play`, from 0.21 to 0.25 s without it. See the C library's memory, below the table |
| The first build of a library of 20,000 items | Above a scan's budget | Measured in the sandbox with the static build (section 12), 22 November 2026, on generated files that were not probed: 40.0 to 42.2 MiB at its peak, sampled every 50 ms, and 17.3 to 17.4 MiB idle after it. The Go heap reached 22 to 23 MB at a collection, with 12 to 14 MB live after one. The dynamic build read 44 to 57 MiB at its peak on 21 November, and 21 to 24 MiB after it. Again on 5 December 2026, 19,000 generated files that were not probed, five rounds of each build in one run: the dynamic build at 46.1 to 49.5 MiB at its peak and 21.6 to 22.3 MiB idle 10 s after, where before D74 it read 43.6 to 51.4 and 23.0 to 24.2; the static build at 42.8 to 47.9 MiB and 19.8 to 20.1 MiB, before and after D74 alike |
| A build after a scan that found one new file in that library | Inside "under API load" | Measured in the sandbox with the static build, 27 November 2026, a new episode in one series' folder: 24.6 to 25.6 MiB at its peak, for a build of 49 to 72 ms, and 17.3 to 18.0 MiB after it. The scan of that folder builds the items of its top folder only (`06-library-and-metadata.md`, section 5), and so does the matching of its images. Before, every scan built the whole library again: 48.3 to 49.3 MiB for 214 to 259 ms the same day, in the same sandbox (45.7 to 47.1 MiB on 22 November). A scan of a whole root still builds all of it, as the first build does |
| Matching and fetching the metadata of 2,000 films and 100 series with 300 seasons | Inside "under API load" | Measured in the sandbox, 27 November 2026, in a test's process that ran the fetches against a stand-in TMDB in another process, answers in TMDB's shape with invented titles: 16 KB a film, 24 KB a season, 1.2 MB for one series that credits 3,000 people. 26.8 to 27.6 MiB at the peak, from 22.4 to 23.7 MiB after the build; 2.7 to 3.0 MiB of Go heap in use after it; 2,400 requests in 6 to 7 s. A second full refresh made no request. Again on 28 November 2026, with 600 of the films in 200 collections and every credit stored (40 a film; the large series keeps 20 of its cast and all of its 750 writers, P7): 27.5 to 28.3 MiB at the peak, 2,600 requests in 12 to 13 s, a database of 20.3 MiB; a second full refresh again made none. Again on 28 November 2026 with no ids in the names, so that every film and series was searched for first (a search answering 20 titles), then matched and fetched: 28.8 to 29.8 MiB at the peak, from 22.6 to 23.1 MiB after the build, 4,700 requests in 15 to 16 s, a database of 21.0 to 21.5 MiB; a second full round made none. In the binary, with the development build of section 12 held to two CPUs, on 5 December 2026 (D72): 3,000 films searched for and fetched with the playback gate held throughout, 6,202 requests of 12.5 KB on average, in 30 to 32 s with the stand-in answering at once. 29.2 to 31.9 MiB at the peak in six runs, from 19.5 to 21.5 MiB before, and 23.7 to 25.2 MiB six seconds after; the database grew from 3 MB to 27 MB. At 38 requests a second, 27.3 MiB at the highest sample |
| Reading the anime profile's two files (D54) | Inside "under API load" | Measured in the sandbox, 28 November 2026, in a test's process reading both files over HTTP from another process: files of their real sizes with invented titles (53 MB of JSON lines, 41,536 anime of which 14,515 AniDB has, 174,180 titles; 5 MB of XML, 17,050 entries), and the files as published that day (62 MB, 146,020 titles; 3.5 MB, 8,475 entries kept). 23.7 to 24.6 MiB at the peak, from 15.6 MiB before, in 2 to 3 s; 1.6 to 3.6 MiB of Go heap in use after; about 8 MiB added to the database. The titles are read a line at a time and written 1,000 rows a transaction; the XML an element at a time |
| The Jellyfin import of 19,000 films and episodes and 200 series, for two people | Above "under API load" while it runs, a few seconds | Measured in the sandbox, 22 November 2026, against a stand-in Jellyfin on the same machine: 33.3 to 35.6 MiB at its peak, sampled every 50 ms; 24.1 to 26.6 MiB after it, with the memory handed back. Untested against a real Jellyfin |

After a batch of scans, after a probe pass, after a Jellyfin import, at the end of a `/changes` sync that wrote 5,000 rows or more, and when a transcode's warm-up ends, claimed or not, the server hands the memory it freed back to the system: Go's (`debug.FreeOSMemory`), then what SQLite freed into the C library's `malloc` (`malloc_trim(0)`, where the C library is glibc; D74). In the sandbox Go's alone took the idle server from 21.7 MB to 17.1 MB after the first index and probe of 3,166 files, and from 28 to 31 MiB to 24 to 26 MiB after the first sync of 20,000 items.

**The C library's memory** (D74). SQLite allocates through the C library's `malloc`, and what it frees goes back to `malloc`, not to the system. Where the C library is glibc, as in a build made with the system's compiler on most distributions, `malloc` gives the threads that allocate arenas of their own, and each keeps what is freed in it: Go runs SQLite on whichever of its threads a goroutine is on, and the server held 9 to 13 arenas besides the main one. So on glibc the server holds `malloc` to one arena, set as the program is loaded, before the Go runtime starts a thread, unless the environment sets a limit itself (`MALLOC_ARENA_MAX`, or `glibc.malloc.arena_max` in `GLIBC_TUNABLES`), and trims it at the points above. The release is linked against musl (section 12), whose `malloc` has neither call, and is left as it is. Measured in the sandbox on 5 December 2026, five rounds of each build in one run, on generated files:

| | Dynamic build, glibc 2.39 | The same before D74 | Static build, musl 1.2.4, before and after D74 |
|---|---|---|---|
| Idle 20 s after the first index and probe of 316 files | 19.8 to 20.1 MiB | 21.5 to 22.7 MiB | 17.5 to 18.1 MiB |
| At the peak during six whole syncs of 20,000 probed items | 29.2 to 30.2 MiB | 37.0 to 40.0 MiB | 26.8 to 28.8 MiB |
| At rest 5 s after them | 24.8 to 26.0 MiB | 33.6 to 34.6 MiB | 22.5 to 23.3 MiB |

In the dynamic build before D74, at rest after the syncs, 11.1 to 12.4 MiB of the process was in the arenas, of which glibc counted 2.5 MB in use (`malloc_stats`, called from a debugger, one run); after it, 3.1 MiB was in the one arena. SQLite's work took as long as before, in ten more rounds of each, alternating: the first index of 19,000 unprobed files built its items in 3.2 to 4.0 s, from 3.2 to 4.3 s; the start's scan and build of 20,000 items took 372 to 510 ms, from 366 to 477 ms; and a whole sync 244 to 380 ms, from 259 to 324 ms (each round's median of five). A `malloc_trim` took 0.04 to 1.0 ms at the points above, beside 1.0 to 12.7 ms for `debug.FreeOSMemory` at the same calls.

Set `GOMEMLIMIT=64MiB` in the service. In the prototype a 16 MiB limit with `GOGC=50` held the server at 21.8 MB after load.

The goal is one figure: under 30 MB resident at rest, which is a real library loaded, nothing playing, no request being answered and no background work running (D68). A megabyte here is 2^20 bytes, as the server's own figures are. The table above is the budget for everything else: up to 35 MB while clients are served, and more only in the rows that say so and for as long as they say. A check under load is held to its row of the table, and a figure from the table is not quoted as the goal. Until 4 December 2026 this line read "under 30 MB resident with a real library loaded and a client browsing", which the table's own row for a server under API load did not promise.

## 9. HTTP

- Read header timeout 5 s. Idle timeout 2 minutes.
- JSON routes: 15 s to respond.
- `/files/…/raw`, `/files/…/sidecar.mkv`, `/files/…/transcode.mkv`, `/files/…/video.mp4`, `/files/…/audio.mp4`: no write deadline. They last as long as the player keeps them. A transcode's connection gives up a client that leaves what it was sent unacknowledged for 30 seconds (`TCP_USER_TIMEOUT`), and the limit is lifted while the client is paused and answers (`05-playback.md`, section 5).
- The API is under `/api/v1`. The web interface is served from `/`, as files compressed at build time, with names that change when their content does.
- Middleware, in order: recover, request id, log (method, path, status, time; never the query string), the client check (an official client below `api.min_client` is refused, `04-api.md`, section 1; it reads one header and keeps nothing between requests), authenticate, gzip for JSON. A `GET /healthz` that answers `200` is logged at debug level, so that a health check every few seconds does not fill the log. Gzip runs at its fastest level, with writers kept between requests: a writer at the default level holds much more memory.
- The server sends no CORS headers, and no setting adds them. The web interface is served by the server and calls it at the address that served the page (`18-web-interface.md`, the API client), so it needs none; the apps are not pages.

### 9.1 The web interface

The web interface is the server's own page (`18-web-interface.md`). `internal/web` serves it from the files `web/` builds, embedded in the binary.

- **Which addresses.** Every address outside `/api/`, `/img/` and `/healthz` belongs to the web interface; those three, and anything below them, never get its page. An address under `/api/` that no route takes is `404` in the API's error shape; `/img/` has no route of its own (images are under `/api/v1/img`), so it is a plain `404`. Of the web interface's addresses, one that names a file of the build gets that file. One under `/assets/` that names no file gets `404`, so that a script or a style asked for by an older page never gets HTML. Every other address gets the page, `index.html`, which shows the page that address names: an address typed, linked or reloaded opens the right page. `GET` and `HEAD` only; anything else is `405`.
- **Compressed when built.** `npm run build` writes the files into `internal/web/dist`: text (HTML, scripts, styles, SVG, the manifest, `licences.txt`) compressed with gzip at its highest level, fonts and PNG pictures as they are, which compression does not shrink. A request that takes gzip gets a compressed file as it is stored, with `Content-Encoding: gzip`; one that does not gets it decompressed as it is sent. Nothing is compressed while the server runs. Brotli is not stored: the web interface is reached over plain HTTP at home (D45), and there a browser does not offer it. Checked in headless Chrome 153, 29 November 2026: it sent `Accept-Encoding: gzip, deflate` to a plain-HTTP address and `gzip, deflate, br, zstd` to an HTTPS one.
- **Cached by names that change.** Files under `/assets/` carry a hash of their content in their names, and are sent with `Cache-Control: public, max-age=31536000, immutable`. The page and the files whose names are fixed (`favicon.ico`, `favicon.svg`, the manifest and its icons, `licences.txt`) are sent with `Cache-Control: no-cache` and an `ETag` from their content, so a browser asks again each time and is answered `304` while they are the same. A new build's page therefore names new files, which no browser has kept.
- **The first load.** What a browser fetches, from an empty cache, to draw the first page a person sees, sign-in or the first run: the page, its entry script with every script that script imports at once, their styles, the Latin files of the typeface's three weights, the favicon and the lockup. Pages that only some people open, such as administration, are fetched when they are opened: the administration pages are a script of their own, which the first load leaves out: with Overview, 6,227 bytes compressed, its script and its style, as `npm run build` stored them on 3 December 2026. Its limit is **200 KiB**, counted as the bytes sent, compressed where they are stored compressed. `npm run build` lists those files in `index.json`, and `npm run size` adds them up and fails above the limit; CI runs it on every pull request. Measured in the spike in the sandbox, 29 November 2026, with sign-in as the one page: 66,268 bytes as `npm run size` counts it, of which the script is 20,570 and the three font files 34,360; and in headless Chrome 153 on a plain-HTTP address, 59,922 bytes received over 9 requests, headers included, since the sign-in page draws in two of the three weights and Chrome also fetched the manifest. A second visit received 2 KB: the page answered `304`, everything else from the browser's cache. The brief's aim, a first load in the low hundreds of kilobytes (D41, `10-clients.md`, section 6), holds with room to grow.

## 10. Security

- Meant for a home network. Do not expose it to the internet without a reverse proxy that adds TLS. Away from home, a client uses whatever address the admin has made reachable (D32).
- A new server has no user. Making the first one needs the setup code from the server's log (D35), so that whoever opens the address first does not become its admin.
- Over plain HTTP a browser gives a page no secure context. The web interface is built to need none (D45). Checked in headless Chrome 153 (Chrome for Testing) on a plain-HTTP address that is not loopback, 29 November 2026: `window.isSecureContext` is false; `localStorage`, `sessionStorage`, IndexedDB and `crypto.getRandomValues` are there; `crypto.randomUUID` and `crypto.subtle` are not, as D45 says. A loopback address such as `127.0.0.1` is a secure context to a browser, so a check of this must use another address.
- **Where a browser keeps tokens.** In its `localStorage`, the one store a plain-HTTP page has that outlives a tab, under a key of the web interface's own: one entry for each person signed in on that browser, with their token, their id, their name and whether they are an admin. Several people can be signed in on one browser (`design/00-design-system.md`, DS1), each with a token of their own; which of them a tab shows is kept in that tab's `sessionStorage`. Beside them is the browser's device id, 16 random bytes from `crypto.getRandomValues`, the same for every person on that browser (`04-api.md`, section 3.2). Nothing is kept in a cookie: the API takes bearer tokens only, so another site cannot make a request in a person's name.
- **What signing out removes.** Signing a person out of a browser revokes their token (`POST /auth/logout`), then removes their entry and everything the browser kept for them, which is kept under a key that names them. A token the server refuses (`401`), as when the device was signed out from elsewhere, is removed the same way, and the page says why. The device id stays.
- **The page's own security.** Every response of the web interface carries `Content-Security-Policy: default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' https://image.tmdb.org; font-src 'self'; connect-src 'self'; manifest-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'`, with `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY` and `Referrer-Policy: no-referrer`. No script runs but the page's own files: no inline script, no script from elsewhere, no `eval`. No style applies but its own files: the components' styles are built into them, and Svelte sets a style that changes through the page's style object, which the policy allows. Since a token in `localStorage` can be read by any script the page runs, this policy is what keeps every other script out. Checked in the same Chrome on the same plain-HTTP address: the page reports no violation of it.
- **Text is never markup.** A file's name, a title, a person's name, a provider's text and anything else from the server or from a person is put into the page as text, which Svelte escapes, and never as HTML. `npm run check` refuses `{@html}`, `innerHTML` and the like in the web interface's source.
- **The one other host** a page loads anything from is TMDB's image server, `https://image.tmdb.org`, for the posters of candidates in a match by hand (`04-api.md`, section 8.4), and for pictures only. `Referrer-Policy: no-referrer` keeps the server's address out of those requests. A poster that does not load leaves a plain tile. In a development build that talks to a stand-in for TMDB (section 12), the stand-in's host takes its place in the policy, and the API's posters point there.
- Wrong tries are limited: sign-ins, setup codes, pairing codes (P7).
- **A request's body has a limit** (D75; `04-api.md`, section 1). The calls that need no token, sign-in, the first run and the start and poll of a pairing, read 4 KiB at most, since anyone who can reach the port can send them; every other call 64 KiB, and Undo 512 KiB. A larger body is `413 too_large`, refused without being read when its length was announced. A `DELETE` takes no body. Checked in `internal/api/renames_test.go`, with the length announced and without.
- **Behind a reverse proxy on the same machine** every request arrives from the proxy, at a loopback address. Limits kept by address, on wrong tries and on pairings started, are then shared by everyone the proxy passes on: stricter, never looser. No limit is ever keyed on `Forwarded` or `X-Forwarded-For`, which any client can write. The local admin token is refused on a request that carries either header, since a proxy passed it on and it may come from anywhere. On a request without them, as from a proxy that adds neither, the token's secrecy alone protects it: it is readable by the server's own user only.
- Tokens are 32 random bytes, sent as `rn_` and 43 base-62 characters. Only their SHA-256 is stored. They are per device and can be revoked.
- **A token has a scope** (D62; `04-api.md`, section 3.2). A sign-in with a password gives a `full` token, which does what its person may. A paired device gets a `playback` token unless its approver, from a `full` token, asks for more: it browses and plays, and takes no call of administration, whoever its person is. So the TV that an admin let in as themselves cannot manage the server, and no token gives out more than it holds: a `playback` token lets a device in as its own person and as `playback` only. A scope that the server does not know is read as `playback`, and a row written without one gets `playback` (`03-data-model.md`, section 4). A person's own change of password can sign their other devices out in the same step (`04-api.md`, section 3.5). That step also takes back every pairing approved as them that no device has collected: otherwise whoever holds a token that is about to be signed out approves a code for a device of their own, leaves it waiting, and collects a new token after the sign-out.
- **A token ends no sign-in that holds more than it does.** D62 gives a `playback` token a person's own settings, and says that no token gives out more than it holds. Signing a device out gives nothing out, and D62 does not speak of it. It does weigh the device a `playback` token sits on as the most shared one in the house. Left open, anyone at the living-room TV signs an admin's laptop and phone out, with no password, and an admin who signs in by pairing only loses their last `full` token that way, and gets one back only from another admin or from the server's own shell (section 6). So the rule is read both ways. From a `playback` token a person signs out that device and their other `playback` devices, and a `full` one is refused with `playback_only` (`04-api.md`, section 3.5). A `full` token signs out either kind. So does a change of password that signs the others out, from either scope: it needs the current password, and the password is what a `full` token is given for. This takes little from a person: with only a `playback` device at hand they sign a `full` one out by signing in with their password, or by changing it, and an admin signs out anyone's device (`04-api.md`, section 8.6).
- **A device's token never travels in an address** (D62). An address is written down where a header is not: in a reverse proxy's access log, in a player's own log, in a list of what was opened lately [not checked for any one program]. A player that cannot send a header puts a media token in `?t=`, and nothing else is taken there: a device's token in an address is refused, also beside a good header, so that a client that still sends one learns it at once. A media token reads media, the `GET` calls under `/files/{id}/`, for twelve hours, and does nothing else: what an address in a log gives away is the playing of files for the rest of those hours, or until that device is signed out, and never an account.
- **How a media token is made.** It is `rm_` and 64 characters: the id of its device's token, the time it ends, and an HMAC-SHA-256 over both and over the hash that the device's token is stored as, under a 32-byte random key. The server stores nothing for one, and giving one writes nothing. A request that carries one is checked against the device's row: the token ends when that row goes, as it does at a sign-out, and an id that a database put back from a copy has given to another token takes none of the media tokens made before, since that token's hash is another. The key is the file `media.key` in the data directory, readable by the server's own user only, and not a row: a copy of the database signs nothing, the file without the database signs nothing either, and a media token lasts through a restart.
- **Where a token is read.** Three wrappers in `internal/api/auth.go` are the only code that takes a token from a request: `signedIn` for a signed-in person, `media` for the media calls, and `admin` for administration. The two pairing calls that the local admin token also makes go through the first or the third, by the token they are sent. A handler is given who called and never reads a token, except the one that signs a media token over its own. A test walks every route, the ones a later stage builds too, with each kind of token: a route without a line that says who it takes fails it, a route under `/admin` must refuse a `playback` token, and a `GET` call under `/files/{id}/` is a media call or the test fails.
- **The web interface puts no media address in a page.** Its pictures come from `GET /img`, which takes no token, and every other request is a `fetch` with the header, so it asks for no media token. Playing in a browser asks for its streams the same way (`04-api.md`, section 7.9). A page that one day needs a media address in the page itself, as a link that downloads a file would be, asks for a media token then, keeps it in memory only, and asks again when it has ended.
- Passwords: PBKDF2 with SHA-256, a 16-byte random salt and an iteration count stored with the hash. New hashes use 600,000 iterations: one took 117 ms in the development sandbox. A wrong name takes as long to refuse as a wrong password.
- URLs carry ids, never paths. A path from the database is joined to its root and checked to be inside it before any open, and the check follows every link on the way (D78). A file reached through a link is read only when where it really is lies inside its library folder, or `RUNNEL_FOLLOW_LINKS` is on; a file whose real place is in the data directory is never read through a library. The same rule is applied by the scan, which does not index such a link, and by each function of `internal/db` that hands back a path to open. Between the check and the open there is a gap that a link put there in between would pass through: the media is meant to be mounted read-only for the server's user, which leaves it to whoever else can write there. Checked in `internal/contain`, `internal/db` and `internal/api`, with links to files outside the folder and into the data directory.
- **A child gets none of the server's settings.** ffmpeg and ffprobe are started with the server's environment without the `RUNNEL_` variables, one of which can be the metadata key. They have no use for them. They run as the server's user all the same, so this keeps the key out of what a child logs or dumps, and is no wall against a child that is taken over.
- The service runs as its own user, with the media mounted read-only and membership of the group that owns the render device.

## 11. Running it

The systemd unit is `deploy/runnel.service`. It says, in its comments, how to install it. `systemd-analyze verify` accepts it. From stage 5, `deploy/install.sh` installs a release that way, updates it and removes it (D46; section 11.1), and a container is the second way (D57; section 11.2). The server never replaces its own binary (D47).

```ini
[Unit]
Description=Runnel media server
Documentation=https://github.com/gureetk/runnel/tree/main/docs
After=network-online.target
Wants=network-online.target

[Service]
User=runnel
Group=runnel
# For the GPU, from stage 3. Both groups must exist.
SupplementaryGroups=render video
Environment=RUNNEL_DATA=/var/lib/runnel
Environment=GOMEMLIMIT=64MiB
ExecStart=/usr/local/bin/runnel serve
Restart=on-failure
StateDirectory=runnel
StateDirectoryMode=0700
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=read-only
ReadWritePaths=/var/lib/runnel
PrivateTmp=true

[Install]
WantedBy=multi-user.target
```

`StateDirectory` makes the data directory, owned by the service's user. `ProtectHome=read-only` leaves media under `/home` readable and makes it unwritable.

- The media paths must be readable by the `runnel` user. Nothing needs to be writable outside the data directory.
- In a container: section 11.2.
- It can run beside Jellyfin on the same files for as long as wanted. It listens on its own port and writes nothing they share.

### 11.1 The install script

`deploy/install.sh` (D46) installs a release as the unit's comments describe, updates it, and removes it. Each release carries it beside the binary, the unit and `SHA256SUMS`, which lists it too (section 12). It is a bash script for any distribution with systemd that the static build runs on. Run as root, or as someone who may use `sudo`, which it calls for each step that needs root.

```sh
bash install.sh                  # install the newest full release, or update to it
bash install.sh --pre            # the newest release, a pre-release when it is newer
bash install.sh --tag v0.4.0     # that release
bash install.sh --source [REF]   # build REF from the repository instead (main by default)
bash install.sh --fresh          # move the data directory aside first, then install
bash install.sh --remove         # stop the service and remove what the script installed
```

`--ffprobe PATH` names the ffprobe to use, with the ffmpeg beside it; without it the script keeps the one it set before, or finds one on `PATH`. `--yes` answers its questions, for `--fresh` and `--remove`.

- **Which release** (D66). Without a flag, the newest full release; a pre-release only while no full release is published, and then the newest of them. `--pre` takes the newest of all, which is a pre-release when one is newer than every full release. The list is the update check's (section 12.1), from `GET https://api.github.com/repos/gureetk/runnel/releases?per_page=100`: drafts left out, ordered by Semantic Versioning's precedence. A pre-release is what section 12.1 calls one: a tag with a `-` part (a hyphen in build metadata, after `+`, does not make one), or a release GitHub marks as one. Files come from `https://github.com/gureetk/runnel/releases/download/<tag>/`. A run that names no release (no `--tag`) never goes back to an older one than is installed: where the installed version is a pre-release newer than the newest full release, it stops with nothing changed and says to run it with `--pre` to follow pre-releases, or with `--tag` to go back, since an older server refuses a database a newer one has migrated (`03-data-model.md`, section 7). `--pre` does not go with `--tag` or `--source`. `RUNNEL_RELEASES`, `RUNNEL_DOWNLOADS` and `RUNNEL_SOURCE`, the repository `--source` clones, name other addresses for these, for the script's tests and for a mirror.
- **What it checks before it writes anything.** That it runs on Linux under systemd (`/run/systemd/system` is there). That `curl` is there, which both ways use: a release is downloaded with it, and the new server is asked with it whether it started. For a release: that the machine is `x86_64`, the one build there is, and that `sha256sum` is there; that the tag exists; that the binary, the unit and `SHA256SUMS` download, and that the first two match `SHA256SUMS`. For `--source`: `git`, Go of `go.mod`'s version or newer, a C compiler (`cc`), and Node of `web/.node-version`'s version or newer with npm, for the web interface (without Node and npm it builds a binary without the web interface and says so). Then for both: that the new binary runs on this machine and gives the version expected (`runnel version`); and that no other program listens on the server's port, 8610 or the one a drop-in sets with `RUNNEL_LISTEN`, unless it is Runnel's own service. A check that fails stops the script with the reason, and nothing is changed.
- **What it writes.** The system user and group `runnel`, when they are not there. The binary, `/usr/local/bin/runnel`. The unit, `/etc/systemd/system/runnel.service`, from the release. Two drop-ins of its own in `runnel.service.d/`: `install-ffmpeg.conf`, the ffprobe and ffmpeg found, and `install-groups.conf`, which is written where the `render` or the `video` group is missing, since the unit names both and a group the machine lacks is a start that fails (`systemd.exec(5)`, exit status 216): it empties `SupplementaryGroups` and names the groups that are there, `video` alone, `render` alone, or none. Other drop-ins, which an admin writes, it reads and never changes. The data directory is made by systemd (`StateDirectory`), as for any start of the unit.
- **How it updates a running service.** The new binary is written beside the old one and renamed over it, so the running server keeps the file it started from. The unit and its two drop-ins are replaced, systemd reloads them, and the service restarts: the old server stops as on any SIGTERM (section 5), and the new one migrates the database when its schema is older, copying it first into `backup/` (`03-data-model.md`, section 7). The data directory is kept. The script waits up to 30 seconds for `GET /api/v1/server` to give the new version, at the address the server listens on (`127.0.0.1` when that is every address), then says "Runnel is updated from v0.4.0 to v0.4.1, and running." If the new server does not start, it shows the service's status and its last log lines and stops there. It does not put the old binary back, since the new one may have migrated the database; the release before stays on GitHub, and `backup/` holds the copy.
- **The first install** also enables the service at boot (`systemctl enable --now`), as the unit's comments do. An update leaves that as it was, and starts a service that was stopped. When there was no data directory before, or `--fresh` moved it aside, the script ends with the address to open and the setup code, from `runnel setup-code` run as the user `runnel` (`runuser`).
- **What it never touches.** The media, and any folder a library names. The data directory, except that `--fresh` moves it aside to `/var/lib/runnel.old-<YYYYMMDD-HHMMSS>`; the script never deletes it. Drop-ins it did not write. Other services, the firewall, and any file not named above. It sends nothing of the server's to GitHub: the requests are curl's, for a list and for files.
- **Removing.** `--remove` asks first, then stops and disables the service and removes the binary, the unit, its two drop-ins (and the drop-in folder when it is left empty) and the user `runnel`. It keeps the data directory, and says where it is and how to delete it.
- **From source.** `--source REF` clones the repository into `~/.cache/runnel-src`, or fetches into it, checks out the branch, tag or commit, builds the web interface and then the binary as section 12 does, with `git describe --tags` as the version, and installs it with the repository's unit. Nothing is downloaded from a release. Before the web interface is built, or left out, everything an earlier build left in `internal/web/dist` is removed except its `README.md`, which the repository holds and which the server's `//go:embed dist` needs (section 12): a build without Node has a server without a web interface, and a clone that is still clean.
- **Tested without a real systemd.** `deploy/install_test.go` runs the script with `RUNNEL_INSTALL_ROOT`, a folder the paths above are made under, which only tests set. On `PATH` it puts stand-ins for `systemctl`, `useradd`, `userdel`, `getent`, `id`, `sudo` and `runuser` that keep their state in that folder. The stand-in for `systemctl` starts the installed binary for real, with the data directory under the folder and a port of the test's. A stand-in for GitHub serves four releases built by the test, `v0.4.0`, `v0.4.1` and two pre-releases of `v0.4.2`, in lists of its own, and `--source` clones a repository the test makes of the working tree (`RUNNEL_SOURCE`). The tests cover:
  - a first install, with the setup code;
  - an update to the newest by the same command, with a person made before it still there after; the same command again; and a stopped service, started;
  - a download that does not match `SHA256SUMS`, on a first install and on an update, which changes nothing;
  - a tag that is not a release;
  - another program on the port;
  - no systemd;
  - each of the `render` and `video` groups missing, both missing, and both there, with the groups the service started with read back from the stand-in for `systemctl`, and the drop-in taken away when the second group arrives;
  - `--ffprobe`, with the ffmpeg beside it, kept by the next run;
  - `--fresh`, which asks;
  - `--remove`, which asks and keeps the data, and the drop-in folder kept while an admin's drop-in is in it;
  - an admin's own drop-in, left as it was;
  - every file outside what the script writes, unchanged;
  - the newest release, from lists in many orders: Semantic Versioning's own example of precedence, numbers of more than one digit, pre-releases, build metadata, drafts, tags of other forms, and lists with none that counts; for each, what a plain run chooses and what `--pre` does, with a stable release and a newer pre-release, with pre-releases only, and with GitHub's own mark on a tag that has no suffix. The stand-in for GitHub names its fields in an order of its own, and a release's notes that quote JSON do not count;
  - installs from such lists, with four releases built by the test: a plain install takes the stable release when a newer pre-release is published, `--pre` updates to the pre-release, a plain run then stops and changes nothing, `--tag` goes back, and with only pre-releases published a plain install takes the newest;
  - `--source`, from a repository the test makes of the working tree, on a machine without Node and npm: the build and the start, `internal/web/dist/README.md` kept, the clone left clean, and what an earlier build left in that folder removed;
  - `curl` missing, for `--source` and for a release: the script stops before it builds or writes anything.

  A real systemd, a clone from GitHub, the web interface's build with Node (it fetches from npm's registry; run once by hand in a development sandbox, in no test) and `x86_64` downloads from GitHub are run on a machine with systemd for exit criterion 6. That an empty `SupplementaryGroups=` followed by one with a group names that group alone, and that a group the machine lacks fails the start, is read in `systemd.exec(5)` (the systemd repository's `man/systemd.exec.xml`, read on 4 December 2026) and is built into the stand-in for `systemctl` from it: no real systemd ran it.

### 11.2 The container

D57, from stage 5. `deploy/Dockerfile` is the image's recipe and `deploy/compose.yaml` runs it. The release workflow publishes the image with each release (section 12). What Docker and Compose do was read on 3 December 2026 in Docker's documentation (the repositories `docker/docs` and `moby/buildkit`), and what Alpine packages in its `aports` repository, branch `3.24-stable`. Alpine 3.25 had a branch there, but no image on Docker Hub yet, when CI first built the image (4 December 2026). What the sandbox ran is said where it is used.

- **The image.** `ghcr.io/gureetk/runnel`, for `linux/amd64`, on Alpine 3.24. It holds the release's static binary, and from Alpine: `ffmpeg` and `ffprobe` (8.1, built with VA-API), Intel's VA-API driver `intel-media-driver` (iHD, D50; Alpine builds it for `x86_64` only) and `tzdata`. Nothing else is added: no shell tools beyond Alpine's own, no `curl`. A machine with another GPU can build an image of its own `FROM` this one, with its driver added; that is untested.
- **Its tags.** Each release's tag, such as `v0.4.0` or `v0.4.0-rc.1`. `latest` is the newest release that is not a pre-release, so a pre-release is run by naming its tag.
- **The user.** The server runs as `runnel`, uid and gid 8610, not as root. Its environment is the unit's (`RUNNEL_DATA=/var/lib/runnel`, `GOMEMLIMIT=64MiB`) and `RUNNEL_INSTALL=container`.
- **Where the data lives.** `/var/lib/runnel`, a volume. The compose file names one, `runnel-data`, by that name whatever folder the compose file is in. A new, empty named volume is filled from the image's folder: Docker's documentation says its content is copied; in the sandbox's Docker 29.9.3 the volume's root also took the folder's owner and mode, `8610:8610` and `0700` (3 December 2026). A folder of the machine's mounted there instead must belong to uid 8610 first: `chown 8610:8610 FOLDER`.
- **The media** is mounted read-only, each folder at the same path as on the machine, so that a library's folders, the parse report and an import's path pairs read the same inside the container and out. It must be readable by uid 8610: by its owner's permissions for others, or by a group added with `group_add`.
- **The GPU.** The render device is passed in with Compose's `devices`, `HOST_PATH:CONTAINER_PATH`, and the group that owns it on the machine is added by number with `group_add`, since the container's own group names do not match the machine's: `stat -c %g /dev/dri/renderD128` prints it. Root opens a device whatever group owns it, and another user only with that group: run in the sandbox's Docker on 28 November 2026 and again for this user on 3 December, with a device node of mode `0660` (`runnel doctor` said "cannot open" without the group and "can open" with it). The compose file has these lines, commented out, for a machine with a GPU.
- **The network.** The compose file uses the host's network: the server listens on the machine's port 8610, reaches TMDB and GitHub as the machine does, and, from stage 6, apps on the local network can find it, which multicast needs. With Compose's `ports` instead, the address is typed.
- **Locked down.** The compose file makes the container's own files read-only, with `/tmp` in memory, drops every capability, and sets `no-new-privileges`. In the sandbox, with a stand-in for Alpine made from its own programs (no registry is reachable there), the server scanned and probed a library, transcoded a file and ran `runnel doctor` that way, and wrote nothing outside the volume (3 December 2026).
- **Time.** `TZ`, such as `Europe/Paris`, sets the server's local time: the nightly scan's hour, 4 o'clock, and the day that Home's Recently added counts from. Go reads it from `tzdata`'s files (`time/zoneinfo_unix.go`, Go 1.24.7). Without it the time is UTC.
- **The subcommands** run in the container as its user: `docker exec runnel runnel user add NAME`. The setup code: `docker exec runnel runnel setup-code`.
- **Updating.** Start the container again from the newer image: with the compose file, `docker compose pull` and `docker compose up -d`, or a newer tag in `RUNNEL_VERSION` and `docker compose up -d`. The volume is kept; the new server migrates the database as after the install script (section 11.1), copying it into `backup/` first, and the image before stays on the registry. The server never pulls or swaps an image itself (D47). The notice of a newer release says so, from `RUNNEL_INSTALL` (`04-api.md`, section 8.8).
- **Building it.** The release workflow builds the image from the binary it has just built and tested, with the Dockerfile beside it, and starts it once before it publishes (section 12). To build one from a release, the release's `runnel-linux-amd64`, checked against `SHA256SUMS`, goes beside the Dockerfile.

## 12. Building and releasing

- `CGO_ENABLED=1 go build -tags sqlite_fts5 -trimpath -ldflags "-s -w -X main.version=<tag>" ./cmd/runnel`
- The prototype's stripped binary was 7.4 MB. A clean build took 66 s including one compile of SQLite's C source, and a rebuild after a one-line change 0.6 s.
- From stage 5 the web interface is built first: in `web/`, `npm ci --ignore-scripts` and `npm run build`, with Node 22.18 or newer (`web/.node-version`). It writes `internal/web/dist`, which `internal/web` embeds; `go build` after it makes a binary that serves it.
- **Without Node.** `internal/web/dist` holds one file in the repository, its `README.md`, so `go build`, `go vet` and `go test` work in a tree where the web interface was not built. Such a binary serves the whole API, logs at start that it has no web interface, and answers the web interface's addresses with a short page that says how to build it. The test that checks the embedded build skips there.
- CI builds the web interface before the Go steps, on every pull request: `npm ci --ignore-scripts`, `npm run check` (types, accessibility warnings, licence lines, and no text put in as HTML), `npm test`, `npm run build` and `npm run size`. So its tests and its binary carry the web interface. The release workflow does the same before it tests and builds the release. `actions/setup-node` reads the Node version from `web/.node-version` (checked in its documentation at version 7, 29 November 2026).
- The web interface adds about 200 KiB to the binary: 171 KiB of embedded files in the spike, most of it the PNG icons and the typeface.
- **A development build that talks to a stand-in for TMDB.** TMDB's addresses are fixed in the code, and no setting, variable or call changes them, so a release only ever talks to TMDB. To check what needs metadata without a real key, such as the web interface's first run, its key step and its review pages, a development build names a stand-in when it is linked: `go build -tags sqlite_fts5 -ldflags "-X main.providerStandIn=http://127.0.0.1:18900" ./cmd/runnel`. The address is an `http` or `https` origin with no path. The build then asks the stand-in for the API under `/3` and for pictures under `/t/p/`, as TMDB has them, gives the stand-in's posters to a match by hand, and lets the web interface load pictures from that host in place of TMDB's (section 10). It says so in its log at start, at warning level, and in a second line of `runnel version`. The stand-in is whatever answers in TMDB's shape: the tests' own, `internal/meta/tmdb/standin`, serves a test, and a check runs one of its own. The linker sets such a variable only when it is declared without an initializer or with a constant string (`go doc cmd/link`, Go 1.24.7, checked 29 November 2026), and the release workflow passes only `main.version`.
- Releases are tags. Pushing a tag `v…` runs `.github/workflows/release.yml`. It runs the tests and builds `linux/amd64` linked statically against musl, so that the binary runs whatever C library the distribution has: `CC=musl-gcc`, with `-linkmode external -extldflags -static` added to `-ldflags`. It checks that the binary is static, that it has no program interpreter (`readelf -lW`), so that a build that fell back to the C library of the runner fails the release instead of shipping; the check was tried on a dynamic and on a static build of the server in the sandbox, not in the workflow itself. It starts the binary once and checks that `GET /server` gives the tag as the version. Then it attaches `runnel-linux-amd64`, the unit, `deploy/install.sh` as `install.sh` (D46; section 11.1) and `SHA256SUMS`, which lists the other three, to a GitHub release. A tag with a suffix, such as `v0.1.0-rc.1`, is published as a pre-release. From stage 5 it also builds the image (section 11.2) from that binary, starts it, checks the version, the user and `runnel doctor` in it, and pushes it to `ghcr.io/gureetk/runnel` with the tag, and as `latest` when the tag has no suffix, before it creates the release, so that a release is seen only with its image. It logs in to the registry with the workflow's own token, which the job is given `packages: write` for; GitHub's documentation says that a package a workflow creates this way takes the repository's visibility, public here, and is linked to it by the image's `org.opencontainers.image.source` label (`github/docs`, "Publishing and installing a package with GitHub Actions" and "Configuring a package's access control and visibility", read on 3 December 2026). Should the package be private all the same, only the repository's owner can make it public, in the package's settings. A pull request that changes the workflow, the Dockerfile or the compose file runs all of it except the publishing.
- In the sandbox the static build is the lighter one. Idle after the first index and probe of 3,166 generated files, it held 14.5 MB against 17.8 MB for the dynamic build, with peaks of 18.1 MB and 20.9 MB (20 November 2026). The whole test suite passes built that way. Its C library is musl, which the server's handing back of the C library's memory leaves alone (section 8, D74): at rest after six whole syncs of 20,000 items it held 22.5 to 23.3 MiB, and the dynamic build, with D74, 24.8 to 26.0 MiB (5 December 2026).

### 12.1 The update check

D47, from stage 5: one goroutine (section 5), off with `RUNNEL_UPDATE_CHECK=off` (section 6). What GitHub's documentation says of the request was read on 3 December 2026 in the repository it is published from, `github/docs`: "Getting started with the REST API", "Rate limits for the REST API", "API versions", and the description of "List releases" in its REST data.

- **The request.** `GET https://api.github.com/repos/gureetk/runnel/releases?per_page=100`, without a key, with three headers: `Accept: application/vnd.github+json`, which GitHub's documentation asks for; `X-GitHub-Api-Version: 2026-03-10`, the newer of the two versions GitHub serves (a request without one gets the oldest still supported, so it would change under the server as versions are retired); and `User-Agent: runnel`. GitHub rejects a request without a `User-Agent` and asks for the application's name in it: `runnel` names the program, the same from every server, with no version and nothing of the machine. Nothing else of the server's own is sent: no cookie, no key. Go's client adds `Accept-Encoding: gzip`, as it does to every request. GitHub sees the address the request comes from, as with any request (D47). A proxy named by `HTTPS_PROXY` is used, as for TMDB.
- **What GitHub says of it.** The list holds the published releases (drafts only for those who can push to the repository), at most 100 a page. The documentation does not say in which order they come, so the server orders them itself. Requests without a key may be 60 an hour from one address. A request beyond a limit gets `403` or `429`: with `x-ratelimit-remaining: 0`, wait until `x-ratelimit-reset` (seconds since 1970, UTC); with `retry-after`, that many seconds.
- **When.** Five minutes after the server starts, then every 24 hours. A failed check is tried again after an hour, or after the wait GitHub asked for when that is longer. The last good answer is kept, in memory only: after a restart there is none until the first check.
- **Which releases count.** Tags of Semantic Versioning 2.0.0's form with a `v` before it: `vMAJOR.MINOR.PATCH`, a pre-release after `-`, build metadata after `+`. Other tags are left out. A pre-release is a tag with a `-` part or a release GitHub marks as one. Drafts are left out. On a pre-release, and on a build that is not a release, the newest of all counts; on a release, the newest release, pre-releases left out.
- **How versions are ordered.** By Semantic Versioning's precedence (section 11 of its specification, read on 3 December 2026 in its repository, `semver/semver`): major, minor and patch compared as numbers; a pre-release before the release of the same numbers; two pre-releases compared one dot-separated identifier at a time, numbers as numbers and before words, words in ASCII order, and more identifiers after fewer when the rest are equal; build metadata left out. So `v0.4.0-rc.1 < v0.4.0-rc.2 < v0.4.0-rc.10 < v0.4.0 < v0.4.1 < v0.10.0`.
- **The version compared** is the one the binary was linked with (`-X main.version`), which a release's workflow sets to its tag (section 12). A build that is not a release, `dev` or a version that does not parse, has no order against the releases: `newer` is null, and the newest is given all the same.
- **The link** to a release is made from its tag, `https://github.com/gureetk/runnel/releases/tag/<tag>`, never taken from the answer.
- **Testing.** The checker is given the address it asks in place of `https://api.github.com`. The tests give it a stand-in for GitHub, an `httptest` server that checks the request's headers and answers with a list in no order, with a draft, pre-releases, tags that do not parse, a failure, and each kind of limit. With `RUNNEL_UPDATE_CHECK=off` no check is started: a running server's stand-in gets no request, and `GET /admin/update` says `check: false`. A development build names a stand-in when it is linked, as for TMDB: `-X main.releasesStandIn=http://127.0.0.1:18901`, and asks it two seconds after the start rather than five minutes, so that a check of the pages need not wait. A release only talks to GitHub.
- **Untested without a key.** In the development sandbox every request to GitHub passes through a proxy that signs it in, so the limit without a key was not seen there. Through it, a request with these three headers got `200` and the repository's releases, newest first, with `X-GitHub-Api-Version-Selected: 2026-03-10` (3 December 2026).

## 13. Testing

| Layer | What | How |
|---|---|---|
| Unit | Name parsing | A table of names and expected results in `internal/parse/testdata`. Every real name that parses wrong is added to it, anonymised. |
| Unit | ffmpeg arguments | Golden tests: a request in, an argument array out. |
| Unit | Progress rules, match scoring, cursors | Table tests. |
| Database | Migrations and every query | Against a temporary database with sample rows. The queries in `03-data-model.md` are the starting set. |
| API | Every endpoint | `net/http/httptest` against a temporary database and a temporary library. A test holds the routes to the endpoints that `04-api.md` names, with those of later stages listed by stage. |
| Integration | Scan, probe, range requests, a piped transcode's first packet | Tiny media files generated with ffmpeg's test sources in CI. Software codecs only. |
| The binary | `serve` and the subcommands, as they ship | A test builds `runnel` and runs `serve`, `user add`, `library add`, `scan` and `report` as processes of their own, on a library made with ffmpeg, checking their output and exit statuses and that SIGTERM stops the server. |
| Hardware | Encoders, timings, memory | By hand on real hardware, with the checklist in `05-playback.md`, section 12. CI has no GPU. |
| Web | The web interface | Unit tests for its logic, on Node's own test runner (`npm test`); `npm run check` for types, accessibility warnings and the rules of section 10; Go tests of the handler that serves it, of the addresses it answers and of the embedded build. Its pages are checked in a headless browser in a development sandbox, against a test server, as each stage's criteria need; from stage 7 the player too. |

CI runs `gofmt`, `go vet`, the tests and a build on every pull request, all with cgo and the `sqlite_fts5` tag, as `CLAUDE.md` gives them. It installs ffmpeg for the integration tests, and sets `RUNNEL_TEST_REQUIRE_FFMPEG`, so that a test that needs ffmpeg fails there instead of skipping.

The rigs that produced the numbers in the research notes are not in the repository (D28). The repository's tests are written for it.
