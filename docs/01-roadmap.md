# Roadmap

The stages in which the server and its clients get built, what each one must prove before it is done, and why they are in this order. Durations are rough guesses for evenings and weekends, and exist only for the server stages. The client stages cannot be estimated before they are designed and before it is decided what they are built with.

Nothing here is to be started until it is asked for.

**Revised, 20 November 2026,** after the design review (`11-design-review.md`, D29 to D37): the designs exist, their asks are in `04-api.md` and `03-data-model.md`, and the stages below say where each new piece lands. Revised again the same day after the research that closed the planning: the licence (D38), how a browser is fed (D39, D40), what the clients are built with (D41 to D44), and discovery (P6). Revised on 21 November 2026: installing and updating join stage 5 (D46, D47). Revised again the same day: a stage may start once the stage before it is built, and is done only when its checks have run on real hardware (D48, section 15). Revised on 29 November 2026: the design documents stay outside the repository, and the second pull request of stage 0 is dropped (D55). Revised on 4 December 2026: a hardening pass comes between stages 5 and 6 (section 7a; D59 to D69), stage 6 waits for it and for the checks on real hardware (D70), and stages 6 to 10 gain what the pass leaves to them. Revised on 28 December 2026: the desktop apps come before the phone and tablet apps, and the two stages swap their numbers (D98). Revised again the same day: the TV app's build of mpv is named (D100), stage 6 does not wait for the decoding test (D101), and the app is written from scratch (D102).

## 1. Order

```
Design    done, from 10-clients.md ─────────────────────► needed before stage 5

Server    0 prepare ─► 1 files ─► 2 library ─► 3 transcoding ─► 4 metadata ─► the hardening pass

Clients                             5 web interface ────────────────────────────────────────────► 7 web player ─► 6 TV app ─► 8 desktop apps ─► 9 phones and tablets

Later     10 polish
```

What depends on what:

- Stage 5 needs stage 2 and the web design.
- Stage 6 needs stage 3, the TV design, and artwork from stage 4 to look right. It also waits for the hardening pass and per-person library access (D99; section 7b); the local copy, sync and the player go ahead before the checks of stages 1 to 5 on real hardware (D70, D104, D106, D111, sections 7a and 8).
- Stage 7 needs stage 3. How a browser is fed is designed (D39, D40). It was built before stage 6 (D96), and keeps its number.
- Stage 8 starts with the choice of a shell (O12). Stage 9 starts with a spike (D43) and, for iOS, with O13.
- The designs for every client exist and were reviewed (D29). They are kept outside the repository (D55). No stage waits for design any more, except the iOS drawings before the iOS half of stage 9. What the web design does not draw yet, such as the two kinds of library of D49, stage 5 builds from the design system's components and writes into `18-web-interface.md`.

Why this order:

- **Transcoding is stage 3 in every case** (D22). Browsers, older phones and any player without the right decoder need it, whatever one TV can do.
- **The web interface comes first among the clients** (D25). Setup and administration are needed by everything, and it is the smallest client.
- **The hardening pass comes before the first app.** An app on a TV is the client that is updated least, and it bakes in the change feed, the playback contract and the tokens. What a second reading of the built server found wrong in those is fixed while no app depends on them (section 7a).
- **The TV app is second.** It is where most watching happens.
- **The web player is third,** and was built second (D96). Once it exists, every device with a browser can watch. The apps after it make that better. They are no longer the only way in.
- **The desktop apps are fourth,** before phones and tablets (D98). They are the web interface in a native window (D44), so they need neither the shared core nor an answer to O13.

Seven client surfaces are more work than the server. Each stage is meant to leave something usable behind.

## 2. Stage 0: decide and prepare

| Task | State |
|---|---|
| Research, measurements and server design documents | Done |
| Language: Go. API: own, not Jellyfin-compatible | Decided |
| Name: Runnel. Logo and brand files (`09-brand.md`) | Decided (D20, D21) |
| The repository, with its rules (D27, D28) | Created |
| Order of the stages and of the clients | Decided (D22, D25) |
| Check the name for collisions: GitHub, package registries, domains | To do |
| Licence | Decided: GPL-3.0-or-later (D38) |
| Design the clients, from `10-clients.md` | Done, reviewed and accepted (D29, `11-design-review.md`). iOS has its manners in words and no drawings of its own (`design/mobile.md`, section 12). |
| Fold what the designs ask of the server into `04-api.md` and `03-data-model.md` | Done, 20 November 2026 |
| Decide what the native clients and the web interface are built with | Decided (D41 to D44). Each choice has a spike at the start of its stage. The desktop shell is open (O12). |
| Design browser delivery and add it to `04-api.md` and `05-playback.md` | Done (D39, D40). Tested in Chrome only. |
| Research discovery on the local network | Done on paper (P6). The responder is prototyped at the start of stage 6. |
| Revise the remaining documents for the official clients and the design review | Done |
| First pull request: public editions of the server documents, a README, the licence, a `CLAUDE.md`, and a CI workflow that builds an empty module | Done with the pull request that added this file |
| Second pull request: the design documents, the design review and the brand files | Dropped (D55, 29 November 2026). They stay outside the repository. Each client's stage brings in what that client ships: stage 5 the web interface's style variables, brand files and typeface. |
| Tests on real hardware: software decoding on a TV (`00-start-here.md`, section 6), and the memory of one hardware transcode (`05-playback.md`, section 12, item 1) | The second ran on 27 November 2026 (section 5). The first is optional and no stage waits for it (D101). The results are kept outside the repository (D28). |

**Exit:** the licence is chosen, the designs for the web interface and the TV app exist, and the public editions of the documents are merged.

State on 20 November 2026: everything but the second pull request and the tests on real hardware. Neither blocks stage 1.

## 3. Stage 1: a server that serves files

The smallest thing that is useful and that proves the memory and scan goals on real hardware. About 2 to 3 weekends.

Build:

