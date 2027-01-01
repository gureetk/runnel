# Runnel: start here

**The project is called Runnel.** The binary is `runnel`, its environment variables start with `RUNNEL_`, and the service unit and data directory use the same name (`08-decisions.md`, D20).

A lean, fast media server for a home library, built together with its own official clients. One Go binary, one SQLite file, ffmpeg only as a child process. The clients are a web interface, a TV app, phone and tablet apps, and desktop apps (`10-clients.md`).

Read this file first. Then read the document for the part being worked on.

## 1. Where things stand (1 January 2027)

- **Stage 1 is built:** a server that serves files (`01-roadmap.md`, section 3). Its exit criteria pass in a development sandbox on generated files, and are still to be checked on real hardware (D48).
- **Stage 2 is built:** a library a client can use (`01-roadmap.md`, section 4). Its exit criteria pass in a development sandbox, on generated files and with a stand-in Jellyfin, and are still to be checked on real hardware, in one run with stage 1's (D48).
- **Stage 3 is built:** transcoding (`01-roadmap.md`, section 5). What it did first, the encoder checks of `05-playback.md`, section 12, ran on real hardware on 27 November 2026. Its exit criteria pass in a development sandbox with software encoding, with one known exception, and are still to be checked on real hardware (D48).
- **Stage 4 is built:** metadata, and the two new kinds of library of D49 (`01-roadmap.md`, section 6). TMDB's client with its key and cache, fetching by id, artwork, collections, credits and people's photos, matching with its review list, the anime profile with its two files (D54), running counts mapped to the provider's seasons, mixed libraries with grouping folders (D52), and home videos. Its exit criteria pass in a development sandbox, with stand-ins for TMDB and the anime files, and are still to be checked on real hardware, with a real key, in one run with what is left of stages 1 to 3 (D48).
- **Stage 5 is built:** the web interface, with the install script, the update check and the container (`01-roadmap.md`, section 7). What it builds, page by page, is in `18-web-interface.md`. Its exit criteria pass in a development sandbox, with stand-ins for TMDB, Jellyfin and GitHub, and are still to be checked on real hardware, in one run with what is left of stages 1 to 4 (D48).
- **The hardening pass is built:** twenty-one fixes to the server, between stages 5 and 6 (`01-roadmap.md`, section 7a). Each follows a decision (D59 to D69, D71, D72 and D76).
- **Stage 7 is built,** before stage 6 (D96): the web player, which plays films, episodes and home videos in a browser, with styled subtitles (`01-roadmap.md`, section 9). It has played in Chrome, Firefox and WebKitGTK in a development sandbox, and not yet in Safari or on a phone. The checks of stages 1 to 5 and 7 on real hardware are still due.
- **Track choices by season and library are built** (`01-roadmap.md`, section 7d; D110): the server, the web player, the Languages page and the TV app's player, still to be looked at in a real browser and on a TV.
- **Stage 6 is built,** and nothing of it has run on a TV. The Android TV project, its shared core module, sign-in, per-person local copy and sync, the First Sync screen, copy-backed Home with random picks and local shelves, library grids, film, series, collection and people's pages, search, My list, Settings, a player, which has the server convert what the TV cannot decode, Continue watching on the TV's own home screen, and a release build, which the release workflow signs (`19-tv-app.md`, D104 to D109, D111 and D125), are in place, and so are the server's discovery responder (P6) and the server work beside the app (D112 to D121). `19-tv-app.md` says where its fourteen exit criteria stand and what to try on a TV, in which order. The stage is done when those are met on a real one (D48).
- **Decided:** the server's design (D1 to D19), the name and the logo (D20, D21), the order of the stages (D22, D25, D98), official clients and their designs (D23 to D26, D29 to D37), the licence (D38), how a browser is fed (D39, D40), what each client is built with (D41 to D44), the TV app's build of mpv (D100), a stage 6 that does not wait for the decoding test (D101), a TV app written from scratch (D102), a server-chosen pick on Home (D103), a track choice by season and by library (D110), the parts of stage 6 that can start before the hardware checks (D104), the apps in this repository and the TV app's dependencies (D105), installing and updating (D46, D47), when a stage may start (D48), two more kinds of library, built in stage 4 (D49), with the rule for grouping folders made stricter (D52), VAAPI on Intel GPUs (D50), an item for every video in a series' folder (D51), how long what a provider gives is kept (D53), the anime profile's two files downloaded only once an admin agrees (D54), the design kept outside the repository, with each client bringing in what it ships (D55), a library's new items kept off Home when an admin asks (D56), a container as a second way to install (D57), and a web interface that asks the server for each page and keeps no copy of the library (D58). Decided on 4 December 2026, and built in the hardening pass: a build that never deletes an item (D59), a change feed with an epoch (D60), what a client does with a value it does not know and how a server refuses a client that is too old (D61), a media token for addresses and a scope for every token (D62), which stream gives way when every transcode slot is taken (D63), how a playback's end is judged (D64), backups (D65), which release the install script takes (D66), a file's fonts and subtitle tracks as files before the TV app (D67), one memory figure (D68), what code from others needs before it enters the shared client core (D69), when stage 6 may start (D70), and the words in a name that make a file an extra of its series or a special (D71). Decided on 5 December 2026, each with the fix it is for: what goes on in the background while a playback starts (D72), an epoch for every start of the server, kept in the database, with one server to a data directory (D73), the memory SQLite frees handed back to the system, as Go's is (D74), the small names of the API made right before any app uses them (D75), and as many transcodes at once as the machine keeps up with, with no number set (D76). Decided on 8 December 2026: VP9 and AV1 as transcode targets, in software and on the GPU, which a client asks for as it asks for HEVC (D77).
- **Proposed, to confirm in use:** encoder arguments, limits, thresholds, discovery on the local network (P1 to P8).
- **Open:** O6, O8, O12 and O13 in `08-decisions.md`. None of them blocks the server. One part of O13 is settled before stage 6 (D69).

