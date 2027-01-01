# Runnel

A lean, fast media server for a home library, built together with its own clients.

- **One Go binary, one SQLite file.** ffmpeg runs only as a child process, and only when it is needed.
- **The server states facts about files. The client decides how to play them.** A file a device can decode is sent as it is. One it cannot decode is re-encoded and piped, without waiting for segments.
- **Clients keep a local copy of the library**, so screens draw at once and ask the server only for what changed.
- **Its own clients**: a web interface, an Android TV app, phone and tablet apps, and desktop apps.

## Status

Stages 1 to 4 of the roadmap are built: a server that indexes a library, probes its files and serves them by byte range, with everything a client needs for browsing, watch state and direct play, a one-time import of the watch history in Jellyfin, a piped transcode with its warm-up for players that cannot decode a file, and metadata and artwork from TMDB, with matching, a review list, collections, cast and crew, and libraries of mixed films and series and of home videos. Stage 5 is built too: a web interface served by the server itself, for setting up a new server, browsing the libraries and marking what was watched, each person's settings, and all of the administration; an install script for systemd; a container image; and a notice in the web interface when a newer release exists. The checks of all five stages pass in a development sandbox and are still to be run on real hardware.

After them came a pass of fixes to the server, before the first app (section 7a of the [roadmap](docs/01-roadmap.md)), and then stage 7, the web player: films, episodes and home videos play in a browser, with styled subtitles. It has played in Chrome, Firefox and WebKitGTK in a sandbox, and not yet in Safari or on a phone. Next are the checks on real hardware. The Android TV app starts once those of the first five stages have run.

Builds for Linux on amd64 are attached to the [releases](https://github.com/gureetk/runnel/releases). Every release so far is a pre-release, which is a build for testing. The install script and the container image come with each since `v0.4.0-rc.1`. So does the Android TV app, as `runnel-tv.apk`, from the first release made with its signing key ([the TV app's document](docs/19-tv-app.md#releases)).

The design is in [`docs/`](docs/00-start-here.md). The roadmap lists the stages in which it gets built, and what each stage must prove before it is done.

## Goals

| | Target |
|---|---|
| Server memory, idle, with a real library loaded | under 30 MB |
| Play pressed to first frame, for a file the device can decode | 0.5 s |
| Play pressed to first frame, for a file that must be re-encoded | 1.5 s cold, 0.5 s after a warm-up |
| Audio switch | 0.1 s on direct play, 1.5 s during a re-encode |
| Rescan of an unchanged library | under 2 s |
| A new file playable | within 15 s, without a manual scan |

These are targets, not measurements. Each is checked on real hardware before its stage is called done.

## What it is not

No live TV, DLNA, plugins, music, or compatibility with another server's API. Keeping these out is what keeps the project small. The roadmap has the list.

## Documents

| | |
|---|---|
| [Start here](docs/00-start-here.md) | Status, goals, working rules, glossary |
| [Roadmap](docs/01-roadmap.md) | The stages and their exit criteria |
| [Architecture](docs/02-architecture.md) | Process model, layout, dependencies, configuration |
| [Data model](docs/03-data-model.md) | The SQLite schema and the queries behind the API |
| [API](docs/04-api.md) | Every endpoint, with examples |
| [Playback](docs/05-playback.md) | Direct play, the piped transcode, browsers |
| [Library and metadata](docs/06-library-and-metadata.md) | Scanning, name parsing, matching, artwork |
| [Decisions](docs/08-decisions.md) | What was decided, when and why, and what is open |
| [Clients](docs/10-clients.md) | The official clients and their design brief |
| [Web interface](docs/18-web-interface.md) | The web interface's pages, their addresses and their states |

## Contributing

Work happens on a branch and reaches `main` by pull request. The rules are in [`CLAUDE.md`](CLAUDE.md) and in section 7 of [Start here](docs/00-start-here.md).

## Licence

GPL-3.0-or-later. See [`LICENSE`](LICENSE).