- The module, layout and CI from `02-architecture.md`.
- Configuration, logging, the data directory.
- Database open, pragmas, migration `0001`, the write lock, the sequence.
- `runnel user add`, password sign-in, tokens, the authentication middleware.
- `runnel library add`, roots.
- The scanner without watching: walk, compare, fingerprint, moves, missing, root availability.
- The prober and its mapping. Until the queue of stage 2, the files table is the queue: a file waits while its `probe_version` is behind, and the scanner probes two at a time after each scan and at start.
- The parser for films and episodes, and item building with titles taken from names: films, series and episodes, with every file of an item attached as part 0 without a label. Seasons, versions, parts, files that hold several episodes and absolute numbering are the full item model of stage 2.
- `GET /server`, `POST /auth/login`, `GET /libraries`, `GET /items`, `GET /items/{id}`, `GET /files/{id}/raw`. As far as stage 1 has the data: cards carry the id, type, library and folder, title, year, an episode's series and numbers, `added_at` and `seq`, and the detail adds the files with their streams and chapters. `GET /items` takes `library` and `type`, or `series`, sorted by title or in episode order, with `limit` and `cursor`. Any other parameter is refused with `400`, so that a client knows. The rest of `04-api.md`, sections 2.1, 2.2 and 4.3, arrives with stage 2.
- A report of how every file parsed, by class: `runnel report`, which reads `GET /admin/parse-report` (`04-api.md`, section 8.2). It also lists the files ffprobe could not read.
- The systemd unit: `deploy/runnel.service`.

**Exit, on real hardware with a real library:**

1. A first index and probe of the whole library completes without a failed file that Jellyfin can play.
2. A rescan with nothing changed takes under 2 s with a warm cache.
3. The server's resident memory is under 30 MB after the scan, idle.
4. A desktop plays a file with `mpv "http://<server>:8610/api/v1/files/<id>/raw?t=<media token>"`, and seeking works. The address takes a media token, from `POST /auth/media-token`, and no device's token (D62; `04-api.md`, section 3.5).
5. A renamed file keeps its id. Unmounting a root marks nothing missing.
6. The parse report has no file in the `none` class, and every file in the `guess` and `unnumbered` classes has been looked at (D51).

State on 21 November 2026: built (D48). Everything on the list is merged, and the six criteria pass in a development sandbox on generated files. None has been run on real hardware yet. That check is an open issue of the stage's milestone, and the milestone stays open until it is met.

## 4. Stage 2: a library a client can use

Everything a client needs for browsing and direct play, and the existing watch history brought over. About 3 to 4 weekends.

Do first, because stage 1 is built and not done (D48): harden the parser, which has met no real name yet. Read the shapes that a review of stage 1 found with invented names: underscores between words, a season's number after the title, decimals, the forms of a file that holds several episodes, folders that are not season folders, `E05` and `EP05` (`06-library-and-metadata.md`, section 4). Give the parse report a note on every file of an item that several files make, where their names do not tell versions or parts apart, so that a wrong number in a trusted class shows. Freeze migration `0001`, since a database made with it may exist (`03-data-model.md`, section 7). Add a test that builds the binary and runs its subcommands.

Build:

- The full item model: seasons, versions, parts, specials, files that hold several episodes, the absolute-numbering flag.
- Local artwork, scaled by ffmpeg, and `GET /img`.
- `GET /home`, `GET /search`, `GET /genres` for one library or all, the rest of `GET /items`, letters and pages by position.
- Cards as `04-api.md`, section 2.1, has them: with `available`, and with their library folder, so that a folder that is away is one record.
- Watch state: `POST /progress` with its rules, played and unplayed for one item or many, putting state back for Undo, series preferences and their reset.
- My list.
- The change sequence, tombstones, `GET /changes`, ETags.
- Pairing by code, with the code lookup, the list of devices waiting and `runnel pair approve`.
- The first run: the setup code, `runnel setup-code` and `POST /setup` (D35). The server's name as a setting (D34).
- A person's own account: devices, password, track defaults.
- Watching for changes with inotify, the nightly walk, and the walk at start.
- The background queue, with the playback gate. Probes move into it.
- `POST /files/{id}/prepare` for direct play, which holds the gate, and `GET /files/{id}`.
- Subtitle and audio files that sit next to a video (`06-library-and-metadata.md`, section 4.7), and `GET /files/{id}/external/{external_id}`.
- The Jellyfin import, dry run first.
- The admin endpoints for libraries, the folder browser, scans with their results, background work with progress, people and devices.
- `play_log`, `GET /admin/playlog` and `GET /admin/stats`.

Where one call carries data that a later stage brings, stage 2 builds the part it has data for and leaves the rest absent, or refuses it plainly:

- `POST /files/{id}/prepare` for a transcode is answered `409 unsupported` until stage 3: the server encodes nothing, and `GET /server` lists nothing to transcode, so a client does not ask.
- `GET /admin/stats` leaves out `limits` and `in_use`, which are transcoding's, until stage 3.
- `GET /admin/settings` has the server's name only until stage 4, which brings the metadata key, and `PATCH /admin/settings` refuses `tmdb_key` with `400` until then.
- `GET /items` refuses `collection` and `person` with `400` until stage 4, which brings collections and credits. Genres and ratings also come with metadata, so until then `GET /genres` and a genre's list are empty, and a sort by rating goes by title.
- An item's detail (`GET /items/{id}`) has no metadata, `credits` or `collection` until stage 4. Its `match.state` is `unmatched` and its `external_ids` are empty, unless the Jellyfin import gave it Jellyfin's provider ids: it is `matched` then, still without metadata (`06-library-and-metadata.md`, section 7). A series' `numbering` comes from its files: setting it by hand is in stage 4's match dialog, and so is mapping a running count to the provider's seasons, so until then a running count's episodes carry provisional season and episode numbers (`06-library-and-metadata.md`, section 5).

**Exit:**