**Documents kept outside the repository** (D55). Where a document names `design/…` (the client designs and their design system), `09-brand.md` (the brand's guide) or `11-design-review.md` (the review of the designs), it names a document kept outside this repository, where the design is worked on. What a client ships comes into the repository with that client's stage: for the web interface, its style variables, the brand files its pages serve and its typeface. What each client does is written here in its own document, such as `18-web-interface.md`.

## 2. Goals, as numbers

| | Target |
|---|---|
| Server memory, idle, real library loaded | under 30 MB |
| Play pressed to first frame, file the device can decode | 0.5 s |
| Play pressed to first frame, file that must be transcoded | 1.5 s cold, 0.5 s after a warm-up |
| Audio switch | 0.1 s on direct play, 1.5 s during a transcode, 0.15 s with the sidecar |
| Rescan of an unchanged library | under 2 s |
| New file playable | within 15 s, without a manual scan |

Every target is checked on real hardware, from the server's `play_log` and its stats, before a stage is called done.

The memory target is the server at rest: a real library loaded, nothing playing, no request being answered and no background work running. Under load it is held to the budget of `02-architecture.md`, section 8, which is a budget and not the goal (D68).

**What it will not make faster:** frames encoded per second (same ffmpeg, same GPU), what a device can decode, and how fast metadata providers answer.

## 3. Real hardware

The design is sized for small home servers: a low-power processor, little memory, disks that may sleep, and clients as weak as a TV stick.

Where a document says "real hardware", it means the machines a stage is being proven on. Descriptions of any particular setup, and measurements taken on it, are kept outside this repository (D28). The numbers in these documents come from a development sandbox with software codecs, and say so. They are not numbers for anyone's server.

## 4. The documents

| File | What it is | Read it when |
|---|---|---|
| `00-start-here.md` | This page: status, goals, rules, glossary. | Always, first. |
| `01-roadmap.md` | The stages, their order and their exit criteria. | Planning what to do next. |
| `02-architecture.md` | Process model, package layout, dependencies, configuration, deployment, testing. | Writing any server code. |
| `03-data-model.md` | The SQLite schema, its rules, and the queries behind the API. | Touching the database. |
| `04-api.md` | Every endpoint, with examples. | Writing a handler or a client call. |
| `05-playback.md` | Direct play, the piped transcode, warm-up, audio switching, browsers, ffmpeg commands, player settings. | Anything between Play and the first frame. |
| `06-library-and-metadata.md` | Scanning, probing, name parsing, items, matching, artwork, the Jellyfin import. | Anything between a file on disk and an item on screen. |
| `08-decisions.md` | What was decided, when, and why. What is still open. | Before reopening a question. |
| `10-clients.md` | The official clients, their order, and the brief for designing them. | Client work, and all design work. |
| `18-web-interface.md` | The web interface as built: its pages and their addresses, what each shows and does, and its states. | Working on the web interface, or on an endpoint it uses. |
| `19-tv-app.md` | Android build, tests and screens. | Working on the TV app or shared core. |

Numbers 07, 09 and 11 to 17 are not here. They are documents kept outside the repository (D28, D55): a private reference, the brand's guide, the review of the designs, and the project's own notes on the build.

Which one wins when they disagree: `08-decisions.md`, then the other documents. If code and a document disagree, one of them is wrong, and the same pull request fixes it.

## 5. The design in ten lines

1. The server states facts about files. The client decides how to play them.
2. A file the device can decode is sent as it is, by byte range, copied by the kernel.
3. A file it cannot decode is re-encoded by an ffmpeg child and piped out. The video is re-encoded; sound and subtitles are copied wherever the stream can hold them.
4. That transcode can start when an item gets focus, before Play is pressed.
5. Audio and subtitle switching is the player's job. During a transcode it is a restart, or a switch inside a small seekable sidecar file.
6. Files are scanned by walking and comparing, probed once, and playable before any metadata exists.
7. Names are parsed with the folders as anchors. Uncertain results go to a review list.
8. Metadata can be imported from Jellyfin once, and otherwise comes from TMDB.
9. The apps keep a local copy of the library and ask what changed since a sequence number. The web interface asks for each page (D58).
10. While a playback starts, queued work that uses the CPU or the disks waits. Matching and fetching from the metadata provider go on (D72).

A browser is the one client that cannot take a file as it is. It is fed two MP4 streams made on request, and draws subtitles itself (`05-playback.md`, section 13).

## 6. The decoding test

**Can a device decode a library's video in software?** A player inside an app can decode in software what the device's chip cannot. Whether that is smooth decides what a client does by default on that device: play the original file, or ask for a transcode.

- The test: play one file of the format for ten minutes with hardware decoding off, and read the dropped-frame count.
- Until a device has passed it, a TV asks for a transcode of a format it decodes only in software, and has a switch to try otherwise. Phones, tablets and computers start with the switch on (D37).
- No stage waits for the test (D101). It is run where someone wants a TV's switch on.

## 7. Working rules

For anyone working on this, person or Claude session. `CLAUDE.md` at the top of the repository carries the same rules in short.

**Evidence**

- Say where a number comes from. "Measured" names the kind of machine. A number from a 2-vCPU sandbox with software codecs is not a number for a real server.
- Mark what is untested as untested. Encoder arguments, memory figures and timings on real hardware are claims until someone has run them there.
- Do not state from memory how ffmpeg, mpv, a browser, Android, iOS or a provider behaves when it can be checked. Check it, or mark it as from memory.
- When a test shows a document is wrong, change the document, and say what was wrong.

**Scope**

- Nothing is built before its stage.
- The list of things not being built is in `01-roadmap.md`. Adding one needs a decision first.
- A third-party dependency in the server needs a decision first. So does a runtime dependency of the web interface.
- After a change to the server, look at its memory. The budget is in `02-architecture.md`, section 8.

**The repository** (D27)

- Work on a branch. Open a pull request. Merge with Squash and merge. Never push to `main`.
- No link to a Claude chat, session or project in a commit, a pull request title or description, an issue or a comment. No `Claude-Session:` trailer. Read a new pull request's description back and remove any such link.
- Write about the work, not about who asked for it. Commits, pull requests, issues and documents state the problem, the decision or the change.
- Source files start with `// SPDX-License-Identifier: GPL-3.0-or-later` (D38), in the file's own comment style.
- A commit made with Claude's help may end with a `Co-Authored-By: Claude …` trailer. That is the only mention of Claude it carries.

**Never in the repository** (D28, D55)

- Anything about a particular setup: hardware models, what is in a library, how its files are named, addresses, device names, or any measurement taken there.
- The research notes, and the scripts and test rigs written during the research. The repository's tests are written for it.
- Real file names, release names, tokens, API keys. Test data is synthetic.
- The design documents, the design review and the brand's guide (D55). What a client ships does come in, with that client's stage.

**These documents** are public editions. They speak of requirements, design and targets. Where one needs a measurement, it uses one from a development sandbox and says so.

## 8. Glossary

| Term | Meaning |
|---|---|
| Direct play | The player gets the original file and decodes it. |
| Piped transcode | ffmpeg re-encodes the video and its output is relayed to the player as one continuous stream. |
| Browser delivery | Two MP4 streams made on request, video and audio, which a page plays through Media Source Extensions, with subtitles and fonts fetched separately and drawn by the page (D39, D40). |
| Remux | Copying a file's video or audio into another container without re-encoding it. |
| Sidecar | A small file holding everything in the original except its video. Lets the player switch tracks locally during a transcode. |
| Warm-up | Starting a transcode, or reading a file's header, when an item gets focus. `prepare` in the API. |
| Ticket | What `prepare` returns. The transcode request that carries it gets the warmed-up stream. |
| File | Something on disk. Has streams and chapters. |
| Item | Something browsed: a movie, a series, a season, an episode, or a collection of films. Has files, metadata and watch state. |
| Card | The short form of an item. Lists are made of cards, and so is a client's local copy. `04-api.md`, section 2.1. |
| My list | A person's own list of films, series and home videos to watch. |
| Setup code | Printed in the server's log while no person exists. Making the first person needs it. |
| Root | A folder that a library scans. |
| Sequence | A counter that rises with every visible change. Clients sync by it. |
| Epoch | A random value that names one run of the server, and of its sequence. Every start makes one, and the database records which epochs before it the sequence carries on from. A client's copy of one of those carries on, and a copy of any other is built again (D60, D73). |
| Tombstone | A record that an item left the library, gone or deleted, kept so clients can drop it. |
| Gone | An item that no file makes any more. It is out of every list and kept for 30 days, with everyone's watch state, in case its files come back. |
| Fingerprint | A file's size plus a hash of its first and last 64 KiB. Follows a file through a rename. |
| Confidence class | How an episode number was found in a name: explicit, anchored, dash or guess; none when there is none. A film's name has a class too. |
| Playback gate | The rule that queued background work which uses the CPU or the disks waits while a playback starts. Matching and fetching from the metadata provider go on (D72). |
| Official client | An app or page that is part of Runnel. `10-clients.md`. |
| Real hardware | The machines a stage is proven on. Section 3. |
| Built, done | A stage is built when its list is merged and its criteria pass in a development sandbox, and done when they are met on real hardware (D48). |