1. Every endpoint of `04-api.md` is implemented and has a test, except those that belong to later stages. Stage 3: transcoding, sessions and `GET /admin/sessions` (a session is an ffmpeg child's, `05-playback.md`, section 5), `prepare` for transcodes, the encoder check. Stage 4: the metadata key, matching and review, fetching details again (`POST /admin/libraries/{id}/refresh`), collections, credits and people. Stage 5: `GET /admin/update` (`04-api.md`, section 8.8). The hardening pass: a file's attached fonts and its text subtitle tracks as files (`04-api.md`, section 7.9; D67). Stage 6, with the TV app: discovery. Stage 7: the rest of playing in a browser (section 7.9 there). Stage 10: the sidecar.
2. The import's dry run joins at least 99% of Jellyfin's films and episodes to local items by path. What is left is explained.
3. After the import, played flags and positions equal Jellyfin's for a sample of 50 items per user.
4. A copy built from `GET /changes?since=0` equals a copy built later from zero, after a day of scans and playback in between.
5. While a client browses, resident memory stays within the budget under load of `02-architecture.md`, section 8, and is under 30 MB at rest again afterwards (D68; until 4 December 2026 this read "stays under 30 MB while a client browses"). `GET /home` answers in under 20 ms on real hardware.
6. A new file dropped into a library is playable through the API within 15 seconds, without a manual scan.

State on 22 November 2026: built (D48). Everything on the list is merged, and the six criteria pass in a development sandbox, on generated files and with a stand-in Jellyfin for the import. None has been run on real hardware yet. That check is an open issue of the stage's milestone, run together with stage 1's, and the milestone stays open until it is met.

## 5. Stage 3: transcoding

The piped transcode and its warm-up, on the server, with mpv on a desktop standing in for a client. About 1 to 2 weekends. Browser delivery (`04-api.md`, section 7.9) shares this stage's argument builder. It is built at the start of stage 7, or here if there is room.

Do first, by hand: the checklist in `05-playback.md`, section 12. It settles the encoder arguments on real hardware before any code depends on them. Items 1, 2 and 9, which need the server alone, ran on 27 November 2026, and settled the arguments and D50.

Build: the argument builder with its fallback ladder, sessions, relaying, killing on disconnect, slots, the memory limit, finding out what the server can encode and checking again on request (`GET /admin/encoders`), `GET /files/{id}/transcode.mkv`, `POST /files/{id}/prepare` with tickets, and the memory of each ffmpeg child in `GET /admin/sessions`.

**Exit, on real hardware:**

1. Request to first byte sent: within 0.8 s cold.
2. With mpv on a desktop: load to first frame within 1.5 s cold, within 0.5 s after a warm-up.
3. Restarting the stream at the current position with another audio track: within 1.5 s.
4. No ffmpeg process is left one second after a player disconnects, in 20 tries.
5. A transcode with every hazard file from the test set (a subtitle track with long gaps, tens of megabytes of fonts, image-based subtitles) starts within the same limits or is listed as a known exception.
6. During a transcode the server's own memory stays within the budget under load of `02-architecture.md`, section 8, and is under 30 MB at rest again after it (D68; until 4 December 2026 this read "stays under 30 MB during a transcode"). The child's memory is measured. A figure from a development sandbox goes into `05-playback.md`, and the one from real hardware stays outside the repository (D28).

State on 27 November 2026: built (D48). Everything on the list is merged, and the six criteria pass in a development sandbox with software encoding, mpv 0.37 standing in for a client, and generated 1080p 10-bit files with the hazards of criterion 5. There is one known exception: a warm-up of the file with 30 MB of fonts holds them in the server's memory, which reached 50 MiB (`05-playback.md`, section 6). The hardening pass removed it: a warm-up carries no fonts and holds 4 MiB at most (D67). None of the criteria has run on real hardware yet. That check is an open issue of the stage's milestone, and the milestone stays open until it is met.

**Added on 8 December 2026 (D77): VP9 and AV1 as targets.** The ladder made HEVC and H.264. It now makes VP9 and AV1 too, in software with libvpx-vp9 and SVT-AV1 and on the GPU with `vp9_vaapi` and `av1_vaapi`, at 8 and 10 bits, and a client asks for them as it asks for HEVC (`04-api.md`, sections 3.1 and 7.3; `10-clients.md`, section 3, rule 16). Direct play stays first: a client asks for a transcode only for a file it cannot play as it is, unless the person set the client to always convert to one codec, a setting that is the client's and that no app has yet. It is outside the hardening pass, which is fixes and nothing new, and does not wait for it or for the checks on real hardware. Its proof, in a development sandbox, each a test in the repository: a transcode to each codec at each depth that the ffmpeg of the test has the encoder for streams a Matroska file in that codec, profile and pixel format, with the audio copied and nothing on the child's standard error; the check has twelve rows in order, and a hung encode keeps the others of its encoder from being tried; the target's default depth and its refusals are as `04-api.md`, section 7.3, says. What is left for real hardware is item 13 of `05-playback.md`, section 12: the GPU's encoders, the speed of the software ones on the server's own processors, and what real players make of the streams.

## 6. Stage 4: metadata

About 2 to 4 weekends, then a long tail of odd cases, and perhaps one more weekend for the third part (an estimate). In three parts. The first two are split because the Jellyfin import already supplies provider ids for most of the library:

1. **Fetch by known id**: the metadata key as a setting with its check (D34), the TMDB client and the provider cache, fetching films, series and seasons, artwork downloads, refresh. With them: collections, and cast and crew with people, whose photos are fetched only when a client asks (D33). This is what makes a client look right, and it is the easy half.
2. **Match what has no id**: search and score, the review list with why each item is on it, manual match and unmatch, leaving an item unmatched, the preview of a series match, then the anime profile: the offline title index, the Anime-Lists mapping, and mapping a running count to seasons.
3. **Two more kinds of library** (D49): mixed libraries, where each folder is read as a film or a series before anything is matched; grouping folders, in films, shows and mixed libraries; home-video libraries, never matched, with a frame of each video for its picture and a view by folder; changing a films or a shows library to mixed; and the migration that rebuilds `libraries` and `items` for them. Their rules are written into `03-data-model.md`, `04-api.md` and `06-library-and-metadata.md` with the code.

**Order.** The third part's mixed libraries and grouping folders are built first, with the migration, and its home videos last. Until each folder is read as the kind it is, a film in a library added as shows makes no item or a wrong one, and a library rooted a level above its titles makes one series of each category folder, so matching and the import's join by path would work on the wrong items. The parser's reading of a folder's own numbering comes first of all, since a mixed library decides by it which folders are series. The migration rebuilds `libraries` and `items` while they hold no metadata, and brings both kinds and the `video` type in one rebuild.

**Exit:**

1. Every item that came with an id has its title, overview and artwork.
2. With the Jellyfin import ignored, at least 90% of a real library's films and series match by themselves.
3. In an audit of 100 automatic matches, none is wrong. If one is, the threshold goes up until none is.
4. The series that is numbered in one running count shows the right title for every episode.
5. Everything unmatched is on the review list, is still playable, and can be fixed from the list.
6. No provider request is made twice for the same thing: a second full refresh of an unchanged library makes none.
7. A collection appears when a library holds two of its films, and goes when one is left.
8. A film's and a series' credits arrive with its details. After the whole library is matched, no person's photo has been downloaded. The first request for one fetches it.
9. In a mixed library built from generated files, every folder that holds a season folder, an `SxxEyy` token or two anchored episode numbers is a series, and every other folder is a film. The parse report names each film folder whose files look like episodes.
10. Films and series inside grouping folders, nested or not, are built as if their folders were at the top of the root, in films, shows and mixed libraries. A grouping folder makes no item.
11. A films library and a shows library changed to mixed keep every item that reads the same, with its id and watch state.
12. In a home-video library every video file is one item, titled from its name, dated, with a frame for its picture, and listed by folder. A full refresh makes no provider request for it, and none of it is on the review list.
13. A database made by stage 2 upgrades with its copy in `backup/` first, and keeps every user, token and watch state.

State on 28 November 2026: built (D48). Everything on the list is merged, and the thirteen criteria pass in a development sandbox, on generated files with invented names, with stand-ins for TMDB and for the two anime files, and with a database made by the stage 2 pre-release for criterion 13. Criteria 2 and 3 can only be shown there on near misses: the same title in two years, a sequel, a remake, a film and a series of one name, a title in another script. How many of a real library's titles match by themselves, and whether any automatic match is wrong, only a real library can say. None of the criteria has run on real hardware with a real key yet. That check is an open issue of the stage's milestone, and the milestone stays open until it is met.

Check first, when this stage is specified: how wide the provider's episode stills are. The TV's episode rows are 400 px wide (`11-design-review.md`, U5). For the third part: how Jellyfin's API lists home videos, for the import (D49): as items of type `Video`, with their play state, read in Jellyfin's source on 28 November 2026 (`06-library-and-metadata.md`, section 7).

## 7. Stage 5: the web interface

Setup, administration and browsing, in any browser, served by the server itself. No player yet.

The screens are those of `design/web.md`, which is kept outside the repository (D55). What is built, page by page, is written into `18-web-interface.md`, with what the design does not draw yet. It is built with Svelte, TypeScript and Vite, and embedded in the binary (D41). It must work on a plain-HTTP address (D45). Do first: a spike that measures the first load against the brief's aim. Done on 29 November 2026: the first load, its limit and how CI holds it are in `02-architecture.md`, section 9.1.

Installing and updating come with it:

- **The install script** (D46): `deploy/install.sh`, attached to each release. It installs, updates and removes the server as a systemd service.
- **The update check** (D47): once a day the server asks GitHub whether a newer release exists, and the web interface tells an admin, with `GET /admin/update` (`04-api.md`, section 8.8). It is on by default, and `RUNNEL_UPDATE_CHECK=off` stops it. The server never replaces its own binary: the update is the install script, or a newer image.
- **The container** (D57): `deploy/Dockerfile` and `deploy/compose.yaml`, and an image published with each release, `ghcr.io/gureetk/runnel` (`02-architecture.md`, section 11.2).

**Exit:**

1. A fresh install can be set up from the browser alone, by someone who holds the setup code and nothing else: the first person, a library chosen in the folder browser, the metadata key, a check of what the server can encode.
2. Everything the subcommands do can be done here: libraries, scans, users, devices, approving a pairing code, the review list and manual matches, the Jellyfin import with its dry-run report.
3. The library can be browsed and searched, items marked played with Undo, and films and series put on My list.
4. It works at phone width and with a keyboard alone.
5. The server's resident memory is not measurably higher for serving it.
6. A release installed with `deploy/install.sh` is updated to the next one by the same command, keeping its data, after the web interface has shown an admin that the newer release exists.
7. A release run as a container from Runnel's image with `deploy/compose.yaml` is updated to the next one by starting the container again from the newer image, keeping its data, after the web interface has shown an admin that the newer release exists and how to update a container. Inside it, `runnel doctor` can open the render device and lists the GPU's encoders, where the machine has one.

State on 4 December 2026: built (D48). Everything on the list is merged, and the seven criteria pass in a development sandbox, in a headless Chrome on a plain-HTTP address, against a server with a generated library and stand-ins for TMDB, Jellyfin and GitHub's releases: the first run from the setup code alone; every subcommand's work in the pages; browsing, played with Undo and My list; every page at 360 px and with the keyboard alone, with the names a screen reader reads; the memory with and without the pages served; an install updated by the script against stand-ins for systemd and GitHub; and a container updated from a newer image in the sandbox's Docker, on a stand-in for its base image, keeping its data. The copy of the library in the browser was measured and left out (D58). None of the criteria has run on real hardware yet: real browsers, a phone, a screen reader, a real systemd, the published image and the GPU in it. That check is an open issue of the stage's milestone, and needs two published pre-releases; the milestone stays open until it is met.

## 7a. The hardening pass

Between stages 5 and 6. Built: all twenty-one lines are merged. Fixes to the server as built, and nothing new. Five stages were built one after another, each checked against its own criteria, and before the first app was written against the server it was read again as a whole, documents and code. This is what that reading found that would lose a household's data, leave a hole open, or be baked into every app. It is numbered 7a so that the sections after it keep their numbers.

Do first: the decisions it builds from, D59 to D69 in `08-decisions.md`. Each fix follows the entry it cites. D71, D72 and D73 were written with the fixes they are for, lines 17, 10 and 6, D74 with the change that keeps line 8 inside the memory budget, and D76 with line 21.

Build, each line an issue of the milestone "Hardening pass" (number 6), with a pull request that closes it:

1. A build never deletes an item: it is marked gone and kept for 30 days, a mass change is held for an admin, and a folder that fits no rule is a title of its own on the review list (D59; #171).
2. The transcode ladder forgets a failed start: ten minutes for a rung, nothing for the last rung or for a file that could not be opened, and ten seconds for a rung to give its first output (D63; #172).
3. A transcode that ends abnormally cuts the connection, so that a player never takes it for the end of the file. A first output of a few hundred bytes followed by ffmpeg's exit is a failed start (#173).
4. A backup before every migration, each night, and on request with `runnel backup` (D65; #174).
5. The install script: a build from source without Node, the check for `curl`, the GPU's groups, and full releases by default (D66; #175).
6. An epoch on the change feed, on `GET /server` and in the `ETag`s: a new one at every start, which carries on from the one before after a clean stop, and one server to a data directory (D60, D73; #176).
7. Rules for clients older or newer than the server: the client's header, `min_client`, `api.revision`, `no_route`, a feature name for each addition, and a test that decodes as a client would (D61; #177).
8. The fields the apps need: an episode's place and `sort_title` on cards and in the feed, the file on watch state, a `play` object on a card that can be played, a total on a first sync, and the formats a library holds (#178).
9. Who loses the transcode slot: the stream stalled longest, and only when someone waits. `503 busy` says who holds it (D63; #179).
10. Warm-ups that a real Play can always replace, at most one every three seconds from a token, and a gate that a `prepare` holds for seconds and that only CPU and disk work waits at (D72; #180).
11. Fonts out of the stream: a file's attached fonts and its text subtitle tracks as files, and warm-ups that never carry fonts (D67; #181).
12. One change to the probe, so that a library is probed again once and not three times: rotation, field order, start time, the streams' flags, and the Dolby Vision profile (#182).
13. The transcode command on files that are not Matroska: the video stream the probe chose, subtitles mapped by codec, rotation, deinterlacing, and a start time that is not zero (#183).
14. The progress contract: the order of its rules, a session that goes silent, the number that orders a session's reports, a seek written at once, and the figures taken again at the stop (D64; #184).
15. Watch state through housekeeping: a file moved between a library's folders, or between libraries, keeps its item, and a library's folder can be moved to another path with nothing deleted (#185).
16. A media token for addresses, and a scope on tokens (D62; #186).
17. The parser: the words between a title and a number that mean "not an episode", and dates (D71; #187).
18. Next up and the unplayed counts: no Next up for a series whose next episode is in progress, a special is not "last played", and an episode without a number is not counted unplayed (#188).
19. Track choices remembered by more than language: the chosen track's title, channels and forced flag (#189).
20. The small changes to the API that are renames, made while no app depends on them: milliseconds in names, no body on `DELETE`, `/items/{id}/prefs`, one way to write a boolean, the season on an episode's card, a limit on a request's body, an Undo that skips what has changed since, and an `Idempotency-Key` on the marking calls (D75; #190).
21. As many transcodes at once as the machine keeps up with, when no number is set: a new one let in while every stream keeps up with real time and the memory and the processors have room, `503 busy` that says why, and a rung not blamed for a start that failed for what another transcode held, the GPU or the machine (D76; #220).

How it is built:

- Small pull requests, one for a line. A change in behaviour updates its document in the same pull request, as always.
- The first five come first: before the checks on real hardware add real libraries, and before the first pre-release of stage 5's code is tagged, which is the first to carry the install script and the image.
- Each proof below is a test in the repository, on generated files and invented names. A check made by hand along the way becomes a test too.
- Lines 1, 6, 15 and 16, where a mistake loses data or opens a hole, are read by a second reviewer before they merge.
- A migration takes the next free number when its line is merged.
- After a change to cards or to the probe (lines 8 and 12), the server's memory is measured again (`02-architecture.md`, section 8).

**Exit, in a development sandbox, each as a test in the repository:**

1. 30 film folders under `films/`, all played. A folder with one video and no year is added beside them: the 30 titles stay, and the new one is on the review list. A grouping folder taken away and brought back leaves every id and every played mark as it was. A second build changes nothing.
2. A start on a file that is not there, then one on a healthy file of the same kind: the second plays. A child that writes nothing is killed after ten seconds, and the next rung runs.
3. With ffmpeg killed mid-stream, the client sees a broken connection, not the end of the body. An ffmpeg that writes part of a header and exits, as it does for a file replaced since its probe by one whose subtitles Matroska cannot hold, answers an error, not `200` with a few hundred bytes.
4. A migration that only adds a column leaves a copy in `backup/`. `runnel backup` answers a path and a size.
5. An install from source without Node builds and starts. With one full release and a newer pre-release published, a plain install takes the full release.
6. An older copy of the database is put back and the sequence passes a client's `since`: the client is reset at its next sync. The same after a stop that was not clean. An `ETag` from before gets no `304`.
7. A decoder shaped as a client's takes an unknown `type`, an unknown field and an unknown error code without failing. A route that is not built answers `no_route`.
8. A decimal episode's card carries its place. A state written on one version of a film reads back that file. Each of Home's cards that can be played carries `play`. The server's memory is measured after.
9. With one stream paused and a second asked for, the second plays, and the first ends with an error it can resume from. With nobody waiting, a paused stream stays.
10. A Play that arrives while another file's warm-up is starting is served, not answered `503`. Ten `prepare` calls in a second start one ffmpeg. Provider fetches go on while someone browses.
11. A font is fetched once and is byte for byte the file's attachment. A warm-up of a file with 30 MB of fonts holds about 4 MiB. A replaced file has a new address.
12. Generated files with each property read back right. An unchanged library is probed again once after the upgrade, and not a second time.
13. A phone's portrait video, an interlaced file and an MP4 with text subtitles each transcode and play upright, in the generated library.
14. A `playing` report that arrives after `stopped` changes nothing. A 20-second clip watched to its end is played. A session that goes silent at 97% is played five minutes later.
15. A watched series moved to a second folder of its library has the same id and the same state. A library's folder moved to another path: nothing is deleted.
16. A device's token in an address is refused. A `playback` token is refused on every route of administration, by a test that walks the routes. A media token ends when its device signs out.
17. Names of each new shape, with invented titles, are in the parser's table, and the whole table still passes.
18. With episode 6 half watched, its series is under Continue watching only. A special watched last does not move Next up back.
19. With two English subtitle tracks, the next episode starts on the one chosen.
20. The test of the endpoints and the web interface's tests pass on the new names. An Undo after another device's report skips that item.
21. With no number set, several transcodes of generated films play at once, each let in once the one before it has streamed for 10 seconds. While a stream falls behind, or the memory has no room for another child, the next request is `503 busy` with that reason, and a paused stream gives way to it only where it holds what is lacking. With a number set, the machine is not judged and line 9's proof holds as it is. A rung that gives no output in its time while another transcode runs is not remembered, nor is one on the GPU that stops while another is on the GPU; one that stops beside software streams is.

The pass is built when the twenty-one are merged with their tests. What it changes is then checked on real hardware, in one run with what stages 1 to 5 still owe (D48), and stage 6 is not done before that run (D70, D104); its local copy, sync and player are built first, with the risks recorded in D106 and D111. The run needs the first five merged, and is best made once all twenty-one are, so that it checks the server stage 6 is written against. It gains:

- a folder that fits no rule, added to a copy of a real library;
- a transcode on the GPU through the server, which stage 3's criteria have not had yet;
- a phone's portrait video and an interlaced recording, each transcoded on the GPU's first rung, upright and progressive (`05-playback.md`, section 12, item 11);
- transcodes started one after another, with no number set, until the server refuses one: the reason it gave, whether every stream it let in kept up, what `GET /admin/sessions` said of their speed, and the server's log of what the processors had, on the GPU's rungs and on the software rung (D76);
- one run with the collector set tighter (D68);
- the time a request takes from a TV to the server, measured after stage 6's local copy and sync are built (D106);
- the upgrade of a database made by the stage 2 pre-release, with its copy in `backup/`: stage 4's criterion 13, on a real database;
- an ffmpeg child killed for its memory, with a player attached;
- a playback's start timed while a library's first fetch is under way, beside one with nothing in the background (D72).
- VP9 and AV1, on the GPU where its encoders exist and in software: `runnel doctor` for which rows work, a transcode of each with its speed, its time to the first output and its child's memory, and a real player on each (`05-playback.md`, section 12, item 13; D77).

State on 4 December 2026: the decisions are written (D59 to D71), and the milestone holds an issue for each line.

## 7b. Library access per person

Before stage 6, numbered 7b so that the sections after it keep their numbers (D99). An admin chooses whether each non-admin person sees all libraries (including libraries added later) or a picked list; admins always see every library.

Build:

- Schema (`0017_library_access.sql`): `users.all_libraries` (default 1), `user_libraries(user_id, library_id)` and `users.access_gen` (default 0).
- One access rule in `internal/db`, loaded with the person on every device and media token lookup, failing closed on its empty value, and enforced across every library, item, search, genre, person, media, prepare, progress, played, list, preference and `/changes` path, including files whose library differs from their item's while a build has not caught up.
- Per-person change-feed epochs (`<server epoch>.<access_gen>` when `access_gen > 0`) so gaining a library, changing admin visibility or an item moving out of a limited person's libraries triggers a clean `reset`, while clean restarts keep carrying on and untouched accounts are not reset.
- Admin API (`GET /admin/users`, `POST /admin/users`, `PATCH /admin/users/{id}`) with a `libraries` field (`null` for all, or a list of library ids), stopping active transcodes, stream copies and warm-ups for files a person can no longer see.
- Web interface: a Libraries column and picker in Server → People and Add a person, admin notice without a control, and an honest empty state on Home and Libraries for a person with no shared libraries.

**Exit, in a development sandbox, each as a test in the repository:**

1. A test walks every route as a limited person with one visible and one hidden library, fails on any route it has no line for, and finds no hidden title or hidden library, item or file id in any answer.
2. Every write to a hidden item is refused and changes nothing; a media token issued before access was taken away no longer reaches the file; a cross-library file is hidden from an item's files and card `play`.
3. A new library is visible to a person on all libraries and hidden from one on a picked list.
4. On `/changes`, losing a library, gaining a library, a multi-page sync after a reset, a clean restart between syncs and an item moving between libraries all leave the client's copy matching the server.
5. An upgrade from an earlier database leaves everyone on all libraries and resets no local copy.
6. Taking access away stops the person's running transcodes, stream copies and warm-ups for files they can no longer see.
7. Resident memory at rest stays within budget (`02-architecture.md`, section 8).
8. Setting a person's libraries and browsing as that person works in a real browser, at desktop width and at 360 px, and with the keyboard alone.

## 7c. Random pick on Home

Numbered 7c so that the sections after it keep their numbers (D103). It does not hold up stage 6, and stage 6 does not include it. Web Home opens with a row of up to three large cards, each offering the person a film or series from the libraries they can see, chosen by the server once a day, with one shuffle button to ask for another three (D127, which replaced the single banner of D103). TV Home instead has a remote-driven row of up to eight server picks, without shuffle (D108, section 8).

Build:

- Server: `GET /home/pick` (feature name `home_pick`), taking an optional `skip` parameter and sending an `ETag` carrying the day and `skip`. Chooses deterministically per person and server-local day from visible, non-gone films and series with a reachable, available file now (preferring items with a backdrop when any has one), returning the card with `play_item` and `play_position_ms`, with no new table or migration.
- Web interface: a row of three large 16:9 cards at the top of Home, each with its backdrop, kind, genres and title, opening the item's page, and one Shuffle button for the row; the smaller Recently added row stays.

**Exit, in a development sandbox, each as a test in the repository or a browser check:**

1. A limited person never gets an item from a hidden library (or a series whose files lie in one) at any `skip`, and `count` covers visible items only.
2. Home videos, episodes and collections are never picked; watched, started and untouched films and series all are, and playing or marking never changes the day's pick.
3. Away and missing files are excluded; when any eligible item has a backdrop, only items with a backdrop are picked, otherwise all of them are.
4. `play_item` and `play_position_ms` match the film or the series' resume episode (falling back to the first playable episode when that episode cannot be played now), independent of another person's watch state.
5. The order is deterministic per person and day, unrelated across days or people, wraps by `skip` modulo `count`, returns `pick: null` when nothing is eligible, and answers `304` on matching `ETag`.
6. The row works in a real browser from desktop width down to 360 px, in Lagoon and Paper, with the keyboard alone and with reduced motion: every card is 16:9 and its text can be read on white artwork; none, one, two, three and four eligible titles; Shuffle, a refresh that fails, switching person, a limited person, and a watched title.

## 7d. Track choices by season and library

Numbered 7d so that the sections after it keep their numbers (D110). It does not hold up stage 6. The TV app's player was built beside it, against a series' choice alone (D111), and follows the levels since.

Build:

- Schema (`0019_prefs_levels.sql`): `season_prefs` and `library_prefs`, beside `series_prefs` and the defaults in `users`.
- Server (feature name `prefs_levels`): a season's id in `PUT` and `DELETE /items/{id}/prefs`, `PUT` and `DELETE /libraries/{id}/prefs`, `prefs_fallback` in a detail, every level in `GET /auth/me/prefs`, and `season_prefs` and `library_prefs` in `/changes`.
- The rule every client shares, in `10-clients.md`, section 3, rule 5, with its cases in `internal/api/testdata/track_choice.json`.
- Web interface: the player resolves by the levels and saves a pick for the season; Settings, Languages sets a default for each library, and shows and resets every choice, with Undo.
- TV app: its player resolves by the levels, and saves a pick for the season (`19-tv-app.md`). Its Settings have the general default alone.

**Exit, in a development sandbox, each as a test in the repository or a browser check:**

1. The shared cases cover each level and each fallback, for audio and for subtitles, and the web player, the TV app and the server's own test of the rule pass the same file.
2. A pick in a season is the season's and the series', a season with its own choice keeps it, and a pick in the specials changes nothing else.
3. A series' choice and its reset forget its seasons' choices, and Undo puts both back. A client that sends only a series' choice works as before.
4. A person limited to some libraries reads and writes no choice for what is hidden from them, on any route, and another person's choices are never seen.
5. A copy kept by `/changes` holds the same choices as one made from nothing, after choices, resets, an item that goes and comes back, a series that moves between libraries, and a library that is removed.
6. Resident memory at rest stays within budget (`02-architecture.md`, section 8).
7. The player and the Languages page work in a real browser, at desktop width and at 360 px.

State on 1 January 2027: all but the last pass. The last is due: the sandbox had no browser to run. What it had is the built pages in a simulated page (jsdom 31.3) against a real server, where the player started on the right tracks and the Languages page set, reset and put back every choice. That says nothing of how they look, of their width or of a picture that plays. The TV app's side passes its own tests, one of them against a real server with a desktop's mpv, and has not run on a TV.

## 8. Stage 6: the Android TV app

The screens are those of `design/tv.md`. Kotlin, Compose for TV and libmpv (D42). Under its screens sits the core that the phone and tablet apps will share: the API client, the local copy, sync and the player's state (D43).

The app is written from scratch, borrowing pieces, not started from another app (D102).

The player is libmpv from `github.com/gureetk/plasma-libmpv`, a published release pinned by version (D100). The code around it is written for this app, taking from Plasma's where it fits. It follows `05-playback.md`, section 11, and `10-clients.md`: it does not wait for a buffer before it starts, it resumes where the person left off, and it reports progress.

With sections 7a and 7b merged, the foundation, sign-in and the server's discovery responder may go ahead, and so do the local copy and sync, before the hardware checks and before the response time is measured on a real TV; the risks are recorded in D106. The player is built before the hardware checks of section 7a too, by the owner's choice, and is untested on hardware (D111). Stage 6 is not done until those checks, stages 1 to 5 among them, and its own have run (D70, D104, D106).

The apps live here (D105). The TV Home has a row of up to eight server picks (D108), then Continue watching, Next up, Recently added and My list from the local copy; the library grids follow it. `19-tv-app.md` describes the TV app as built. `CONTRIBUTING.md` gives the grant needed before accepting outside work on the shared core (D69).

Do first:

- The time a request takes from the TV to the server, which says how much the app's copy should hold. It is measured on the real TV after the local copy and sync are built (D106); if it shows the copy should hold less, or more, the copy changes with it. Criterion 5 needs a copy for Home while the server is away, so the question is how much is kept, not whether. The decoding test (`00-start-here.md`, section 6) is not run first: the TV starts with D37's switch off (D101).
- The discovery responder is built, and Avahi finds it (P6). Left to do: try it with Android's and Apple's browsers on a real network. Android's documentation says that the app needs the local-network permission from Android 17, and a multicast lock before T extensions 7. The app asks for both. A real TV has to confirm that they are enough.

Server work beside the app. None of it waits for the app, and the stage is not built until all of it is merged. **Built, 1 January 2027:** every line of this list is merged (D112 to D121). What was listed here and is built already is left out: images' keys made with a secret of the server's and a person's photo while the provider cannot be reached (D83), a poll for a pairing that reads first, the folder browser's limits, and an encoder check that keeps the last good result when it is cancelled.

- Limits on signing in: a try is counted before its password is hashed, and a setup code is checked before anything is hashed; a slower limit for each name; a setting that names the proxies whose word on a client's address is taken; and a cap on the pairings one address may have waiting.
- The codes of waiting pairings are no longer in the admin's list of them.
- Series of one library that share a provider's id are on the review list, each named as the same series as the other.
- The `ETag`s follow a sequence of the person's own and one of the catalogue, so that one person's progress leaves another's cached Home as it was.
- The Jellyfin import keeps its key in memory only, a restart ends its run as failed, and its requests follow no redirect.
- The playback log gains a row for a start that failed, a `503`, a fall down the ladder and a stream that died, each with how it ended and ffmpeg's last lines. A session shows its encode speed, and an admin can read the server's last log lines.
- The slow calls of administration have longer limits. A library's folder must be readable, not only there.
- The nightly sweep of image files runs after the drops that orphan them, and a collection that was never fetched expires too.
- An ffmpeg child is the first process the kernel takes when memory runs out, and the compose file sets a memory limit.
- On a library's first scan an item was added when its file was last changed, not on the day of the scan. The Jellyfin import brings the day each item was added there, and favourites.
- Accents are folded in sorting and in search, with the standard library or by a decision first (D19). A short search also reads original titles and aliases. A setting gives the provider's language and the country of its age ratings.
- `hdr` says the transfer, the Dolby Vision profile and HDR10+. A re-encode of a Dolby Vision profile that the server cannot map is refused, with the reason.
- `X-Content-Type-Options: nosniff` on the API and on media, and a health check in the image and in the compose file.

**Exit, on a real TV.** `19-tv-app.md` says where each criterion stands and holds the list of what to try, in order. None has been tried.

1. Sign in by pairing code. Browse, search, play, resume and move to the next episode, with the remote alone.
2. For files the TV decodes: Play to first frame within 0.5 s, median of 20 starts from `play_log`. Audio switch within 0.1 s.
3. For files it does not: Play to first frame within 1.5 s cold and 0.5 s after a warm-up. Audio switch within 1.5 s.
4. A position saved on the TV shows up on a second device after its next sync.
5. With the server stopped, Home still draws from the local copy and says the server is away.
6. A format the TV decodes only in software is re-encoded by default, and is played as it is once its switch is on (D37).
7. The app finds the server on the local network without an address being typed, and takes a typed address where it cannot, as when the permission it needs for the local network is refused.
8. A transcode that ends early, with an error or more than a few seconds short of the file's duration, is asked for again once from the position reached, and then a message is shown. The app never goes on to the next episode from an early end.
9. With every transcode slot taken, the app says who is watching and on which device, and offers to play without converting where the TV can decode the file in software. It does not try again in silence.
10. A file's fonts are fetched once and kept, and every transcode request asks for none. A start, a seek and an audio switch on a file with tens of megabytes of fonts meet criterion 3.
11. After the server's database is put back from an older copy, and after a stop of the server that was not clean, the app's copy is built again at its next sync and equals the server's. A value the app does not know, in a card's type or wherever the API lists values, is shown plainly or left out, and the sync completes. A second person who signs in on the TV sees nothing of the first's.
12. A film opened at a saved position and stopped at once keeps that position. Each report carries its number in the session, and the stop's report the count of dropped frames, which the playback log then shows.
13. The next episode starts on the tracks chosen, by language, then title, then channels. A commentary is never chosen by default.
14. The server work above is merged, each piece with its test.

## 9. Stage 7: the web player

Playback inside the web interface: browser delivery on the server, a player page, subtitles drawn by the page. The calls that give a file's fonts and its subtitle tracks as files are there already, from the hardening pass (D67).

Do first: the browser tests of `05-playback.md`, section 12, item 10, in Firefox and Safari, and the choice of the package that wraps libass (D40). And the page's security policy for the player: the policy of `02-architecture.md`, section 10, was written for pages that play nothing, and names no source for media, for workers or for WebAssembly. What the player needs is decided first, and nothing wider, and every test of this stage runs with it in force. Two more things are settled with those tests, each from memory until a browser has shown it: how Safari wants HEVC in MP4 tagged, and how many channels re-encoded audio should carry.

**Exit:**

1. An episode plays in current Firefox, Chromium and Safari, on a desktop and on a phone, with styled subtitles.
2. On the home network: Play to first frame within 0.5 s with the video copied and 1.5 s re-encoded, a seek within 1.5 s, an audio switch within 0.5 s.
3. Progress is reported as from any other client.
4. All of it on a plain-HTTP address (D45), with the page's security policy in force.
5. After a seek, sound and picture start together, also when the audio is re-encoded. In a development sandbox on 4 December 2026, with ffmpeg 6.1, the commands of `05-playback.md`, section 13.2, and a seek to 15 s in a generated file with a keyframe every 10 s, copied video began at 10.0 s and copied audio with it, and audio re-encoded to AAC began at about 15.0 s: five seconds of picture without sound.
6. A film whose only subtitles are pictures says so on its page (D40).
7. A playback paused for ten minutes plays on, also behind a reverse proxy set up as `02-architecture.md` by then says one must be, for a stream that nobody reads while it is paused.

State on 24 December 2026: built (D48, D96). In a development sandbox, on generated files, on a plain-HTTP address with the policy in force, criteria 3 to 7 hold in Chrome, Firefox or WebKitGTK as `05-playback.md`, section 13.4, says: progress, the start of sound and picture together after a seek, the line on a film with picture subtitles, and a ten-minute pause, directly and behind nginx with its default settings. Criterion 1 is open: Safari and a phone have not played anything. Criterion 2 was met with the server and the browser on one machine, and not on a home network or with a hardware encoder. So the checks on real hardware hold, for this stage: an episode in each browser on a desktop and a phone, above all Safari, with styled subtitles; the times of criterion 2; and whether Safari starts by itself after Play is pressed. They are run with those of stages 1 to 5 (D96).

## 10. Stage 8: desktop apps

Linux first, then Windows and macOS. Until then a desktop has the web player, and mpv for anything a browser cannot play well.

The screens are those of `design/desktop.md`. The desktop app is the web interface in a native window, with libmpv for playback (D44). Do first: choose the shell (O12). One thing is decided before that, in `08-decisions.md`: the web interface keeps no copy of the library and serves one origin (D58), while `10-clients.md`, section 3, has every app keep a copy. For the desktop app one of the two gives way. A small helper that plays with mpv beside the web interface in a browser is the cheap alternative to a shell, and is weighed with it.

## 11. Stage 9: phones and tablets

Android first, then iOS. Kotlin Multiplatform with Compose Multiplatform, on the core the TV app uses (D43). Do first: the spike of D43, mpv drawing inside a Compose screen on iOS. What is left of O13 is settled before the iOS half is built: D69 settled what a contribution to the shared core needs, and the player's libraries and the App Store's terms are still open.

The screens are those of `design/mobile.md`. iOS uses the same screens with its own manners, described in words (section 12 there): it needs drawings before it is built. Away from home the apps use whatever address reaches the server (D32).

Before either app is called done: which addresses it allows over plain HTTP is written down for Android and for iOS, the range a VPN gives its devices among them, and tried on each system. A server reached at home, over a VPN, and through a reverse proxy with TLS each works, or the document says which does not and why.

## 12. Stage 10: polish

In whatever order is wanted. Each is its own small project.

- The sidecar file and local track switching during a transcode. Target: audio switch within 0.15 s. Before any of it is written, the audio switch by restart is measured on real hardware. If that is quick enough, whether the sidecar and its cache are worth building is asked again, in `08-decisions.md`.
- Preparing the next episode while the credits run.
- A skip button from chapter names, where the files have them.
- A font cache shared between files, keyed by a font's hash. From stage 6 an app already keeps each file's fonts (D67).
- Watching away from home, beyond what D32 gives: a transcode mode with a bitrate cap and re-encoded audio, and downloads for offline viewing.
- A memory cap on ffmpeg children through cgroups, counting GPU memory. Until then a child is the first process the kernel takes when memory runs out (stage 6's server work), which is a stopgap and not a limit.
- Series of one library that share a provider's id, joined into one item. It merges items and the watch state on them, so its rules are designed and decided in `08-decisions.md` before any code.
- A person's history written to a file and read back from one, and a read-only guest scope beside the two of D62.
- A build and an image for Linux on arm64, encoding in software to begin with.

## 13. Running beside Jellyfin

Runnel can run beside Jellyfin on the same files for as long as wanted, and a switch can wait until the stages have held in daily use. The server writes nothing Jellyfin reads, so there is nothing to undo. Jellyfin is switched off only for what stages that are done provide, not stages that are only built (D48).

## 14. Not being built

Keeping these out is what keeps the project small: live TV, DLNA, plugins, device profiles on the server, burned-in subtitles, tone mapping, music, compatibility with Jellyfin's API. Each one costs more than it looks. Bringing one in needs an entry in `08-decisions.md` first.

## 15. How work is tracked

- One GitHub milestone per stage, and one for the hardening pass. One issue per task in the lists above. A pull request names the issue it closes.
- Every change reaches `main` by pull request, merged with Squash and merge. The repository's rules are in `00-start-here.md`, section 7.
- A change in behaviour updates the document that describes it, in the same pull request.
- A decision that changes a document's premise is written into `08-decisions.md` first.
- A stage is *built* when its list is merged and its exit criteria pass in a development sandbox. It is *done* when they are met on real hardware (D48). The next stage may start once a stage is built. Stage 6 is the exception: it waits for the hardening pass, and its local copy, sync and player go ahead before the hardware checks of section 7a (D70, D104, D106, D111).
- The checks a built stage still owes on real hardware are an open issue of its milestone, and the milestone stays open until they are met. What they find is fixed first, in whatever stage is then in progress.
- A release cut while a stage is built and not done is a pre-release.
- The results from real hardware are kept outside the repository (D28).
