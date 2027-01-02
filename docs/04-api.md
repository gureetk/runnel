# API, version 1

The contract between the server and its clients. The clients are Runnel's own: the web interface, the Android TV app, the phone and tablet apps and the desktop apps (`10-clients.md`). Nothing here is private to them, so any other client can use the same calls. The server implements it stage by stage, as `01-roadmap.md` lists, and answers `404` with the code `no_route` for a call that its stage has not brought yet.

Table and column names refer to `03-data-model.md`. This document and the database say `user` where the interfaces say person.

**Revised, 20 November 2026.** What the client designs asked of the server, and the review accepted (`11-design-review.md`, section 6), is now here:

- fuller cards, and folders that are away (2.1, 4.1, 5)
- collections, cast and crew (2.3, 2.4, 4.3, 4.8)
- the server's name and the first run (3.1, 3.4), looking up a pairing code (3.3), a person's own account (3.5), finding a server (3.6, proposed)
- My list (4.7), letters without a local copy (4.3), genres across libraries (4.6)
- marking several items and Undo (7.7), resetting a series' track choice (7.8)
- most of administration (section 8)

Added the same day, after the research on browsers (D39, D40): playing in a browser (7.9), and what an app needs before it can look for a server (3.6).

## 1. Conventions

| Topic | Rule |
|---|---|
| Base | `http://<host>:8610/api/v1`. The port is a setting. TLS, if wanted, is a reverse proxy's job: a client is then given an `https://` address and appends `/api/v1` to it. Tokens travel in requests, so plain HTTP is for a trusted network (D32). |
| Format | JSON, UTF-8. Field names are `snake_case`. Unknown fields must be ignored by clients. |
| Identifiers | Integers, as stored. Stable for the life of one server database, which a client knows by `instance_id` and by the epoch of its change sequence (3.1). What a client keeps by id, it keeps with both, and drops when the `instance_id` is another, or when the change feed tells its copy to start again (section 5). |
| Time | Unix milliseconds. Durations and positions are milliseconds, and the name of a field that holds one ends in `_ms`: `runtime_ms`, `position_ms`, `expires_in_ms`, `poll_every_ms`. Dates are `YYYY-MM-DD`. |
| Booleans | `true` or `false`, written the same way in a body, in a query and in a header: `"dry_run": true` in a body, `?dry_run=true` in an address, `X-Runnel-Warmed: true`. A query takes no `1`, `0`, `yes` or other spelling, and a body takes no number or text for one: either is `400`. |
| Authentication | `Authorization: Bearer <token>`. A token is one person on one device, and it has a scope, `full` or `playback` (3.2). It travels in the header, never in an address. The media calls, which are the `GET` calls under `/files/{id}/` (7.2 to 7.4 and 7.9), also take `?t=<media token>`, for players that cannot send headers: a media token reads media and nothing else, lasts twelve hours, and is asked for by a signed-in device (3.5; D62). A `t` there is read alone, whatever the header says, and a device's token in it is `401`. An address takes one `t`: given twice it is `401`, so that no token is served as the second beside a media token. No other call reads a `t`, and images take no token (6). The server never logs a query string. The subcommands use the server's local admin token instead (section 8). |
| Errors | An HTTP status and a body `{"error":{"code":"…","message":"…"}}`. Codes are in section 9. A client that does not know a code reads the answer by its status (Values, below). |
| Wrong tries | A call that takes a secret (a password, a setup code, a pairing code) answers `429` with code `too_many` and a `Retry-After` header after too many wrong tries. The limit is given with each call. Where it is by address, an IPv6 address counts with every other of its /64, and a server behind a reverse proxy counts the proxy's, unless an admin named the proxy (`02-architecture.md`, section 10). |
| Bodies | A body is JSON. A call that takes one reads at most 64 KiB of it, `PUT /items/state` 512 KiB (7.7), and the calls that need no token, `POST /setup`, `POST /auth/login`, `POST /auth/pair/start` and `POST /auth/pair/poll`, 4 KiB: anyone can send those. A larger body is `413` with code `too_large`, refused without being read when its length was announced. A `DELETE` has no body, and one that is sent is not read. |
| Retries | The calls that mark items played or unplayed (7.7) take an `Idempotency-Key` header, so that a retry after a lost answer is answered as the first request was. Other calls ignore it. |
| Paging | `limit` and `cursor`. A response carries `next`, a cursor for the following page, or `null`. Cursors are opaque, and one that this server did not give is `400`. |
| Caching | `GET /home`, `GET /home/pick`, `GET /items` and `GET /items/{id}` send a weak `ETag` built from the server's instance, the epoch of its change sequence (3.1), the user, and two values of that sequence: the one at the last change to the catalogue and the one at the last change to what is that user's alone, with `Cache-Control: private, no-cache`. `If-None-Match` gets `304` when neither changed. So a person's play state, their list, their track choices and which libraries they see move their own tags and nobody else's: a playback, which reports every ten seconds, leaves what another person's browser kept as it was (D118). Everything else counts as the catalogue's and moves every tag, and so does a change that is not clearly one person's. The epoch is in it because the values can come to the same again for other content, after a copy of the database was put back or a stop that was not clean: a tag from before is then never answered `304` (D60). Every start of the server makes an epoch (D73), so no tag from before a start is answered `304`: a page kept across one is sent once in full. A tag is opaque: a client sends back what it was given and reads nothing from it. Other JSON is sent with `Cache-Control: no-store`, and so is every error, which carries no `ETag`. Images are immutable and cache forever, and so are a file's fonts and subtitle tracks, under addresses that carry its fingerprint (7.9). |
| Types | Every answer, media and errors among them, carries `X-Content-Type-Options: nosniff`: it is what its `Content-Type` says, and a browser guesses nothing from its bytes. |
| Compression | JSON is gzip-compressed when the request allows it: `Accept-Encoding` names `gzip` with a weight above zero. Media is never compressed. |
| Versioning | `/api/v1` only grows: new endpoints, new optional parameters, new response fields, new values in a list that may grow (Values, below). Anything else is `/api/v2`, with two exceptions, each made before any app was released: D75 renamed what no app had yet written against, in the same release as the additions it names, and D112 took the code of a waiting pairing out of an admin's list (8.6), which no client read. From the first release of an app on, the rule holds with no exception. Every addition has one name in `api.features`, added in the change that builds it, and `api.revision` rises by one with each name, so a client can ask before it uses something newer, and can tell a server that is too old for it (3.1). A call described here that this server has not built answers `404` with the code `no_route`; `not_found` is for a thing that is not there (section 9). |
| Client | Every official client names itself and its version in `X-Runnel-Client`, on every request it can put a header on: `<app>/<version> (<platform>)`, such as `runnel-androidtv/1.0.0 (android-tv)`. `<app>/<version>` is what the client sends as `device.client` when it signs in (3.2). The version is `MAJOR.MINOR.PATCH`, with a `v` before it allowed, as a release's tag has one, and what follows a `-` or a `+` is left out when versions are compared. `<platform>` is one lower-case word for what the app runs on, such as `web`, `android-tv`, `android`, `ios`, `linux`, `windows` or `macos`. It is for a log and a bug report, and nothing is decided by it. A call from an app below its `api.min_client` (3.1) is refused with `400`, the code `client_too_old`, and in the body the version it needs: `{"error": {…}, "min_client": {"runnel-androidtv": "1.2.0"}}`. The app tells the person that it must be updated. `GET /server` is never refused, since it is where a client reads what it needs. A request without the header, one whose header does not read this way, and a client that is not one of Runnel's are served as before: the API is private to nobody. A raised minimum stops every copy of that app until someone updates it, so it is not a way around "only grows". It is for what growing cannot do, such as a fix to what a token may do. |
| Values | A list of values in an answer grows as a list of fields does. A client that meets a value it does not know takes it as `other`: it shows the item or the row plainly, or leaves it out, and goes on. It never fails a page, or a sync of section 5, on one. That holds for every list this document gives for a field of an answer: the `type` of a card, a library's `kind`, a video's `hdr`, the names of codecs and containers, a playback's `mode`, the `kind` and `state` of a task, the reasons of the review list, a token's `scope` (3.2), and the `code` of an error, for which the answer is read by its HTTP status. The lists that are closed are those of values a client sends and the server checks, answering `400` for any other, such as `sort`, `seek`, `sub_mode` and the `state` of a progress report: a new value of one would be a new parameter. |
| Upgrades | An upgrade of the server stamps no row, so what it adds to a card reaches an app's copy (section 5) only as rows change. The one exception is `folded_titles` (3.1): the first start of a server that has it stamps every item whose `sort_title` it changed. An app that needs a new field on every row builds its copy again once `api.revision` has passed the number it was built from. |

The client decides how to play a file. The server states facts about files and does what it is asked. There is no playback negotiation call and no device profile on the server.

## 2. Objects

### 2.1 Item card

The short form of an item, used in every list. A client's local copy is made of cards (section 5), so a card carries the text a screen draws at once (D36).

```json
{
  "id": 4812,
  "type": "episode",
  "library_id": 2,
  "title": "The Quiet Morning",
  "sort_title": "quiet morning",
  "overview": "A storm closes the harbor.",
  "year": 2021,
  "date": "2021-04-12",
  "runtime_ms": 1440000,
  "rating": 7.9,
  "content_rating": "TV-14",
  "series_id": 377,
  "series_title": "Harbor Lantern",
  "season_id": 378,
  "season": 1,
  "episode": 5,
  "episode_end": null,
  "absolute": null,
  "available": true,
  "images": {
    "thumb": {"key": "5b1c0e9a3f6d4c7e8a2b9d0f1e3c5a7b", "w": [300], "ar": 1.778, "color": "#1b2a3c"}
  },
  "state": {"position_ms": 512000, "played": false, "play_count": 0, "last_played_at": 1795200000000, "file_id": 9901},
  "play": {"file_id": 9901, "codec": "av1", "profile": "Main", "bit_depth": 10, "hdr": null, "versions": 1},
  "added_at": 1795100000000,
  "seq": 1259
}
```

A film's card, to show the fields an episode does not have:

```json
{
  "id": 5031,
  "type": "movie",
  "library_id": 1,
  "root_id": 1,
  "title": "Paper Comets",
  "sort_title": "paper comets",
  "overview": "Two sisters chart a comet from a rooftop.",
  "year": 2019,
  "date": "2019-03-08",
  "runtime_ms": 6240000,
  "rating": 7.2,
  "content_rating": "PG",
  "genres": ["Drama", "Family"],
  "collection_id": 5120,
  "available": true,
  "images": {
    "poster": {"key": "0e9a3f6d4c7e8a2b9d0f1e3c5a7b5b1c", "w": [342, 500], "ar": 0.667, "color": "#22313f"},
    "backdrop": {"key": "3f6d4c7e8a2b9d0f1e3c5a7b5b1c0e9a", "w": [1280], "ar": 1.778, "color": "#0e1622"}
  },
  "state": {"position_ms": 1980000, "played": false, "play_count": 0, "last_played_at": 1795200000000, "file_id": 9120},
  "play": {"file_id": 9120, "codec": "hevc", "profile": "Main 10", "bit_depth": 10, "hdr": "hdr10", "versions": 2},
  "listed_at": 1795150000000,
  "added_at": 1795100000000,
  "seq": 1244
}
```

An episode without a number whose name gives a decimal, `08.5`, shortened:

```json
{"id": 4817, "type": "episode", "library_id": 2, "title": "Copper Tower - 08.5", "sort_title": "copper tower - 08.5",
 "series_id": 380, "series_title": "Copper Tower", "season_id": 381, "season": 1, "episode": null, "episode_order": 8.5, "available": true, "seq": 1262}
```

| Field | Notes |
|---|---|
| `type` | `movie`, `series`, `season`, `episode`, `collection` (2.3) or `video`, a home video (D49). |
| `sort_title` | Every card: the title as it sorts, in lower case, with its Latin letters as the plain ones they are typed as (`ångström` is `angstrom`, `straße` is `strasse`), and without a leading `the`, `a` or `an` (`06-library-and-metadata.md`, section 5). Letters of other scripts keep their marks. A list by title goes by it, then by `id`. It is compared byte by byte as UTF-8, as SQLite's default collation compares text, which puts characters in the order of their code points; its first character gives the letter of 4.3. So a client with a local copy sorts, and finds a letter, as the server does. |
| `overview`, `date`, `runtime_ms`, `rating`, `content_rating` | The same values as on the detail. Absent until metadata has arrived (`06-library-and-metadata.md`, section 6.3), and absent again when it is dropped after 180 days without a refresh (D53). A home video's `date` and `runtime_ms` come from its file instead: the day it was recorded, which its container says, or else the day its file was last modified, in UTC, and its duration once it is probed (6 there, section 4.11). `rating` is the provider's average of its users' votes, out of 10. `content_rating` is the certification of one country, the one that the server's language is set with (6.3 there). |
| `genres` | Films and series only, by name. Absent until metadata has arrived. |
| `series_id`, `series_title`, `season_id`, `season`, `episode`, `episode_end`, `absolute` | Seasons and episodes only, except `season_id`, which is an episode's alone: the season that holds it, whose episodes are `GET /items?parent={season_id}` (4.3), so that a client with a local copy finds a season's episodes and an episode's season without asking. A season's card has `series_id` and no `season_id`. `episode_end` is set when one file holds several episodes. `absolute` is set for series numbered in one running count. `episode` is null for an episode without a number (D51): a file whose name gives none, or only a decimal such as `08.5`, titled from its name. |
| `episode_order` | Episodes without a number only, whose name gives a decimal: the decimal, such as `8.5` for `08.5`. Absent on every other card. An episode's place in its season is its `episode`, or else its `episode_order`, or else after every number; episodes at one place go by `sort_title`, then `id`. That is the order of a season's list, of `prev` and `next` (2.2) and of `03-data-model.md`, section 4, so a client with a local copy puts 8.5 after 8 as the server does, specials last. |
| `root_id` | Films, series and home videos: the library folder the item was built from. Seasons and episodes are in their series' folder. |
| `folder` | Home videos only: the folder the video is in, below its library folder, such as `"2019/Summer"`, or `""` at the top. A client with a local copy builds a view by folder from it (4.3). |
| `available` | False when none of the item's own files is there. For a series or a season: none of its episodes' files. A folder that is away does not change it: that is said once, for the folder, in `GET /libraries` and `/changes`. A client shows an item as unavailable when either says so. |
| `collection_id` | Films only: the collection the film belongs to, when the library shows one (2.3). |
| `images` | By kind: `poster`, `backdrop`, `thumb`, `logo`. Each has a `key`, the widths stored, the aspect ratio and a placeholder colour. The URL is `/img/{key}/{w}`. A kind that is missing is absent. |
| `state` | The signed-in user's, on films, episodes and home videos, also before they are played: `position_ms` 0, `played` false, `play_count` 0, `last_played_at` null, `file_id` null. `position_ms` is from the start of the item, across its parts (7.6). `file_id` is the file a playback last saved the state from (7.6): the version it played, and for an item in parts the part that was playing. It stays when the item is marked played or unplayed (7.7), and is null where no playback saved one, or once that file is deleted. Absent on seasons and collections. On a series it is replaced by `counts`. |
| `play` | Films, episodes and home videos: the file that Play starts from the beginning, with what a client chooses how to play it by, so that a card can be warmed up and played without its detail (7.1, 7.5). `file_id` is the first part of the first version, in the order of the detail's `files` (2.2), whose files are all there; or of the first version, when none is. `codec`, `profile`, `bit_depth` and `hdr` are its video's, as `files[].video` gives them, each null when the file has no video. `versions` counts the item's versions. Absent until one of the item's files has been probed, and while none could be read (`06-library-and-metadata.md`, section 3). It is the same for everyone. A `state.file_id` that is another file says that the person was last on another version, or another part: a client that resumes takes that file, and its facts, from the detail. |
| `counts` | Series and seasons: `{"episodes": 24, "unplayed": 20, "seasons": 2}`. Collections: `{"films": 2}`. A series counts its episodes and seasons without the specials. The specials' season counts its own episodes. `unplayed` is the signed-in user's: on a series, the episodes counted that are not played and have a number (D51), which are the ones Next up goes through, so a series whose numbered episodes are all played has none; on a season, all of its own episodes that are not played. |
| `listed_at` | Films, series and home videos: when the signed-in user put the item on My list (4.7). Absent when it is not on it. |
| `seq` | The change sequence at which this card last changed. |

`state`, `listed_at` and the `unplayed` count belong to the signed-in user. Everything else on a card is the same for everyone.

### 2.2 Item detail

Everything on the card, and what a detail screen and the player need besides: the files with their streams and chapters, the track choice, the credits and the neighbours. It is the playback contract: with this response a client can start playing with one more request. A client keeps a detail once it has fetched it, so a page opened before draws in full the next time, also while the server is away (D36).

```json
{
  "id": 4812,
  "type": "episode",
  "library_id": 2,
  "title": "The Quiet Morning",
  "sort_title": "quiet morning",
  "original_title": null,
  "overview": "A storm closes the harbor.",
  "year": 2021,
  "date": "2021-04-12",
  "runtime_ms": 1440000,
  "rating": 7.9,
  "content_rating": "TV-14",
  "series_id": 377,
  "series_title": "Harbor Lantern",
  "season_id": 378,
  "season": 1,
  "episode": 5,
  "episode_end": null,
  "absolute": null,
  "available": true,
  "external_ids": {"tmdb": "123456"},
  "match": {"state": "matched", "confidence": 0.97},
  "images": {
    "thumb": {"key": "5b1c0e9a3f6d4c7e8a2b9d0f1e3c5a7b", "w": [300], "ar": 1.778, "color": "#1b2a3c"},
    "backdrop": {"key": "9d0f1e3c5a7b5b1c0e9a3f6d4c7e8a2b", "w": [1280], "ar": 1.778, "color": "#0e1622"}
  },
  "state": {"position_ms": 512000, "played": false, "play_count": 0, "last_played_at": 1795200000000, "file_id": 9901},
  "play": {"file_id": 9901, "codec": "av1", "profile": "Main", "bit_depth": 10, "hdr": null, "versions": 1},
  "prefs": {"audio_lang": "eng", "audio_title": null, "audio_channels": null, "sub_lang": null, "sub_title": null, "sub_forced": null, "sub_mode": "off"},
  "prefs_fallback": [
    {"level": "library", "audio_lang": "jpn", "audio_title": null, "audio_channels": null, "sub_lang": "eng", "sub_title": null, "sub_forced": null, "sub_mode": "on"},
    {"level": "general", "audio_lang": "eng", "audio_title": null, "audio_channels": null, "sub_lang": "eng", "sub_title": null, "sub_forced": null, "sub_mode": "auto"}
  ],
  "files": [
    {
      "id": 9901,
      "label": null,
      "part": 0,
      "available": true,
      "container": "matroska",
      "size": 312276541,
      "fingerprint": "312276541-5d0e2b7c9a41f36e8b1d4c0a7e92f5b3",
      "duration_ms": 1438080,
      "bit_rate": 1736000,
      "attachments_bytes": 759720,
      "video": {"idx": 0, "codec": "av1", "profile": "Main", "width": 1920, "height": 1080,
                "bit_depth": 10, "pix_fmt": "yuv420p10le", "fps": 23.976, "hdr": null, "transfer": null, "dv_profile": null, "dv_compat": null, "hdr10plus": false,
                "mp4_codecs": "av01.0.08M.10"},
      "audio": [
        {"idx": 1, "codec": "opus", "channels": 2, "layout": "stereo", "lang": "jpn", "title": null, "default": true, "forced": false, "comment": false, "original": true, "dub": false, "mp4_codecs": "opus", "external_id": null, "in_transcode": true},
        {"idx": 2, "codec": "opus", "channels": 2, "layout": "stereo", "lang": "eng", "title": null, "default": false, "forced": false, "comment": false, "original": false, "dub": true, "mp4_codecs": "opus", "external_id": null, "in_transcode": true}
      ],
      "subtitles": [
        {"idx": 3, "codec": "ass", "lang": "eng", "title": "Full", "default": true, "forced": false, "hearing_impaired": false, "comment": false, "original": false, "dub": false, "external_id": null, "in_transcode": true}
      ],
      "chapters": [
        {"start_ms": 0, "title": "Chapter 01"},
        {"start_ms": 90000, "title": "Chapter 02"}
      ],
      "attachments": [
        {"idx": 4, "filename": "NotoSans-Regular.ttf", "mime": "font/ttf", "size": 759720}
      ],
      "sidecar": {"ready": false, "size": null}
    }
  ],
  "prev": {"id": 4811},
  "next": {"id": 4813, "title": "Low Tide", "season": 1, "episode": 6}
}
```

| Field | Notes |
|---|---|
| `original_title` | The title in its original language, where it differs from `title`; null otherwise, and until metadata has arrived. |
| `prefs` | Films, episodes, home videos and series: the track choice to start with, the most specific that the user has (D110). For an episode that is the choice for its season, else for its series, else the user's default for the library, else the user's general default; a series starts from its own, and a film or a home video from the library's. `sub_mode` is `off`, `forced`, `auto` or `on`. `auto` means subtitles are shown when the audio is not in `audio_lang`. A choice also holds what the tracks that were chosen looked like, by which a client tells two tracks of one language apart: `audio_title`, `audio_channels`, `sub_title` and `sub_forced`, each null where the choice does not record it, as every choice made before this server kept them (7.8; `track_flags`, 3.1). |
| `prefs_fallback` | Beside every `prefs`: the user's choices at the levels behind it, in the order a client falls back on them, each with its `level`: `series`, `library` or `general` (`season` is only ever in `prefs`). A level with no choice is left out, and the general default is always the last of `prefs` and these together, so the list is empty for a user who has no other. Where the file has no track that `prefs` names, a client goes on to these, for audio and for subtitles each on its own, before it takes the file's default (`10-clients.md`, section 3, rule 5). `level` is a list that may grow (1): a client takes a level it does not know as it stands, in its place. It comes with `prefs_levels` (3.1). |
| `files` | Versions and parts. `part` 0 is a whole item. Parts 1..n play in order. The main version, whose `label` is null, comes first, then versions whose label is a number and a `p` or an `i`, such as `1080p`, the highest first, then the others by label, the letters A to Z taken as a to z. A version's parts follow each other. The card's `play` (2.1) is the first of them, or, when a file of that version is missing, the first of the first version whose files are all there. |
| `numbering` | Series only: `seasons`, or `absolute` when its files carry one running count (`06-library-and-metadata.md`, section 5). |
| `seasons` | Series only: its seasons in order, the specials last, each with its id, number, title and counts. |
| `files[].available` | False while the file is missing or its disk is away. |
| `files[].fingerprint` | The file's size and a hash of its first and last 64 KiB, as the scan read them (`00-start-here.md`, section 8). A file that is replaced has another. The addresses of its fonts and subtitle tracks carry it (7.9), and its `raw` sends it as its `ETag` (7.2). Null where the file could not be read for it. |
| `files[].attachments_bytes` | Fonts and other attachments: what a transcode with `fonts=true` sends ahead of its first frame (7.3). |
| `files[].video.fps` | Frames per second as a number. |
| `files[].video.hdr` | The kind of high dynamic range: `hdr10` for PQ, `hlg`, or `dv` for Dolby Vision, which wins over the transfer a Dolby Vision file also carries. Null for standard dynamic range. An HDR10+ file says `hdr10`: its metadata goes frame by frame (`06-library-and-metadata.md`, section 3). A card's `play.hdr` (2.1) is the same value. A list that may grow (1). |
| `files[].video.transfer`, `dv_profile`, `dv_compat`, `hdr10plus` | What `hdr` sums up, as the probe read it. `transfer` is `pq` or `hlg`, for Dolby Vision the base layer's, and null for standard dynamic range. `dv_profile` is the profile of the Dolby Vision record, such as 5, 7 or 8, and `dv_compat` what a player without Dolby Vision sees in the base layer: 0 for nothing, 1 for HDR10, 2 for SDR, 4 for HLG; both null without a record. `hdr10plus` is true when the first frame carries HDR10+. A video whose `dv_profile` is 5, or 10 or more with a `dv_compat` of 0, is not re-encoded (7.3). They come with `hdr_facts` (3.1). A card's `play` has `hdr` alone: a card is sent to a copy again only when its item changes (1, Upgrades), so a copy could not tell a fact that is absent from one it was never sent. |
| `mp4_codecs` | On the video and on each audio stream: the stream's name as a browser asks about it, for the `codecs` part of `video/mp4; codecs="…"`. Null when a page cannot be given the stream as it is: MP4 cannot carry its codec, such as DTS or MPEG-2, no browser said it plays it, as MPEG layer 2, or its profile is not one the server can name; and null on a file beside the video. For a page (7.9). |
| `files[].attachments` | Fonts and other files attached to the video. A client fetches them once, from `/files/{id}/attachments/{idx}`, and keeps them for as long as the file's `fingerprint` is the same (7.9). |
| `files[].subtitles[].external_id`, `files[].audio[].external_id` | Set when the track is a file next to the video. It is fetched from `/files/{id}/external/{external_id}`. Such a track has `idx` null. It is not probed: its `codec` comes from its extension, and is null where that does not say, and an audio file's `channels` and `layout` are null (`06-library-and-metadata.md`, section 4.7). The file's own streams come first. |
| `files[].subtitles[].in_transcode` | Whether a transcode's stream carries the track, with `subs=all` (7.3). False for a file beside the video, and for a codec that Matroska cannot hold, which the stream leaves out, such as TTML or teletext (`05-playback.md`, section 4.1). MP4's timed text is carried, as SubRip. The stream holds the tracks for which it is true in the order of their `idx`. |
| `files[].audio[].in_transcode` | Whether a transcode's stream carries the track, with `audio=all` (7.3): copied, or encoded again as AAC or FLAC where it cannot be copied (`05-playback.md`, section 4.1). False for a file beside the video, and for a codec that the server cannot read or copy, which the stream leaves out. The stream holds the tracks for which it is true in the order of their `idx`. A server before this field was added copied every track, so a client takes a missing field for true. |
| `files[].audio[]`, `files[].subtitles[]`: `comment`, `original`, `dub` | The flags a track of the file carries, as the probe read them (`06-library-and-metadata.md`, section 3): a commentary, in the work's original language, dubbed. False is not flagged and says nothing of the opposite: MP4 has no flag for the original, and a file that sets none has none. A file beside the video has all three false. A client chooses a track with them and never picks a `comment` one by default (`10-clients.md`, section 3). They come with `track_flags` (3.1). |
| `files[].sidecar` | Whether the audio-and-subtitles file exists yet (section 7.4). |
| `prev`, `next` | Episodes only, in season and episode order, specials last. An episode without a number is in its place there: after the number its decimal follows, or after the season's numbered episodes, by title. `next.episode` is null for one. |
| `match.state` | `unmatched`, `matched`, `manual`, `review`, or `ignored` for an item left unmatched on purpose (8.4). |
| `credits` | Films and series only (2.4). |
| `collection` | Films only, when the card has a `collection_id`: `{"id": 5120, "title": "Paper Comets Collection"}`. |

A series detail has `counts`, `seasons` and `credits` in place of `files`, `prev` and `next`:

```json
{
  "id": 377,
  "type": "series",
  "library_id": 2,
  "root_id": 2,
  "title": "Harbor Lantern",
  "year": 2021,
  "genres": ["Drama"],
  "numbering": "seasons",
  "counts": {"episodes": 24, "unplayed": 20, "seasons": 2},
  "seasons": [
    {"id": 378, "season": 1, "title": "Season 1", "counts": {"episodes": 12, "unplayed": 8}},
    {"id": 391, "season": 2, "title": "Season 2", "counts": {"episodes": 12, "unplayed": 12}}
  ],
  "prefs": {"audio_lang": "eng", "audio_title": null, "audio_channels": null, "sub_lang": null, "sub_title": null, "sub_forced": null, "sub_mode": "off"},
  "prefs_fallback": [{"level": "general", "audio_lang": "eng", "audio_title": null, "audio_channels": null, "sub_lang": "eng", "sub_title": null, "sub_forced": null, "sub_mode": "auto"}],
  "resume": {"id": 4812, "season": 1, "episode": 5, "position_ms": 512000},
  "credits": {
    "cast": [{"person_id": 811, "name": "Ilse Varga", "role": "Edda", "episodes": 12}],
    "crew": [{"person_id": 902, "name": "Tomas Reinholt", "role": "Creator", "department": "Writing"}]
  }
}
```

`resume` is what a Play button on the series should start: the episode in progress, the one played last if several are; else the next unplayed one, as Next up finds it (`03-data-model.md`, section 6): the first episode after the one played most recently that is neither played nor started, with specials and episodes without a number being neither where it counts from nor what it offers; else the first episode. Its `position_ms` is 0 unless it is in progress. The counts of the series and of each season carry the user's `unplayed`. An episode without a number is stepped over here, as by Next up, unless it is the one in progress (D51); `resume.episode` is null for one.

A series is one page in every client (D30). Its seasons are in this response, and the episodes of a season are `GET /items?parent={season id}`.

### 2.3 Collection

Films that belong together, as the metadata provider groups them. A collection is an item of type `collection` in one library. It exists only while that library holds two or more of its films (D33). It has a card like any item, and each of its films carries its id as `collection_id`.

Its detail is the card, its films in release order, and what its main button should start:

```json
{
  "id": 5120,
  "type": "collection",
  "library_id": 1,
  "title": "Paper Comets Collection",
  "overview": "Both Paper Comets films.",
  "counts": {"films": 2},
  "images": {
    "poster": {"key": "8a2b9d0f1e3c5a7b5b1c0e9a3f6d4c7e", "w": [342, 500], "ar": 0.667, "color": "#22313f"},
    "backdrop": {"key": "2b9d0f1e3c5a7b5b1c0e9a3f6d4c7e8a", "w": [1280], "ar": 1.778, "color": "#0e1622"}
  },
  "items": [
    {"id": 5031, "type": "movie", "library_id": 1, "root_id": 1, "title": "Paper Comets", "year": 2019, "date": "2019-03-08", "runtime_ms": 6240000, "collection_id": 5120, "available": true, "state": {"position_ms": 1980000, "played": false, "play_count": 0, "last_played_at": 1795200000000}, "seq": 1244},
    {"id": 5032, "type": "movie", "library_id": 1, "root_id": 1, "title": "Paper Comets: The Second Winter", "year": 2023, "date": "2023-11-17", "runtime_ms": 6840000, "collection_id": 5120, "available": true, "state": {"position_ms": 0, "played": false, "play_count": 0, "last_played_at": null}, "seq": 1244}
  ],
  "resume": {"id": 5031, "position_ms": 1980000},
  "seq": 1240
}
```

- `items` are whole cards, shortened here. Films of the collection that the library does not hold are not listed.
- `resume` is the first film in order that is not played.
- `PUT /items/{id}/played` on a collection marks every film in it (7.7).

### 2.4 Credits and people

The detail of a film or a series carries `credits`:

```json
{
  "credits": {
    "cast": [
      {"person_id": 811, "name": "Ilse Varga", "role": "Ida", "episodes": null,
       "image": {"key": "7e8a2b9d0f1e3c5a7b5b1c0e9a3f6d4c", "w": [240, 420], "ar": 0.6666666666666666, "color": null}}
    ],
    "crew": [
      {"person_id": 902, "name": "Tomas Reinholt", "role": "Director", "department": "Directing"}
    ]
  }
}
```

| Field | Notes |
|---|---|
| `cast` | In billing order, at most 20 (P7). `role` is the character. `episodes` is set on a series: how many episodes the person is in. |
| `crew` | At most 10 directors, then at most 10 writers, a series' creators first among them (P7). `role` is the job, or a person's jobs in one department joined with commas, such as `Screenplay, Story`; a series' creators are `Creator`. |
| `image` | On the cast and the crew: the person's photo, shaped like every image (section 6). Absent when the provider has none. A photo is always 2:3, at widths 240 and 420, so both are known before it is fetched (`06-library-and-metadata.md`, section 8). `color` is null until the photo has been fetched once; fetching it stamps nothing, so a detail kept by its `ETag` shows the colour from the item's next change. |

A person: `GET /people/{id}`.

```json
{"id": 811, "name": "Ilse Varga", "department": "Acting", "titles": 5,
 "image": {"key": "7e8a2b9d0f1e3c5a7b5b1c0e9a3f6d4c", "w": [240, 420], "ar": 0.6666666666666666, "color": "#3a2f2a"}}
```

- `department` is what the person is known for. `titles` counts the films and series on this server that credit them.
- The titles themselves are `GET /items?person=811` (4.3).
- People and credits are not part of the local copy. They arrive with a detail, and the client keeps them.

## 3. Server and sign-in

### 3.1 `GET /server`

No authentication. What a client reads first, to check an address it found (3.6) or was given.

```json
{
  "product": "runnel",
  "name": "Upstairs",
  "version": "v0.4.0",
  "instance_id": "b6c1f0a2-5d3e-4c8a-9a51-2e7f6d1c0b34",
  "epoch": "9f2c41d07b3a6e55",
  "setup_done": true,
  "api": {
    "version": 1,
    "revision": 49,
    "features": ["changes", "collections", "credits", "list", "pairing", "prepare", "min_client", "no_route", "encoder_trips", "transcode_ended", "backup", "held_builds", "busy_holders", "prepare_limit", "progress_seq", "extracts", "in_transcode", "epoch", "media_token", "token_scope", "sign_out_others", "move_roots", "track_flags", "card_order", "state_file", "card_play", "sync_total", "library_formats", "card_season", "body_limit", "if_seq", "idempotency", "auto_slots", "vp9_av1", "nightly_copy", "browser_streams", "library_access", "home_pick", "import_added", "play_failures", "server_log", "hdr_facts", "dolby_vision", "folded_titles", "meta_language", "same_series", "prefs_levels", "match_now", "unlisted"],
    "min_client": {"runnel-web": "0.0.0", "runnel-androidtv": "0.0.0", "runnel-android": "0.0.0", "runnel-ios": "0.0.0", "runnel-desktop": "0.0.0"}
  },
  "transcode": {"hw": "vaapi", "video": ["hevc", "h264", "vp9", "av1"], "depth10": ["hevc", "vp9", "av1"], "slots": 16, "slots_auto": true}
}
```

- `product` is always `runnel`. It is how a client knows that what answered is a Runnel server.
- `version` is a release's tag, such as `v0.4.0` or `v0.4.0-rc.1`, and `dev` for a build from source (`02-architecture.md`, section 12).
- `name` is the server's name, which an admin sets (8.1). Until one is set it is the machine's host name. Clients show it where a server is chosen and on the server chip.
- `instance_id` is the server's own: made at its first start and kept in its database, so a database made anew at the same address has another, and a copy of the database put back has the same.
- `epoch` is the epoch of the server's change sequence (section 5; D60, D73): a short text, made at random, which a client compares and reads nothing from. It is 16 hexadecimal digits in this release; a client takes any text of up to 64 characters that needs no escaping in an address. Every start of the server makes a new one. An app's copy is of one epoch, and the server says whether a copy of an epoch before its own carries on: it does after a clean stop, and it does not after a stop that was not clean, or when the database is not where the last clean stop left it, as a copy put back is (`03-data-model.md`, sections 4 and 7). The sequence may then have gone back. The ids have not: such a start counts them on from the time, so an id names what it named, or nothing (D92).
- **A client's copy belongs to one `instance_id` and one person, and is of one `epoch`: the one that the last page of `/changes` it applied carried.** What it keeps by id (the copy of section 5, the details it fetched, and anything it has still to send that names an id) it keeps with the three. It drops all of it when the `instance_id` here is another, when another person signs in, and when a page of `/changes` says `reset` (section 5). Images stay: their key is made from where an image came from, never from an id (section 6).
- **Another `epoch` here than the copy's is not a reason to drop the copy.** It says that the server has started since the copy last synced, and no more. Whether the copy carries on is the answer of `GET /changes` to the copy's own `epoch` and `since`. A call that names an id needs no look at the epoch first, also after a copy of the database was put back: an id names what it named, or nothing, and a call for one that is gone is answered `404` (D92). That rests on the server's clock, and a machine set back with its memory, which makes no start, is outside it (`03-data-model.md`, section 4).
- `setup_done` is false while no person exists. The web interface then opens the first run (3.4).
- `transcode` is what the server found it can encode when it last checked (see `05-playback.md`, section 8). A client asks only for what is listed. `video` lists the codecs that encode here in any way, in the order `hevc`, `h264`, `vp9`, `av1`, which says nothing of which to prefer: a client picks by what its device decodes (`10-clients.md`, section 3, rule 16). `depth10` lists those that encode at 10 bits, among them. A client takes a codec it does not know as `other` (D61), so a client written before `vp9_av1` reads a server's list that holds them without failing. A server that can encode nothing answers `{"hw": "none", "video": [], "depth10": [], "slots": 0, "slots_auto": false}`. `slots` is the most transcodes that run at once. With `slots_auto` true no number is set, and the machine decides how many run, up to the 16 that `slots` says (D76; `05-playback.md`, section 4.4). With it false, `slots` is the number an admin set.
- `api.features` lists only what this server has built, so a client can tell an older server from a newer one. Each addition to the API has one name, added in the change that builds it. The names so far:
  - `changes`: the change feed (5).
  - `collections`: collections as items (2.3).
  - `credits`: cast and crew, and a person's page (2.4, 4.8).
  - `list`: My list (4.7).
  - `pairing`: pairing by code (3.3).
  - `prepare`: the hint that a file is about to be played (7.5).
  - `min_client`: the `X-Runnel-Client` header, `api.min_client`, `api.revision` and the code `client_too_old` (1).
  - `no_route`: the code `no_route` for a call that is not built yet (9).
  - `encoder_trips`: `tripped` in `GET /admin/encoders`, the rungs that transcodes skip now (8.7).
  - `transcode_ended`: `transcode_ended` in `GET /admin/sessions`, why a session's transcode ended (8.7).
  - `backup`: `POST /admin/backup`, a copy of the database on request (8.9).
  - `held_builds`: a build never deletes an item (D59). An id in `deleted` of `/changes` can come back, with the rows that hang on it (5); `held` in `GET /admin/libraries` and `allow_removes` in `POST /admin/scan`, for a scan whose changes wait for an admin (8.2); `stray` in the review list (8.4).
  - `busy_holders`: `holders` in a transcode's `503 busy`, who holds each slot, and a stream stalled for a minute that gives its slot up, `evicted` in `transcode_ended` (7.3, 8.7).
  - `prepare_limit`: a token starts one transcode's warm-up every 3 seconds, and a `prepare` sooner is `429 too_many`; another device's transcode `prepare` is `503 busy` while a warm-up is held, and does not replace it (7.5).
  - `progress_seq`: `seq` in a progress report, its place in its session, by which a report older than one the server took changes nothing; and the `stats` of the report that ends a playback, which replace the first ones in the start-time log (7.6; D64).
  - `extracts`: a file's fonts and text subtitle tracks as files, `GET /files/{id}/attachments/{idx}` and `GET /files/{id}/subs/{idx}.ass`, under addresses that carry `files[].fingerprint`, and the code `extract_failed` (7.9, 2.2); a transcode's warm-up never carries fonts, and is claimed with `fonts=false` (7.5; D67).
  - `in_transcode`: `files[].subtitles[].in_transcode`, whether a transcode's stream carries a subtitle track (2.2). With it a transcode maps subtitles by codec, converting MP4's timed text and leaving out what Matroska cannot hold, is upright and progressive, and counts its times from the file's start (7.3). A server that also sends `files[].audio[].in_transcode` maps sound by codec too.
  - `epoch`: `epoch` here, the `epoch` parameter of `GET /changes` with `epoch` and `instance_id` in its answer, a copy carried on from an epoch before the server's, and the epoch in every `ETag` (1, 5). A server without this name never tells a copy to start again for a sequence that went back: a client that keeps a copy needs it.
  - `media_token`: `POST /auth/media-token`, and a `t` in a media call's address that takes a media token only: a device's token there is `401` (1, 3.5; D62).
  - `token_scope`: a token's `scope`, `full` or `playback`: in the answer of every sign-in and in every list of devices, as `scope` in `POST /auth/pair/approve`, where a pairing gives `playback` unless more is asked, and with the code `playback_only` (3.2, 3.3, 9; D62).
  - `sign_out_others`: `sign_out_others` in `PUT /auth/me/password`, which signs the person's other devices out with the change (3.5).
  - `move_roots`: `move_roots` in `PATCH /admin/libraries/{id}`, a folder of a library at another path, with nothing deleted (8.2).
  - `track_flags`: a track choice that keeps the audio track's title and channels and the subtitle track's title and forced flag, `audio_title`, `audio_channels`, `sub_title` and `sub_forced` in the body of `PUT /items/{id}/prefs` and `PUT /auth/me/prefs`, and in every `prefs` the server sends (7.8, 2.2, 5); and `comment`, `original` and `dub` on `files[].audio[]` and `files[].subtitles[]` (2.2). A client that sends the four checks for the name first: a server without it ignores them, and keeps a language.
  - `card_order`: `sort_title` on every card, and `episode_order` on an episode without a number whose name gives a decimal, in every list and in the feed (2.1, 5).
  - `state_file`: `file_id` in watch state, the file a playback last saved it from: on cards and details, in the feed's `state`, in `previous`, and taken by Undo (2.1, 5, 7.7).
  - `card_play`: `play` on a card that can be played: the file Play starts with, its video's codec, profile, bit depth and HDR, and how many versions the item has (2.1).
  - `sync_total`: `total` on a page of `GET /changes` from `since=0`, how many items the copy will hold (5).
  - `library_formats`: `formats` in `GET /libraries`, the kinds of video each library holds (4.1).
  - `card_season`: `season_id` on an episode's card and detail, the season that holds it (2.1).
  - `body_limit`: the limits on a request's body, 4 KiB for the calls that need no token and 64 KiB for the rest, and `413` with the code `too_large` for a larger one (1, 9).
  - `if_seq`: `seq` in the answer of a mark with `?return=previous`, and `if_seq` in `PUT /items/state`, which leaves the items whose state was written after it and answers `skipped` (7.7).
  - `idempotency`: the `Idempotency-Key` header of the calls that mark items played or unplayed, and `Idempotent-Replayed` in the answer to a retry (7.7).
  - `auto_slots`: with no number set, as many transcodes at once as the machine keeps up with: `slots_auto` here and in `GET /admin/stats`, `reason` in a transcode's `503 busy`, `full` in `in_use`, and `speed` and `behind` of a session's transcode (7.3, 8.7; D76).
  - `vp9_av1`: `v=vp9` and `v=av1` in a transcode and in its `prepare`, `vp9` and `av1` in `transcode.video` and `transcode.depth10`, and twelve rows in `GET /admin/encoders` (7.3, 8.7; D77).
  - `nightly_copy`: `nightly_copy` in `GET /admin/stats`, the last nightly copy of the database when it failed (8.7; D93).
  - `browser_streams`: `GET /files/{id}/video.mp4` and `audio.mp4`, fragmented MP4 for a page; `GET /files/{id}/external/{external_id}.ass`; `mp4_codecs` on `files[].video` and `files[].audio[]`; and `container` and `extract` in `prepare` (7.9, 2.2, 7.5).
  - `library_access`: per-person library access: `libraries` on `GET /admin/users`, `POST /admin/users` and `PATCH /admin/users/{id}`, enforced across all content, media and change-feed routes (4, 5, 8.6; D99).
  - `home_pick`: `GET /home/pick`, one per-person daily pick of a visible film or series for the top of Home (4.2; D103).
  - `import_added`: `added`, `listed` and `favorites_left_out` in the report of `GET /admin/import/jellyfin`: the days that items were added there, and the favourites that went onto My list (8.5; D115).
  - `play_failures`: `outcome`, `reason`, `error` and `tried` in `GET /admin/playlog`, which also has a row for a start that failed, a `503 busy`, a fall down the ladder and a stream that died (8.7; D116).
  - `server_log`: `GET /admin/log`, the server's last log lines (8.7).
  - `hdr_facts`: `transfer`, `dv_profile`, `dv_compat` and `hdr10plus` on `files[].video` (2.2).
  - `dolby_vision`: `reason` `"dolby_vision"` in a `409 unsupported`, for a Dolby Vision video that the server cannot map and does not re-encode (7.3; D117).
  - `folded_titles`: `sort_title` and searches leave out the marks of Latin letters, and a search of one or two letters reads original and alternative titles too (2.1, 4.5; D119). The items whose `sort_title` that changed were stamped once.
  - `meta_language`: `metadata_language` in `GET /admin/settings`, the language of titles and details and the country of age ratings (8.1; D120).
  - `same_series`: the reason `same_series` and `same_as` in `why` on the review list, for a series that shares a provider's id with another of its library (8.4; D121).
  - `prefs_levels`: a track choice for a season and a default for a library, beside a series' choice and the general default: `prefs_fallback` in a detail (2.2); a season's id in `PUT` and `DELETE /items/{id}/prefs`, with `season_only` in the first, and `PUT` and `DELETE /libraries/{id}/prefs` (7.8); `libraries` and `seasons` in `GET /auth/me/prefs` (7.8); `season_prefs` and `library_prefs` in `GET /changes` (5; D110).
  - `match_now`: `GET /admin/items/{id}/match`, a film's or a series' match with the numbering and the offsets kept with it; and `changed` in the answer of `PUT` and `DELETE` there, which is false where a match that the item has already was saved (8.4).
  - `unlisted`: `GET` and `PUT /admin/items/{id}/unlisted`, the episodes of a matched series that the provider does not list, and leaving them as they are; and the reason `unlisted`, with `episodes`, on the review list (8.4).
- **A rename has no name here.** D75 changed some names before any app used them: `expires_in_ms` and `poll_every_ms`, the prefs call and the call that marks several items, and the spelling of a boolean. The API has the new names and no others, and `features` does not say which server has them: a client written against this document uses them.
- `api.revision` is a whole number that rises by one with each name in `features`. A client is built against one, and a server below it is too old for that client: the client says so, and does not go on to call what that server may not have.
- `api.min_client` gives, for each official client (3.2), the oldest version this server still serves. `0.0.0` serves every version. A client below it is refused with `client_too_old` (1), and a client that reads this first can say so before it has made a call.

### 3.2 Password sign-in

`POST /auth/login`

```json
{"name": "ada", "password": "correct horse", "device": {"id": "0b7e6c1e-52a4-4a0e-8f4e-6f0d3d2a9c11", "name": "Living room TV", "client": "runnel-androidtv/1.0.0"}}
```

Returns `200`:

```json
{"token": "rn_Jp3mK0c5Xq8sTn2vYw7zBf4hLr9dGa6eUi1oCx0", "scope": "full", "user": {"id": 1, "name": "ada", "is_admin": true}}
```

- `name`, `password` and `device.id` are needed. `device.id` has at most 200 bytes, `device.name` and `device.client` at most 100.
- A device id is made once by the client and kept. Signing in again from the same device and user replaces that device's earlier token.
- `client` is the app and its version: `runnel-web`, `runnel-androidtv`, `runnel-android`, `runnel-ios` or `runnel-desktop`, then a slash and the version. A client from somewhere else sends its own name.
- A device can hold several people's tokens, one each, and offer a picker between them (`design/00-design-system.md`, DS1). The server has no picker of its own: a token is one person on one device.
- `scope` is what the token may do (D62). A `full` token does everything its person may. A `playback` token does what a person does to browse and to watch: the library, playing, progress, lists, and their own settings and account (3.5). It takes no call of administration (section 8), whoever the person is, and it gives out no more than it holds (3.3). Nor does it end a sign-in that holds more: it signs out itself and its person's other `playback` devices, and no `full` one (3.5). What it is refused is `403` with code `playback_only`. A password sign-in gives `full`, and so does the first run (3.4). Pairing gives `playback` unless more is asked (3.3). A token made before tokens had a scope is `full`.
- A client that reads a `scope` it does not know takes its token for a `playback` one, and offers no administration. The server reads a scope it does not know the same way.
- Wrong name or password is `401` with code `wrong_login`, and so is a person who signs in by pairing only. Five failures a minute from one address is `429`, with `Retry-After`. A sixth try within the minute is refused before its password is checked. A try counts from when it arrives until its password is found right, so of more than five sent at once from one address, the sixth and those after it are refused too.
- A name takes 120 failures in ten minutes from all addresses together, then `429` with a `Retry-After` of up to 600 seconds, whether or not anyone has that name (D112; `02-architecture.md`, section 10). Devices that are signed in are not affected, and a pairing (3.3) still lets a device in.
- A password has at least ten characters. Setting a shorter one, anywhere, is `400` with code `weak_password`.

### 3.3 Pairing by code

For a TV, where typing a password with a D-pad is slow.

1. The TV calls `POST /auth/pair/start` with its `device` object, as in 3.2. No authentication.

   ```json
   {"code": "K7Q2M9", "secret": "s_4f8a1c2e9b7d60358c1e2a9f7b3d6e04", "expires_in_ms": 600000, "poll_every_ms": 2000}
   ```

2. The TV shows the code, and a QR code for `http://<host>:8610/pair?code=K7Q2M9`, at the address the TV itself reached the server by.
3. Someone already signed in enters the code on their own device, which looks it up: `GET /auth/pair/K7Q2M9`.

   ```json
   {"code": "K7Q2M9", "device": {"name": "Living room TV", "client": "runnel-androidtv/1.0.0"}, "expires_in_ms": 412000}
   ```

   Their screen shows the device's name and client, so they see what is being let in before they approve.
4. They approve it: `POST /auth/pair/approve` with `{"code": "K7Q2M9"}`, which answers `204`. That signs the TV in as the approving user, with a `playback` token (3.2): a paired device is often the most shared one in a house, and it browses and plays with that. `"scope": "full"` asks for a `full` token instead, on purpose, and any other value but `playback` is `400`. An admin may add `"user_id"` to sign it in as someone else; anyone else doing so gets `403`, and an id that no user has `400`. No token gives out more than it holds: a `playback` token approves a device as its own person and as `playback`, and one that asks for `full`, or for someone else, gets `403` with code `playback_only`. A code approved already is `409` with code `conflict`. On the server's own shell, `runnel pair approve K7Q2M9 --user ada` does the same, with the local admin token, which takes the lookup and needs `user_id` on the approval. It gives `playback` too, and `--full` asks for `full`.
5. The TV polls `POST /auth/pair/poll` with `{"code": "K7Q2M9", "secret": "s_4f8a1c2e9b7d60358c1e2a9f7b3d6e04"}`.
   - `202` with `{"waiting": true}` while it waits.
   - `200` with the same body as a password sign-in, once, with the `scope` the approval gave. The pairing is then spent.
   - `410` with code `expired` after ten minutes or once spent.
   - `404` for a code that no device waits with, or a secret that is not the code's. An approval that went with a change of password (3.5) leaves no code: the device starts again.

Codes are six characters from an alphabet without look-alikes (no 0, O, 1, I, L). A code is taken as typed in small or capital letters, with spaces or dashes. The secret is `s_` and 32 hexadecimal characters, and only its SHA-256 is stored. Only the device that holds the secret can collect the token.

- The lookup answers `404` when no device waits with that code, and `410` with code `expired` for a code that ran out or was spent. An expired code is remembered for an hour, so the two can be told apart.
- One token may look up or approve ten codes a minute, then `429` (P7).
- A poll has no sign-in and no limit, because a waiting TV asks every two seconds and two of them may share one address. A poll that is not answered with a token is answered from a read, without the writer, so asking often costs a read and takes nothing from a write that another request waits for; only the poll of an approved code writes, once.
- At most 20 pairings wait at once, five of them from one address, and one address may start ten a minute (P7, D112). Beyond that `pair/start` answers `429`, with `Retry-After`. A pairing counts for its address until it is approved or runs out, so a device that asks for a sixth code in ten minutes, with none approved, waits for the first to run out. Behind a reverse proxy that no admin named, the address is the proxy's (`02-architecture.md`, section 10).
- Admins can list what is waiting (8.6). That says a device is waiting, not whose it is, and not with which code. A code is approved only by someone who sees it on the device's own screen.

### 3.4 The first run: `POST /setup`

A new server has no person, so nobody can sign in. While that is so, `GET /server` says `"setup_done": false`, and this one call makes the first person, who is an admin. It needs the setup code (D35).

The server makes the code when it starts without people and prints it in its log. A later start without people keeps the same code. `runnel setup-code` prints it again, from `GET /admin/setup-code`, which takes the local admin token only: an admin's token is `403`, and once a person exists it is `409` with code `setup_done`. The code is eight characters from the pairing alphabet, shown in two groups of four: `K7Q2-M9XD`.

```json
{"code": "K7Q2M9XD", "name": "ada", "password": "correct horse", "device": {"id": "5e1c9a70-3b2d-4f6a-8c11-9d0e7f2a4b63", "name": "Firefox on Linux", "client": "runnel-web/0.1.0"}}
```

Returns `200` with the same body as a password sign-in, and a `full` token. The rest of the first run uses the ordinary calls of section 8 with that token: a library, the metadata key, the encoder check.

- The code is accepted in either case, with or without the hyphen.
- A wrong code is `403` with code `wrong_code`, whatever the password: the code is checked first. Five wrong codes a minute from one address is `429` (P7), and tries count as they do at a sign-in (3.2).
- `400` with code `weak_password` for a password under ten characters, and `400` for a name or a device as `POST /admin/users` (8.6) and sign-in (3.2) refuse them.
- `409` with code `setup_done` once a person exists. The code is deleted when the first person is made, here or by `runnel user add`.

### 3.5 A person's own account

| Call | What it does |
|---|---|
| `GET /auth/me` | The user and the device of the token: `{"user": {"id": 1, "name": "ada", "is_admin": true, "has_password": true}, "device": {…}}`, the device shaped as in the list below. |
| `POST /auth/logout` | Revokes the token it is called with, and its media tokens with it. `204`. |
| `POST /auth/media-token` | A media token for the device that asks, to put in a media call's address: `{"media_token": "rm_…", "expires_in_ms": 43200000}`. Below. |
| `PUT /auth/me/password` | `{"current": "…", "new": "…", "sign_out_others": true}`. `204`. A wrong `current` is `401` with code `wrong_login`, counted with failed sign-ins, and limited with them by address. Over all addresses it is counted for the person, 120 in ten minutes, and apart from tries at their name, which so cannot block it (D112). With `"sign_out_others": true` the change signs the person's other devices out: every token of theirs but the one that asks, in the same step as the password. The same step takes back every pairing approved as them that no device has collected (3.3), whoever approved it, so that no device comes in afterwards on an approval given before the change: its poll answers `404`. Without it tokens and approvals stay valid, and a device is signed out from the list below. Either scope may make the change, since it needs the current password. The web interface asks for it unless the person turns it off (D62). Someone who has no password yet, because they sign in by pairing only, gets `403` and asks an admin to set one. |
| `GET /auth/me/devices` | The person's signed-in devices, the one used last first. |
| `DELETE /auth/me/devices/{id}` | Signs one of them out. `204`, and `404` for a device that is not the person's. A `playback` token signs out itself and the person's other `playback` devices. For a `full` device it gets `403` with code `playback_only`, and the device stays signed in: that takes a `full` token, or the change of password above (3.2). |
| `GET /auth/me/prefs`, `PUT /auth/me/prefs` | The general track default, and the libraries, series and seasons with a choice of their own (7.8). |

```json
{"devices": [
  {"id": 12, "name": "Living room TV", "client": "runnel-androidtv/1.0.0", "scope": "playback", "signed_in_at": 1794000000000, "last_used_at": 1795200000000, "current": false},
  {"id": 15, "name": "Firefox on Linux", "client": "runnel-web/0.1.0", "scope": "full", "signed_in_at": 1795100000000, "last_used_at": 1795203000000, "current": true}
]}
```

`last_used_at` is written at most every ten minutes (P7). It is a rough time, not a log. `scope` is the token's (3.2).

**A media token** is for an address that a player opens without a header, as `mpv` does with `…/files/9901/raw?t=rm_…` (D62). `POST /auth/media-token` takes no body and answers `200`:

```json
{"media_token": "rm_AAAAAAAAAA8AAAGh_QMUwOSgds1qR-Rcac6k7SprNj-uBdLkxynbz0DbkEcoJtV5", "expires_in_ms": 43200000}
```

- It is good in the `t` of a media call (1), for what its person may play, and for nothing else. No other call reads a `t`, and a media token sent as a bearer token is `401`, as any token that is not a device's.
- It is its device's: the person and the device of the token that asked. A stream opened with it counts as that device's, for the transcode slot, a warm-up's ticket and the session list (7.3, 7.5, 8.7).
- It ends `expires_in_ms` milliseconds after the answer, which is twelve hours, a figure to confirm in use (D62). It ends at once when its device is signed out: by `POST /auth/logout`, from a list of devices, by an admin, by the device signing in again, by a change of password that signs the others out, or with its person. Then it is `401`.
- A token is read when a request starts. A stream that is running when its media token ends goes on; the next request with it is `401`, and a seek in a file played as it is (7.2) is a next request. A client asks for a new one then, or before, and opens the address again.
- Each call answers a new token, and the ones before it stay good until their own end. Either scope may ask. The call stores nothing and writes nothing: the server signs the token with a key that it keeps in its data directory, so a media token lasts through a restart (`02-architecture.md`, sections 7 and 10).
- It is `rm_` and 64 characters that need no escaping in an address. A client keeps it as it comes and reads nothing from it.
- A client that can send the header does, and needs no media token: an app's own player, and a page's requests (7.9).

### 3.6 Finding a server on the local network

Built, and still a proposal until it has been tried with a real TV (P6).

- The server announces itself by DNS-SD over multicast DNS (RFC 6763, RFC 6762), as one service of type `_runnel._tcp` on its HTTP port. The code is `internal/discover`, on the standard library.
- The service's text record carries `name` (the server's name), `version` and `id` (the instance id). That is what "Choose a server" lists before any request is made.
- The service's instance name is the server's name, cut to the 63 bytes of a label. When another server on the network has it, this one is "Larkspur (2)". The name in the text record stays, and it is the one that an app shows.
- The host name in the service record is the server's own, `runnel-` and the start of its instance id. It is not the machine's name, which Avahi or another responder on the machine may hold.
- A client that finds one calls `GET /server` at that address and checks `product` and `instance_id` before it offers the server.
- It answers on every interface that is up, can multicast, and has an IPv4 address, up to 16 of them, and gives each network its own addresses, up to 12. It speaks IPv4 only. With `RUNNEL_LISTEN` on one address, only the network with that address is answered. On a loopback or an IPv6 address the server is not announced.
- A name an admin changes is announced at once. When the server stops it says so, and a search that starts after that does not find it. The TV app's list is that of one search: what it has found stays in it until the search starts again.
- This reaches the local network only. It does not cross subnets or leave a container's private network. So every client also takes a typed address, and away from home that is the only way (D32).
- In a container it needs the host's network. `RUNNEL_DISCOVERY=off` turns it off (`02-architecture.md`, section 6).
- An app has to be allowed onto the home network before it can look, or connect to an address there at all. On Android 17 and later that is the local network permission, or the system's own service picker. On Apple systems the app declares the service and the system asks once. What the screens do when the answer is no is in `design/mobile.md`, section 1.
- On Android before T extensions 7, an app must also hold a Wi-Fi multicast lock while it looks. Later the system does it for the app in front (Android's documentation of `NsdManager`).

**What it does with what others send.** Anyone on the network can write to it. A message is read within its own size, whatever its counts say, and only what is about the server's own names is kept. What it sends is limited, whoever asks and however often: a record is multicast at most once a second on a network, or four times a second to defend a name. An answer to one host goes only to an address of that network, and at most ten go out a second in all. An answer is longer than its question, so a forged question can have some 3 KB a second sent to a host of the same network, and no more. Nobody's questions keep another's from being answered: past 64 that wait, the answers go to the whole network together, and so does one that is past the ten a second. Only a plain DNS resolver, which hears nothing but what is sent to it, can go without an answer then, and asks again. Nothing it is sent can stop the server. A host that claims the server's name again and again makes it take other names, more and more slowly.

## 4. Library

**Library access** (D99). Every library, browsing, search, genre, person, playback, progress, played, list, preference and `/changes` call is filtered to the signed-in person's allowed libraries. Admins, and people on all libraries, see every library. A person on a picked list sees only those libraries: a hidden library, item, person with no visible titles, or file answers `404` (`not_found`), as a missing one does, and writes to hidden items are refused with `404` (or skipped in a batch). A file belongs to the library of its folder, so an item's `files` and a card's `play` leave out any file whose folder is in a hidden library. Watch state, My list and track choices for a hidden library are kept and return with access.

### 4.1 `GET /libraries`

```json
{"libraries": [
  {"id": 1, "name": "Films", "kind": "movies", "new_on_home": true, "items": 3120, "unplayed": 212,
   "formats": [{"codec": "hevc", "bit_depth": 10, "files": 2210}, {"codec": "h264", "bit_depth": 8, "files": 1004}],
   "roots": [{"id": 1, "available": true}], "seq": 1190},
  {"id": 2, "name": "Anime", "kind": "shows", "new_on_home": true, "items": 241, "unplayed": 9,
   "formats": [{"codec": "av1", "bit_depth": 10, "files": 3920}, {"codec": "hevc", "bit_depth": 10, "files": 2104}],
   "roots": [{"id": 2, "available": true}, {"id": 3, "available": false}], "seq": 1259}
]}
```

- Returns only the libraries the signed-in person may see.
- `kind` is `movies`, `shows`, `mixed` (`06-library-and-metadata.md`, section 4.10) or `videos`, home videos (4.11 there).
- `new_on_home` is false when an admin keeps the library's new items off Home's Recently added (D56; 4.2).
- `items` counts films, series and home videos, not episodes.
- `unplayed` is the signed-in user's: films and home videos not played, or series with an episode not played outside the specials, not counting episodes without a number (D51).
- `formats` are the kinds of video the library holds, for a client's playback settings, which list the formats it would convert and those it would play as they are (D37): each `codec` and `bit_depth` of a video stream, named as `files[].video` names them (2.2), with how many `files` have it, the most first. A file counts by its first video stream, as the detail shows it, once it has been probed, while it is there and plays an item that is there. Every version and every part is a file. A value the probe did not give is null. `[]` for a library with no such file yet.
- `roots` are the library's folders. `available` is false while a folder is away, for example a disk that is not mounted. Every item built from that folder (`root_id` on its card) is then unavailable, whatever its own `available` says. Paths are not shown here: they are for admins (8.2).

### 4.2 `GET /home`

The first screen in one response. Parameters: `limit` (each row, default 20, at most 200), `library` (optional).

```json
{
  "continue": [{"id": 4812, "type": "episode", "library_id": 2, "title": "The Quiet Morning", "series_id": 377, "series_title": "Harbor Lantern", "season": 1, "episode": 5, "runtime_ms": 1440000, "state": {"position_ms": 512000, "played": false, "play_count": 0, "last_played_at": 1795200000000}, "seq": 1259}],
  "next_up": [],
  "recent": [{"id": 377, "type": "series", "library_id": 2, "title": "Harbor Lantern", "year": 2021, "counts": {"episodes": 24, "unplayed": 20, "seasons": 2}, "new_episodes": 2, "added_at": 1795100000000, "seq": 1258}],
  "list": [{"id": 5031, "type": "movie", "library_id": 1, "title": "Paper Comets", "year": 2019, "listed_at": 1795150000000, "seq": 1244}]
}
```

- `continue`: started and not finished, most recent first.
- `next_up`: for each series, the first episode that is not played after the one played most recently, as `03-data-model.md`, section 6, finds it. The series played most recently comes first. A series whose next episode is started has no entry: that episode is in `continue`. Specials and episodes without a number (D51) are neither where it counts from nor what it offers, so a special watched last does not move the entry back.
- `recent`: what was added in the 30 days before the start of today (P7), newest first. Films and home videos are as they are. Episodes are folded into their series, which is placed at the time of its newest episode, and `new_episodes` counts the episodes added in those days. Nothing in that time leaves the row empty. Asked for every library, it leaves out the libraries whose `new_on_home` is false (4.1); asked for one of them with `library`, it keeps it (D56). A client that draws Home from its own copy (section 5) does the same.
- `list`: My list, newest first (4.7).
- `library` keeps every row to one library. `404` for a library that does not exist.
- Home's `ETag` also carries the day, so that it moves when Recently added does.

The cards are shortened here. They are whole cards, so every card carries its `overview` and `genres`, and every card of a film, an episode or a home video carries its `play` (2.1), so that Play on Home starts without another request.

#### `GET /home/pick`

One pick for the top of Home, chosen by the server once a day per person (D103). The TV asks for up to eight consecutive picks for its large-card row (D108). Optional parameter: `skip` (a whole number, 0 or more, default 0). Any other parameter, or a `skip` that is not a non-negative whole number, is `400`.

The web asks for three consecutive picks at a time, `skip`, `skip + 1` and `skip + 2`, for the row of cards at the top of its Home, and its Shuffle adds 3 (D127). The order goes round at `count`, so a client that asks for several drops an item it has already, and since each answer is chosen on its own, it compares their `day`.

```json
{
  "day": "2026-12-28",
  "count": 37,
  "pick": {
    "item": {"id": 377, "type": "series", "library_id": 2, "title": "Harbor Lantern", "year": 2021, "overview": "A storm closes the harbor.", "genres": ["Drama"], "counts": {"episodes": 24, "unplayed": 20, "seasons": 2}, "seq": 1258},
    "play_item": 4812,
    "play_position_ms": 0
  }
}
```

With nothing eligible to offer:

```json
{"day": "2026-12-28", "count": 0, "pick": null}
```

- `day` is the server's local date (`YYYY-MM-DD`).
- `count` is how many items are eligible for the signed-in person.
- `pick.item` is a whole card (2.1), shortened in the example above, with the signed-in person's `state`, `counts`, `listed_at`, `overview`, `genres` and `images`.
- `pick.play_item` is what Play starts: the film itself, or for a series the episode `resume` of `GET /items/{id}` names (2.2: the one in progress, else the next unplayed one, else the first). If that episode cannot be played now (its file is missing, its library folder is away, or its file lies in a library the person cannot see), `play_item` is the first episode of the series that can.
- `pick.play_position_ms` is the signed-in person's saved position in `play_item`, or 0 when `play_item` is not in progress.
- **Eligible items:** a film or a series that is not gone, in a library the signed-in person can see, with at least one file present now (the file is not missing, its library folder is not away, and the folder belongs to a library the person can see). Home videos, episodes and collections are never picked. If any eligible item has a backdrop, only those with a backdrop count; otherwise all of them do. `new_on_home` (D56) is about new items, so it does not apply here.
- **Order:** the server orders the eligible items deterministically from the person's id, `day` and each item's id, so the same three give the same place on every device and after a restart, while another day or another person gives an unrelated order. The pick is the item at `skip` modulo `count`. Watch state plays no part in the order: watched, half-watched and unwatched titles are picked alike, and playing or marking an item never changes the day's pick.
- Sends a weak `ETag` that carries `day` and `skip`, with `Cache-Control: private, no-cache`, answering `304` when nothing changed.

### 4.3 `GET /items`

| Parameter | Meaning |
|---|---|
| `library` | Library id. Required unless `parent`, `series`, `ids`, `genre`, `list`, `collection` or `person` is given. |
| `type` | `movie`, `series` or `video` at the top of a library; left out, the library's own kind: films in a films library, series in a shows library, both in a mixed one, home videos in a home-videos library. `season` or `episode` below a parent. With `genre`, `list` or `person` and no `library`: `movie`, `series` or `video` to narrow it, all of them when left out. |
| `parent` | Children of an item: the seasons of a series, the specials last, or the episodes of a season, in order. |
| `series` | With `type=episode`: every episode of a series in one list. |
| `ids` | Comma-separated ids, at most 200. For refreshing a few cards. It goes alone. The cards come in the order asked for, once each, and an id that no item has is left out. |
| `genre` | One genre name. Without `library`: the films and series of every library. |
| `list` | `true`: what the signed-in user has on My list (4.7). Unavailable items are included. It does not go with `library`, `parent` or `series`. `false` is as if it were left out. |
| `collection` | A collection's id: its films. It needs no `library`, and `type` can only be `movie`. `404` for an id that is not a collection's. |
| `folder` | In a home-videos library only: the videos directly in one folder below the library's folders, such as `2019/Summer`; empty for those at the top. A slash at either end is ignored. Folders of the same path in two of the library's folders are one. `400` with another kind of library or another `type`. |
| `person` | A person's id: the films and series that credit them, newest first unless `sort` says otherwise. Each card gains `credit`, the credit of theirs the title shows first, such as `{"kind": "cast", "role": "Edda", "episodes": 12}`; `episodes` only on a series. It needs no `library`. `404` for an id that is not a person's. |
| `played` | `true` or `false`. For series, `false` means some episode outside the specials, and with a number (D51), is unplayed. |
| `sort` | `title` (default), `added`, `date`, `rating`. Episodes default to season and episode order. With `list` there is also `listed`, its default. With `collection` and `person` the default is `date`. A series was `added` when its newest episode was. `date` is the release date, or the year where that is not known. Items without a date or a rating come last, in either order. Items that sort the same go by title. |
| `order` | `asc` or `desc`. Defaults to `asc` for `title` and `desc` for the others, except with `collection`, where `date` runs `asc`. |
| `limit` | 1 to 1000, default 100. |
| `cursor` | From `next` of the page before. A cursor goes with the sort and order it came from. |
| `offset` | In place of `cursor`, not with it: leave out this many rows. For a grid that jumps to a letter (below). |

```json
{"items": [{"id": 377, "type": "series", "library_id": 2, "title": "Harbor Lantern", "year": 2021, "counts": {"episodes": 24, "unplayed": 20, "seasons": 2}, "seq": 1258}], "next": "eyJ0IjoiaGFyYm9yIGxhbnRlcm4iLCJpIjozNzd9", "total": 241}
```

`total` is sent on the first page, and on every page asked for with `offset`.

`parent` and `series` take `type`, `limit` and `cursor` only, and one of them alone, with an id: any other parameter, both together, and one that is empty are `400`.

**Letters.** A client with a local copy jumps to a letter by itself. One without, such as a browser, asks `GET /items/letters`, with the same `library`, `type`, `genre`, `played`, `list` and `folder` as the list it shows. The answer is for that list sorted by title:

```json
{"total": 3120, "letters": [{"letter": "#", "offset": 0, "count": 12}, {"letter": "A", "offset": 12, "count": 240}, {"letter": "B", "offset": 252, "count": 198}]}
```

- `letter` is `A` to `Z`, `#` for titles that sort before A (digits and signs), and `~` for titles that sort after Z (other scripts). A title that begins with an accented Latin letter is under the plain one. A letter without titles is left out.
- `offset` is where the letter begins. The client asks `GET /items` with that `offset` and draws from there.

**Folders.** A home-videos library is browsed by folder, and folders are not items (D49). A client with a local copy finds the folders in its cards' `folder`. One without asks `GET /items/folders`, with `library` and `folder` (empty or left out for the top), and then `GET /items` with the same `folder` for the videos in it:

```json
{"folder": "2019", "videos": 1, "folders": [{"name": "Summer", "path": "2019/Summer", "videos": 4}]}
```

- `videos` at the top counts the videos directly in the folder asked for. Each folder in it counts the videos it holds at any depth.
- Folders come by name, whatever the case. Folders of the same path in two of the library's folders are one.
- `400` for a library of another kind. `404` for a folder that holds no video at any depth.

### 4.4 `GET /items/{id}`

The detail object of section 2.2, or of 2.3 for a collection. `404` for an id that does not exist.

### 4.5 `GET /search`

Parameters: `q` (required, text with no NUL character in it: one that has is `400`), `types` (default `movie,series,video`; also `season`, `episode` and `collection`), `limit` (default 30, at most 100). Returns `{"items": [card, …]}` in relevance order, titles that rank the same by title. Matching is by substring, on titles, original titles and alternative titles, whatever the case and the accents of Latin letters: `angstrom` and `ÅNGSTRÖM` find "Ångström Road", and `strasse` finds "Straße der Nacht" (D119). The titles in the answer are as they are. A query shorter than three characters, as it is once folded, matches the start of a title, an original title or an alternative one, with a leading "The", "A" or "An" or without it; the items found by their own title come first.

### 4.6 `GET /genres`

Parameter: `library`, optional. Returns `{"genres": [{"name": "Drama", "items": 412, "libraries": [1, 2]}]}`, by name. Without `library` the count is across every library, and `libraries` says which of them hold the genre, in order. Genres come with metadata: until it has arrived, the list is empty.

### 4.7 My list

A person's own list of films, series and home videos to watch.

- `PUT /items/{id}/list` puts an item on the signed-in user's list, with the time of the request as its `listed_at`. `DELETE /items/{id}/list` takes it off. Both return `204`, and repeating either changes nothing: an item already on the list keeps its `listed_at`. One taken off and put back is listed anew.
- Only films, series and home videos can be listed. Anything else is `400`, and an id that no item has is `404`.
- The list is read with `GET /items?list=true`. Its newest entries are the `list` row of `GET /home`. A listed item's card says `listed_at`.
- The list travels in `/changes` as watch state does (section 5), so every device of a person shows the same list.

### 4.8 `GET /people/{id}`

The person object of section 2.4. `404` for an id that does not exist.

## 5. Keeping a local copy: `GET /changes`

A client keeps the library in its own database, draws its screens from that, and asks the server what changed.

Parameters: `since` (a sequence number, 0 for everything), `epoch` (the epoch the copy is of, which is the `epoch` of the last page it applied, given with every `since` above 0), `limit` (default 500, 1 to 2000). Anything else is `400`.

```json
{
  "instance_id": "b6c1f0a2-5d3e-4c8a-9a51-2e7f6d1c0b34",
  "epoch": "9f2c41d07b3a6e55",
  "since": 1200,
  "upto": 1259,
  "latest": 1259,
  "reset": false,
  "items": [{"id": 4813, "type": "episode", "library_id": 2, "title": "Low Tide", "sort_title": "low tide", "overview": "The ferry does not come.", "series_id": 377, "series_title": "Harbor Lantern", "season": 1, "episode": 6, "runtime_ms": 1440000, "available": true, "play": {"file_id": 9902, "codec": "av1", "profile": "Main", "bit_depth": 10, "hdr": null, "versions": 1}, "added_at": 1795100000000, "seq": 1257}],
  "state": [{"item_id": 4812, "position_ms": 512000, "played": false, "play_count": 0, "last_played_at": 1795200000000, "file_id": 9901, "seq": 1259}],
  "prefs": [{"series_id": 377, "audio_lang": "jpn", "audio_title": "FLAC 2.0", "audio_channels": 2, "sub_lang": "eng", "sub_title": "Signs & Songs", "sub_forced": false, "sub_mode": "on", "seq": 1250}],
  "season_prefs": [{"season_id": 378, "audio_lang": "jpn", "audio_title": "FLAC 2.0", "audio_channels": 2, "sub_lang": "eng", "sub_title": "Signs & Songs", "sub_forced": false, "sub_mode": "on", "seq": 1250}],
  "library_prefs": [{"library_id": 2, "audio_lang": "jpn", "audio_title": null, "audio_channels": null, "sub_lang": "eng", "sub_title": null, "sub_forced": null, "sub_mode": "on", "seq": 1251}],
  "list": [{"item_id": 5031, "listed_at": 1795150000000, "seq": 1244}],
  "deleted": [4790, 4791],
  "libraries": [{"id": 2, "name": "Anime", "kind": "shows", "new_on_home": true, "roots": [{"id": 2, "available": true}, {"id": 3, "available": false}], "seq": 1252}],
  "library_ids": [1, 2]
}
```

How a client uses it:

1. Start with `since=0`. Apply what comes back: upsert `items`, `state`, `prefs`, `season_prefs`, `library_prefs`, `list` and `libraries`, remove `deleted`, and drop any library that is not in `library_ids`, with its items and its `library_prefs` row. Keep the `instance_id` and the `epoch` of the page with the copy, in the same write as its rows: the copy belongs to that instance and to the person signed in, and is of that epoch. A page from `since=0` also carries `"total": {"items": 2500}`: how many items the copy will hold once it has caught up, of every type. It is for the first sync's progress: the client counts each id it has applied once against it. Items added while the sync runs, and a parent sent again (below), can take the count past the total, and a client shows that as done.
2. Call again with `since` set to the `upto` it was given and `epoch` to the one it was given, until `upto` equals `latest`. A client that keeps foreign keys between items applies the pages of one sync in one transaction, with the keys checked at its end and no delete cascading before then (below, on parents).
3. Keep `latest`. Later, ask again from there, with the copy's `epoch`: when the app opens, when a screen that shows the library opens, and after its own playback.
4. If `reset` is true, the copy cannot carry on from its `since`. Drop the local copy, and with it everything else kept by id, and start from 0. **`reset` is the one thing in the feed that tells a client to do so.** There are four reasons, and a client does the same for each:
   - the server does not vouch for the `epoch` it sent, or it sent none. A copy of the database was put back, the server's directory or its disks were set back, or the server was not stopped cleanly (3.1; `03-data-model.md`, section 4). The sequence may have gone back and passed `since` again, with other rows at the same values, so nothing but the epoch tells;
   - the set of libraries the signed-in person may see changed (or an item moved out of a library they may see into one they may not; D99). The person's feed `epoch` carries `.` and their `access_gen` when above 0, so a copy carrying an earlier `epoch` gets `reset: true` with the new `epoch`; clients treat `epoch` as opaque text;
   - `since` is ahead of the server's sequence;
   - the server no longer has the delete markers that far back.

   A `reset` page holds nothing else but `instance_id`, `epoch`, `latest` and `library_ids`. Its `epoch` is the person's current feed epoch, which the pages from 0 carry too. `since=0` is never reset, with any `epoch` or none.
5. **A page that is not a `reset` may carry another `epoch` than the one sent.** The server has started since, every start makes a new epoch, and this one carries on from the copy's: the sequence went on unbroken, and every id names what it named. Apply the page as any other, and keep its `epoch` with the copy in place of the old one. That is all a clean restart of the server costs a copy. A client never drops its copy because an epoch is another: it sends the epoch it has, and the server answers.
6. Drop the copy too, and start from 0, when a page's `instance_id` is not the copy's, when `GET /server` gives another `instance_id` than the copy's (3.1), and when another person signs in.

Rules on the server side:

- **The epoch is checked before the sequence.** A request with `since` above 0 is answered as the sequence says when its `epoch` carries the signed-in person's current `access_gen` (no suffix when 0, `.N` when above 0; read inside the page's own read transaction) and its server epoch part is this server's, or is one that this server's carries on from and `since` is at or below the value that epoch's clean stop left (`03-data-model.md`, section 4). The server carries on from the epoch before its own, and from those that one carried on from, the newest 256, when the stop before this start was clean and the database is where that stop left it; otherwise from none. A request whose `epoch` is missing, is given twice, or is any other is answered with a `reset` page, wherever `since` stands. It is compared as text, and is never a `400`. Every page carries the person's current feed epoch.
- **Library access filtering (D99).** `items`, `state`, `prefs`, `season_prefs`, `library_prefs`, `list`, `libraries`, `library_ids` and the `total` of a first sync cover only libraries the signed-in person may see, read inside the page's read transaction. Rows of hidden items do not count towards `limit`. `deleted` holds bare ids and is not filtered by library.
- **What the epoch does not catch.** A machine set back to a snapshot that holds its memory runs the server that ran when the snapshot was taken, in the epoch it had, and no start is made. A copy that synced after the snapshot names the server's own epoch, and once the sequence has passed its `since` again it is answered as the sequence says, with no `reset`, and an `ETag` from after the snapshot can be answered `304`. No client can tell either. What an admin does after such a snapshot, which is to kill that server and not to stop it, is in `03-data-model.md`, sections 4 and 7. A snapshot of the disks alone, or of a machine that was shut down, is caught: the server starts on it.
- Everything returned has a `seq` above `since` and at or below `upto`, but for the parents below. A page ends at a sequence boundary, so the rows of one sequence value are never split across two pages. One value is on at most 500 rows (`03-data-model.md`, section 5), so a page holds at most `limit` rows, or 500 when `limit` is lower, besides those parents. Rows that only another user sees, and rows of items hidden from the signed-in person, do not count. A transaction that changes more than 500 rows, such as the first build of a large library, takes several values, and its changes can arrive over several pages.
- A parent comes before its children, so what a page adds is never an episode without its season. What a page deletes can leave one for a while: a season or a series whose episodes move, or go, on a later page, as when a series is read into another. So a key from an episode to its season holds at the end of a sync, not after each of its pages: a client checks it then (step 2), or keeps none. In `items`, films, series and collections come first, then seasons, then episodes. A season or a series whose own `seq` is above `upto`, because a later change counted a new episode, comes with its episodes and seasons on the page, and again at its own value.
- The page is read in one read transaction and written as it is read.
- **A row of `state`, `list`, `prefs` or `season_prefs` can arrive before the item it names,** and one of `library_prefs` before its library. The rows come by their own `seq`, as the items do, so from `since=0` with a small `limit` a state saved at `seq` 6 is on a page whose `upto` is 6, and its item, which changed at 8, on the next. A client that keeps a foreign key from these rows to its items holds a row until its item has arrived, or keeps none; the server's own web interface keeps no copy (D58).
- `items` are cards without the parts that belong to a user: no `state`, no `listed_at`, and `counts` without `unplayed`. Those arrive in `state` and `list`, for the signed-in user only. A client counts unplayed episodes from its own copy, by the rule of `counts` (2.1).
- A new episode also returns its season and series, because their counts changed.
- A `list` row with `listed_at` null was taken off the list. A `prefs`, `season_prefs` or `library_prefs` row with `sub_mode` null was reset (7.8), and its other choices are null.
- **The levels of a track choice** (D110) come in three arrays, one for each: `season_prefs`, `prefs` for series, and `library_prefs`. A choice made in a season is a row of `season_prefs` and one of `prefs`; a choice or a reset of a series is a row of `prefs` and, for each season that had a choice, a reset row of `season_prefs`. They are arrays of their own because a client from before them takes every row of `prefs` for a series'; it ignores the new ones, and its copy goes on as it was. What they carried while it ignored them is not sent again: a client that starts to read them builds its copy again from `since=0` once, or reads every choice from `GET /auth/me/prefs` (7.8). The general default is in none of them.
- Collections arrive in `items` like any item. One leaves through `deleted` when its library no longer holds two of its films.
- **An id in `deleted` is an item that is no longer in the library**: its files are gone, or they are read as something else now. A client removes the item, and with it what it holds of the user's on it: its rows of `state`, `list`, `prefs` and `season_prefs`. The server keeps such an item for 30 days before it deletes it (D59; `06-library-and-metadata.md`, section 5), and while it is kept nothing of it is in the feed: not the item, and no `state`, `list`, `prefs` or `season_prefs` row that names it, from `since=0` or from later.
- **An id that was in `deleted` can come back.** When a scan finds the item again in those 30 days, it is in `items` again with the id it had, and every `state`, `list`, `prefs` and `season_prefs` row of the user's that names it comes with it, each at a new `seq`: a client that removed them receives them again. Its delete marker goes when it returns, so a client that had not yet read the page with the delete never sees it leave, and receives the item as changed. A client applies pages in order, and takes an id in `items` as there, whatever an earlier page said.
- `libraries` are the entries of `GET /libraries` without `items`, `unplayed` and `formats`, which change without stamping the library: a client counts the first two from its own copy, and asks `GET /libraries` for the formats when it shows them. Each carries its folders in `roots`. A disk that goes away changes one library entry here, not the cards under it.
- A state's `file_id` (2.1) is a fact of the row: a playback that saves it from another file stamps the row, and so does the deletion of that file, 30 days after it went missing or with its folder, which makes it null (`03-data-model.md`, section 4).
- `library_ids` lists every library the signed-in person may see now, in every response. That is how a client learns that a library was removed or taken away. It drops any library missing from `library_ids` together with its items: those items are not listed in `deleted`.

What the copy does not hold: files with their streams and chapters, credits, and people. Those come with `GET /items/{id}`, and the client keeps what it fetched. An item's `seq` moves when its files or credits change. A client that kept a detail from an earlier `seq` fetches it again when the page is next opened.

## 6. Images: `GET /img/{key}/{w}`

- `key` comes from an `images` entry, or from a person's `image`. `w` is one of its listed widths. Another width gets the nearest stored one at or above it, or the widest when none is.
- A logo is `image/png`, every other image `image/jpeg`. `404` for a key that is not an image's, and for an image whose files were deleted from the data directory, until the next scan makes a local image's again, or the next fetch a provider's.
- No authentication: the content is artwork. A key is 128 bits made with a secret of the server's, so it cannot be worked out from a title, a provider's path or a copy of a file (D83; `06-library-and-metadata.md`, section 8).
- `Cache-Control: public, max-age=31536000, immutable`. A changed image has a new key.
- The server never resizes an image in its own process. Local images, and provider images downloaded at one size, are scaled once to the widths kept by an ffmpeg child (`06-library-and-metadata.md`, section 8).
- A person's photo is fetched from the provider the first time a client asks for it, not when a library is matched (D33). That first request waits for the fetch. A photo the provider does not give is `404`, and the server does not ask for it again for a day (P7). While the provider cannot be reached it is `503` with `Retry-After` instead, and no day is counted. A photo whose files were deleted from the data directory is fetched again in the same way.
- **What a request without a token can cause.** Only a person's photo makes this route ask the provider, and only for a key that a stored credit gave, from the path the provider gave with it: a key that is no image's and no person's is `404` at once. So a client can cause one download for each person that the library credits, and after a failure of the photo one a day. A provider that is down, and a playback that keeps a photo waiting, are not failures of the photo, and the bounds on each are what follows. One download runs for a key at a time, and every request for that key waits for it; at most two run at once for everyone, and a request that waits 15 s for one of them is answered `503` with code `busy` and `Retry-After: 5`, as is at once one for a further photo while 64 are being fetched or waited for. A download has 15 s. A provider that does not answer in them, is down, answers an error of its own, or answers `429` stops every download for a minute, or for what its `Retry-After` gives, at most an hour: the requests that met it, and every request meanwhile for a photo not on disk, are answered `503` with `Retry-After`, those after the first at once. A photo is scaled while no playback is starting, and one that has waited 15 s for that is answered `503` with code `busy` and `Retry-After: 5`, and downloaded again by the next request. Without a metadata key nothing is fetched, and a photo not on disk is `404`. No other request waits on the provider, except the key's check (8.1), the search for candidates and the preview of a series' match (8.4).

## 7. Playback

### 7.1 Choosing how to play

The client decides, from the `files[]` entry and what it knows about its device. From a card, `play` gives the same facts of the file Play starts with (2.1), so a client can decide, and warm it up (7.5), before the detail has arrived:

1. If the device can decode the video codec, profile and bit depth, play the original file (7.2). Whether a format the device decodes only in software counts is the client's setting: on by default, off by default on a TV (D37).
2. If it cannot, ask for a transcode to something it can decode (7.3), and take audio and subtitles from the sidecar when it is ready (7.4). Which codec to ask for is `10-clients.md`, section 3, rule 16: one the server lists in `transcode.video`, by the client's own order.

A client may have a setting that always converts to one codec. With it on, step 1 is skipped, except for a file already in that codec at a depth the device decodes, and step 2 asks for that codec (rule 16). The server does not see the setting: the request is a transcode like any other (D77).

Audio never needs a transcode for an mpv-based client: mpv decodes every codec the library uses.

### 7.2 `GET /files/{id}/raw`

The file as it is on disk.

- `Range` requests are supported and expected. Responses carry `Accept-Ranges: bytes`, the container's media type and an `ETag` made from the file's fingerprint: the fingerprint in quotes. A file not probed yet is served with the media type of its extension and no `ETag`.
- `404` if the file is unknown or in a library the signed-in person may not see. `503` with code `unavailable` while the file is missing or its disk is away.
- The server copies from disk to socket in the kernel. It holds no buffer of its own.
- A player that cannot send the header opens `/files/{id}/raw?t=<media token>` (1, 3.5). Every range it asks for is a request of its own, and each is checked. When library access is taken away, a direct play's already-open request may run to its end; the next range request is `404`.

`GET /files/{id}/external/{external_id}` returns a subtitle or audio file that sits next to the video, the same way: by range, without an `ETag`, as `application/x-subrip`, `text/x-ssa`, `text/vtt`, `audio/x-matroska`, `audio/ac3`, `audio/flac`, `audio/ogg` for Opus, `audio/vnd.dts`, `audio/mpeg` or `audio/aac` by its extension, and `application/octet-stream` for `.sub` and `.sup`. `404` for a track that is not that file's. `503` with code `unavailable` while the video is missing, its disk is away, or the track's file is gone. It takes `?t=<media token>` as `raw` does.

`GET /files/{id}` returns the one `files[]` object, for a client that wants to see whether a sidecar has finished. A file that is not offered for playback is `404`: an extra, a file not probed yet, or one that ffprobe could not read. It is JSON and not media: it takes the header, and reads no `t`.

### 7.3 `GET /files/{id}/transcode.mkv`

A Matroska stream produced as it is requested. The video is re-encoded. Everything else is copied, except what cannot go into the stream as it is. Sound that cannot be copied is encoded again, as AAC or FLAC, and what cannot be read is left out (2.2, `files[].audio[].in_transcode`). MP4's timed text is converted to SubRip, and other subtitles that Matroska cannot hold are left out (`files[].subtitles[].in_transcode`).

| Parameter | Values | Default | Meaning |
|---|---|---|---|
| `v` | `hevc`, `h264`, `vp9`, `av1` | required | Target video codec. Must be listed in `GET /server`. |
| `depth` | `8`, `10` | 10 for a 10-bit source with `v=hevc`, `v=vp9` or `v=av1`, else 8 | Bit depth of the output. H.264 is 8-bit only: `depth=10` with it is `409 unsupported`. A client that is not sure its device decodes the codec at 10 bits asks for `8`. |
| `max_h` | pixels, 2 to 8640 | source height | Scale down if the source is taller, as it is shown: a picture turned a quarter, as a phone's portrait video is, is as tall as it is coded wide. An odd height is taken one lower: the encoders need an even one. A source of odd width or height that is not scaled loses that row or column in software (`05-playback.md`, section 4.2). |
| `start_ms` | milliseconds | 0 | Where to start, counted from the file's start, as `files[].duration_ms` is. One at or past the file's `duration_ms` is `400`. |
| `seek` | `key`, `exact` | `key` | `key` starts at the keyframe at or before `start_ms`, which is fast. `exact` decodes forward to `start_ms`, which costs time in proportion to the distance from the keyframe. |
| `audio` | `all`, `none`, a stream index | `all` | Which audio streams to carry: with `all`, those whose `in_transcode` is true (2.2). `none` is for use with the sidecar. An index is one of the file's own audio streams, and `400` for one whose `in_transcode` is false. |
| `subs` | `all`, `none` | `all` | Whether to carry the file's subtitle streams: with `all`, those whose `in_transcode` is true (2.2), copied, and MP4's timed text converted to SubRip. |
| `fonts` | `true`, `false` | `true` | Whether to copy attachments in. They come ahead of the first frame, at every request, so a client that has the file's fonts (7.9) asks `false`. The default is for a player that is given an address and nothing else (D67). |
| `ticket` | from `prepare` | none | Claims a warm-up (7.5). |
| `session` | client's playback id, at most 64 characters | none | Ties the stream to its progress reports: the session's first report with timings logs the stream's first byte and encoder (7.6). |
| `t` | a media token | none | For a player that cannot send the header (1, 3.5). |

Behaviour:

- `Content-Type: video/x-matroska`, chunked, `Cache-Control: no-store`. No `Range`: the stream cannot seek.
- Timestamps are the original file's, counted from its start. A stream that starts at 12:45 says 12:45. A file whose own times start past 0, as a transport stream's and some cameras' do, or below it, as a Matroska file with AAC often does, has its start time taken off, so that a position in the stream is one in `start_ms` and in `files[].duration_ms`. With mpv, set `rebase-start-time=no` so the position it reports is the real one.
- The picture is upright and progressive, on every rung: a turned picture, as a phone's portrait video is, is turned, and the stream carries no turn for the player to make; an interlaced one is deinterlaced, at the file's frame rate (`05-playback.md`, section 4.1). On the GPU both are untested.
- The stream may carry a duration, and may not. ffmpeg writes one into the stream's header from the `DURATION` tags of the source's streams, the longest of them, so a Matroska file that has them gives the whole file's duration, whatever `start_ms` is, and an MP4, or a Matroska file without them, gives none [checked with ffmpeg 6.1.1 in a development sandbox on 4 December 2026, on generated files, by running the software command of `05-playback.md`, section 4.1 and probing what it wrote]. The client never relies on either: it takes the duration from `files[].duration_ms`.
- A seek outside what the player has buffered is a new request with a new `start_ms`. So is an audio switch when the sidecar is not in use. A device's new request that finds every slot taken, or the machine full, ends that device's own running transcode and takes its slot, so that it never waits for a stream its player is leaving to notice. A stream the player has just closed, which the server is still stopping, counts as running: the request waits for it to end and takes its slot. So does the device's own warm-up of the file, put aside when the request does not claim it (7.5). So does a request of the device that is still starting, waiting for ffmpeg's first output: the newer one ends it and takes its slot, and the older one is answered `503 busy`.
- **How many run at once** (D76). With no number set, which is the default, the first transcode is always let in, and a next one while the machine keeps up: fewer than 16 run, the free memory holds another ffmpeg at its limit, none began to stream in the last 10 seconds, a seek's new stream among them, none is behind, and the processors have room. A stream is behind when, over the last 10 seconds, it moved less than a second of media a second while its client held it back less than a tenth of that time, so a player that is ahead or paused never makes it behind. With a number set (`RUNNEL_TRANSCODE_SLOTS`, `02-architecture.md`, section 6), that many run, and the machine is not judged. The rules and their figures are in `05-playback.md`, section 4.4.
- **Who gives way** (D63). A request that finds every slot taken frees one in this order: the device's own stream (above), then a transcode's warm-up (7.5), then the stream that has stalled longest. With no number set the same order holds, and the request takes what it freed without the machine being judged again (D76). The device's own stream gives way whatever made the machine full. A warm-up and a stalled stream give way only when they hold what is lacking, a place (`slots`), memory (`memory`) or the share of the processors that a paused stream or a warm-up keeps (`cpu`), and never for `behind` or `starting`. A stream is stalled when its client has taken no byte for 60 seconds, as a paused player's has once its buffers are full: a write to it has waited that long. That stream ends with its connection reset, as every early end does (below), and its session says `evicted`, so that its player asks again from its position when it is wanted. A stream gives its slot to one request: of several that ask at once, as a device does that sends its request twice, one takes it and the others are judged as any request is. A stream whose client reads is never ended for another's sake, and with nobody waiting a stalled stream keeps its slot: a viewer who pauses for an hour plays on at once. A `prepare` never ends a stream (7.5).
- **A client that is gone.** A client that leaves what it was sent unacknowledged for 30 seconds, as a TV that lost its power does, is taken for gone: the server gives its connection up (`TCP_USER_TIMEOUT`), the stream ends as `client`, and its slot is free. A paused client whose system still answers keeps its connection, however long the pause (`05-playback.md`, section 5). On a system without the option, a client that is gone is found by the system's own retries, which take many minutes [not measured].
- The stream ends cleanly only at the file's end (below). On disconnect the server kills ffmpeg at once.
- Response headers: `X-Runnel-Encoder` (such as `hevc_vaapi`, `libvpx-vp9` or `libsvtav1`) and `X-Runnel-Warmed` (`true` when a warm-up was claimed, `false` otherwise).
- `HEAD` starts no transcode, takes no slot and leaves a warm-up held. It answers `400`, `404`, `409` and `503 unavailable` as a `GET` of the address would, and otherwise `200` with `Content-Type` and `Cache-Control`. It does not say whether a slot is free, and carries neither of the two headers above.
- The answer starts once ffmpeg's output holds the first of the media (a Matroska Cluster), or comes to 64 KiB, as a header with many fonts does, or once ffmpeg has ended well. Until then nothing is sent, so an error is still an ordinary answer. ffmpeg that writes the start of a header and then exits is a failed start, not a short stream: it does that for a stream that Matroska cannot hold, writing 282 bytes with ffmpeg 6.1.1 and 280 with 8.0.1 in a development sandbox, for an MP4's `mov_text` copied as it was. The server converts that codec and leaves out the ones Matroska cannot hold (`05-playback.md`, section 4.1), so this comes of a file replaced since its probe.

VP9 and AV1 (D77) are made like the others: the same ladder, the same Matroska stream, the same limits. The stream holds VP9 profile 0 or 2, or AV1 Main, by `depth`. What a player does with them is untested (`05-playback.md`, section 4.2). A software encode of either takes more of the processors than H.264 does, and a machine that cannot keep up with real time shows it as `behind` (7.3, below).

Errors: `400` for a bad parameter. `404` for a file that is unknown or not offered for playback (7.2). `409` with code `unsupported` for a codec or depth the server cannot encode, and for a file without video, with what it can encode in the body: `{"error": {…}, "supported": {"video": ["h264"], "depth10": []}}`. It is also the answer for VP9 or AV1 above 1080p that only software could encode, while a child's memory limit is under 2,048 MB (`05-playback.md`, section 4.2): the body then has `"max_h": 1080` beside `supported`, and the same request with that `max_h` is served. And it is the answer for a Dolby Vision video whose base layer is no picture without Dolby Vision (2.2, `dv_profile`), with `"reason": "dolby_vision"` beside `supported` (D117): the server cannot map its colours, and no other codec, depth or size changes that. A client does not ask again for another one: it plays the file as it is where its player can show it, and otherwise says why it cannot. The file as it is (7.2) and its video copied for a page (7.9) are not refused. A `reason` that a client does not know, or none, is an `unsupported` like any other. `503` with code `busy` when no transcode can be let in and nothing gives way (above), with why (`reason`) and who holds each slot (below), and `Retry-After`: 5 seconds, or for `starting` the seconds until another may start. `503` with code `unavailable` when the file is, also when ffmpeg is the first to find it gone, and while the server stops. `500` with code `encode_failed` when ffmpeg stopped before its first output, or gave none in 10 seconds, on every rung of the ladder left to try, or could not read a file that is there (`05-playback.md`, section 4.3), with ffmpeg's first and last lines of error, in which the file is named without its path. A file replaced since its probe, an MP4 with `mov_text` subtitles where the probe found SubRip, is one such: with `subs=all` it answers `500 encode_failed`, `[matroska] Subtitle codec 94213 is not supported. … [out#0/matroska] Nothing was written into output file, because at least one of its streams received no packets.` with ffmpeg 6.1.1 (ffmpeg 8.0.1 names the codec: `Subtitle codec mov_text (94213) is not supported.`); with `subs=none` it plays.

**Who holds the slots.** The body of `503 busy` says why, and who holds each slot, so that a client can say who is watching, and where:

```json
{"error": {"code": "busy", "message": "every transcode slot is in use"}, "reason": "slots",
 "holders": [{"user": "noor", "device": "Bedroom TV", "stalled_ms": 0}]}
```

- `reason` is why (D76): `slots`, every slot of a number set is in use, or 16 run; `memory`, the free memory does not hold another ffmpeg at its limit; `starting`, another transcode began to stream less than 10 seconds ago, or none that streams has been measured yet (`05-playback.md`, section 4.4), and `Retry-After` says when one may; `behind`, a stream is not keeping up with real time; `cpu`, the processors have no room for another; `warmup`, to a `prepare`, another device's warm-up is held (7.5). Only `slots` and `warmup` come with a number set. A client takes a reason it does not know as `other` (D61). `starting` passes in seconds, so a client asks once more after `Retry-After` before it tells anyone; the others last as long as the streams do.

- `holders` has one entry for each stream that holds a slot, the oldest first: the person by name, the device by the name it signed in with, null where either is not known, and `stalled_ms`, how long the stream's client has taken no byte, 0 while it reads. A transcode request refused for `slots`, `memory` or `cpu` takes the slot of a holder at 60,000 or more, so such a `503` lists only holders below that; one for `behind` or `starting`, or one to a `prepare` (7.5), may list more.
- It says who and where, and never what plays: the one who holds a slot is often another person of the household, and the one who asks is told who is watching, not what.
- A slot whose ffmpeg is still starting is not listed, so `holders` can be shorter than the slots, or empty.
- A stream whose ffmpeg has failed or been killed holds no slot, though its player has not yet read to where it stops, and is not listed.

**How the stream ends.** The body ends cleanly, with the last chunk of its chunked encoding, only when ffmpeg exited with status 0 and everything it wrote was sent: the file's end. Any other end resets the connection (a TCP reset) after what was sent:

- ffmpeg exited with an error or was killed by something other than the server, such as a crash in a driver;
- ffmpeg went past its memory limit (`05-playback.md`, section 4.4);
- an admin stopped the session (8.7);
- the device's own next request took its slot, a seek or a change of track;
- its client had taken no byte for a minute, and another device's request took its slot (`evicted`, above);
- the server is shutting down.

Why it ended is kept with the session (`transcode_ended`, 8.7). A chunked body cut short, without its last chunk, would not do: ffmpeg's HTTP client, which players build on, reads it as the end of the stream, and only the reset as an error (`Connection reset by peer`). A reset also says it to a client on HTTP/1.0, whose body ends with its connection. Behind a reverse proxy, what the player sees is the proxy's doing: untested.

So a stream that ends anywhere but the file's end is an error, never the end of the item. The client asks again once, with `start_ms` at the position it reached, and says the stream failed if that fails too. It does not mark the item played or move to the next episode for it. A player may report a reset as the end of its input, so a client also takes an end that comes more than a few seconds before `files[].duration_ms` for an early one (`10-clients.md`, section 3). The same rule covers a file that is cut off or damaged: ffmpeg reads one to where it breaks and exits with status 0, so the stream ends cleanly there. The server logs a warning when a stream that ended cleanly has its last Cluster more than 10 seconds before the file's length.

Checked in a development sandbox, with clients that read slowly, as a player does once it is ahead: Go 1.24's HTTP client over HTTP/1.1 and HTTP/1.0, and curl and ffmpeg 6.1.1 over HTTP/1.1. A stream whose ffmpeg is killed part way, one stopped by an admin, one replaced by its device's next request, and one cut by the server's shutdown end in a reset: curl says `Recv failure: Connection reset by peer`, and ffmpeg `Error during demuxing: Connection reset by peer`, though the `ffmpeg` command still exits with 0. Before, curl read the killed stream as a clean end, and ffmpeg said only `File ended prematurely`, a warning. A stream that reaches the file's end still ends cleanly, and an MP4 with `mov_text` subtitles answered `500` where it had answered `200` with 282 bytes; since revision 17 it plays, its subtitles converted, and a file replaced since its probe stands in for it in the tests. What mpv and ExoPlayer do with the reset is untested.

### 7.4 `GET /files/{id}/sidecar.mkv`

Built in stage 10. Until then this call answers `404` with the code `no_route` (1).

The original file minus its video: every audio stream, every subtitle stream, every attachment, copied into a small Matroska file with its own index. The player adds it as a second source and switches audio and subtitles locally while the video comes from a transcode.

- Supports `Range`. It is an ordinary file once built.
- Takes `?t=<media token>` as `raw` does (7.2).
- `404` with code `not_ready` when it does not exist yet. That request also queues the build.
- `files[].sidecar.ready` says whether it exists. A `prepare` call for a transcode queues it too.

### 7.5 `POST /files/{id}/prepare`

A hint that this file is about to be played. Sent when an item has had focus for about half a second.

For a file that will be played as it is:

```json
{"mode": "direct", "start_ms": 512000}
```

The server answers `204` at once, and reads the file's header and index in the background, which also wakes a sleeping disk (`05-playback.md`, section 3). Background work that uses the CPU or the disks waits until the file's playback starts, or for 5 seconds when none does; fetching from the metadata provider goes on (`02-architecture.md`, section 5). `404` for a file that does not exist, and `503 unavailable` for one that is missing or whose disk is away.

For a file that will be transcoded, the body carries the transcode parameters:

```json
{"mode": "transcode", "v": "hevc", "depth": 10, "start_ms": 512000, "seek": "key", "audio": "all", "subs": "all", "fonts": false}
```

The parameters are those of 7.3, with the same defaults: `depth`, `max_h` and `start_ms` are numbers, `fonts` is a boolean, `audio` is `"all"`, `"none"` or a stream index as a number, and `seek` and `subs` are strings. Two more are for a page (7.9): `"container": "mp4"` makes the warm-up one of `video.mp4`, which takes only a ticket of such a warm-up, and `"extract": true` starts the pass that writes the file's text subtitle tracks, on a `direct` prepare too. The server starts ffmpeg now, holds its first output in memory, and answers once that output has come. A warm-up never carries the file's fonts, whatever `fonts` says (D67): it is made as with `fonts=false`, and holds 4 MiB of the stream at most, whatever the file's attachments (`05-playback.md`, section 6). A warmed start is for a client that has the fonts (7.9). A server that cannot encode what is asked answers `409 unsupported`, as one that encodes nothing does to any transcode. A token that started a transcode's warm-up less than 3 seconds before is answered `429` with the code `too_many` and `Retry-After` in whole seconds, whatever the file, and nothing starts. A `prepare` refused for want of a slot started nothing and does not count. The other errors are those of 7.3. `200`:

```json
{"ticket": "p_7c1e4a90b2d3", "expires_in_ms": 30000, "sidecar": {"ready": false}}
```

- The transcode request that carries the ticket gets the held output at once and then the live stream.
- A ticket is good for one request and for 30 seconds. A transcode request with a ticket that is gone, or with different parameters, starts fresh, and so does one for a file that has been replaced and scanned since the `prepare`. It never fails because of the ticket. So the request that claims a warm-up asks `fonts=false`: one with `fonts=true`, the default, starts fresh, with the fonts.
- One warm-up per token. A new `prepare` replaces the one before it, of either mode.
- One transcode's warm-up a token every 3 seconds. Someone who moves through a row asks for a warm-up of each item that keeps the focus for half a second, and each would start an ffmpeg and kill the one before it. A `prepare` refused with `429` leaves the token's warm-up as it was.
- One transcode's warm-up is held on the server at a time, and it takes a transcode slot from before its ffmpeg starts. Only its own token's next `prepare` replaces it: another device's transcode `prepare` is answered `503 busy`, since two people who browse at once would otherwise cancel each other's. A transcode request that finds every slot taken puts it aside, also while it is still starting, and takes its slot; its `prepare`, if it has not answered yet, answers `503 busy`. With no number set a warm-up is let in as a transcode is (7.3), and while it is held it keeps a stream's share of the processors for when it is claimed. Its claim is not judged again, nor is its own token's next warm-up, which takes its place, nor its own device's request for the file that does not claim it, which puts it aside and takes its place (D76).
- A `prepare` never ends a stream, not even a stalled one: a warm-up is a guess, and a paused film is given up only for a real request (7.3). With every slot held by streams, or the machine full, it answers `503 busy`, with its `reason` and who holds the slots. `holders` lists streams only, so a `503` for another device's warm-up has none.
- A `prepare` holds the playback gate for 5 seconds at most: until its file's playback starts, the token's next `prepare` replaces it, or 5 seconds pass. The warm-up itself waits for its ticket for 30 (`02-architecture.md`, section 5).
- `X-Runnel-Warmed: true` on the transcode says that the ticket was claimed.
- `prepare` is always optional. A client that never calls it still works.

### 7.6 `POST /progress`

Sent every 10 seconds while playing, and at once on pause, resume, seek and stop. Nothing is sent before the player has made its first seek to the place it resumes from: a player just opened is at 0, and a report there would clear the position it is about to resume from (D64).

```json
{
  "session": "f2b6f7c0-0d0a-4d39-9b76-0a2f5f3f6f10",
  "seq": 42,
  "item_id": 4812,
  "file_id": 9901,
  "position_ms": 513200,
  "state": "playing",
  "mode": "transcode",
  "audio_idx": 2,
  "sub_idx": null,
  "timings": {"pressed_to_loaded_ms": 310, "pressed_to_playing_ms": 640},
  "stats": {"decoder": "mediacodec", "hardware": true, "dropped_frames": 0, "warmed": true}
}
```

| Field | Notes |
|---|---|
| `session` | Made by the client for each playback. At most 64 characters. |
| `seq` | The report's place in its session: 1 for the first, and one more for each report after it, the stop included. A whole number from 1. Every official client sends it. A client built before it may leave it out (`progress_seq`, 3.1), and is served as below. |
| `item_id`, `file_id` | The film, the episode or the home video, and the file playing: one of the item's `files`. |
| `position_ms` | From the start of the item. For an item in parts, that is the durations of the parts before the one playing, plus the position in it. |
| `state` | `playing`, `paused` or `stopped`. |
| `mode` | `direct`, `transcode`, `sidecar` (a transcode with audio from the sidecar) or `remux` (a browser playing copied video, 7.9). |
| `audio_idx`, `sub_idx` | Optional. The tracks playing. Not stored. |
| `timings`, `stats` | Optional. Sent with the first report after playback starts. The server keeps them in `play_log`: the first report of a session that carries them makes the row of its start. What goes wrong the server logs by itself (8.7, `outcome`). For a `transcode` or `sidecar` playback the row also gets the server's side, from the session's last stream, where that stream is of the report's `file_id`: its first byte, its encoder and whether it claimed a warm-up (7.3). The `stopped` report sends `stats` again, for the whole playback: its `decoder`, `hardware` and `dropped_frames` replace the row's, each that it gives, so that the row keeps the frames dropped by the end and not the count at the start. `timings` and `warmed` stay as the start gave them. |

Returns `204`, also for a report that changes nothing (below). `400` when a field is missing or malformed, `seq` is below 1, the item is not a film, an episode or a home video, or the file is not one of its files. `404` when there is no such item. An item that a scan took out of the library while it was being played (section 5) still takes the reports of that playback, with `204`: those that name a file it played when it went. Its position is kept on the server with the item, which is not in `/changes` meanwhile, and is there if the item comes back. A stop marks such an item played only when it played one file; with versions or parts, which the server no longer tells apart for it, a stop keeps the position. A report for it with any other file is `404`, as every other call that names it is. What the server does with a report (D64):

- **Order.** The reports of one session are applied one at a time. A report whose `seq` is not above the highest the server took from its session changes nothing: one that crossed a newer report on its way, as a `playing` report sent just before the stop and arriving after it, or the same report sent again. Without `seq` reports are taken in the order they arrive, and a session takes nothing after its `stopped`. The reports of two sessions, as of two devices, are taken in the order they arrive.
- **Ids first.** A report's ids are checked before its session is recorded: a report that is refused records no session, and changes nothing of the session it names.
- **The position is written** at most once every 10 seconds per session while the reports are of steady playing. Any other report is written at once: a session's first, `paused`, `stopped`, one that names another item or file than the report before it, and a seek. A `playing` report is a seek when its position is more than 3 seconds from where steady playing since the session's report before it puts it: that report's position, and the time since it if that report was `playing`.
- **While it plays**, a position below 30 seconds is not kept: the item counts as not started. A report there clears a position kept before, and changes nothing else. A position from 30 seconds on is kept, with the file and the report's time as `last_played_at`. On a played item that makes it unplayed again, so that a second viewing in progress shows under Continue watching. Its play count stays.
- **When it ends**, with its `stopped` report or its close (below), the 90% rule is checked first and the 30-second rule after it:
  - at or beyond 90% of the runtime: the item is marked played, its position is cleared, its play count goes up and `last_played_at` is the report's time. A clip watched to its end is played, however short.
  - otherwise below 30 seconds: the position is cleared, as if the item was never started.
  - otherwise the position is kept, and the item shows under Continue watching.
- **A session that goes silent.** A session that sends no report for 5 minutes is closed by the server as if it had stopped at its last report: that report's item, file and position, with its time as `last_played_at`. The close writes only while the item's state is still what that session's last written report left (D85). Whatever wrote it since then stays: a report of another session, as of the TV a person moved to, a mark made by hand, an import. The session is closed all the same. An app that the system kills, a device that loses its power and a network that drops send no stop. The server looks every 30 seconds, so a session is closed within 5½ minutes of its last report. A paused player is closed the same way, which leaves its position as the pause kept it, unless the pause was at or beyond 90%, and its next report opens the session again. The sessions are kept in the server's memory, so one that went silent less than 5 minutes before the server stopped is not closed.
- **One play a playback.** A session counts one play at most. One that its close marked played and that reports again, as a paused player that plays on to its end, is marked played again at its end without a second count. A report that names another item than the report before it in its session is a playback of its own, whatever the session says: it counts a play of that item, and makes its own row of the start-time log, as the first report of a session does. A client should still make a new session for each playback.
- **How many sessions are kept.** At most 32 for each person and 512 in all, in the server's memory. A report that opens one past that makes room by letting go of a session that ended, the one heard from longest ago first, and then of one that plays and was heard from longest ago; a session that is being applied is never let go. That session's next report is then the first of a new one, which counts a play again if its first did. A session that took no report for 30 minutes is let go whenever the server looks for silent ones (every 30 seconds), also when no device reports.
- The runtime is the played version's: its file's duration, or the sum of its parts' (`files[].duration_ms`). It is not the provider's `runtime_ms`, since a version can be longer or shorter than that. Where a duration is not known, a stop keeps the position.
- It does not learn track preferences from this. Those are set on purpose (7.8).

### 7.7 Played and unplayed

- `PUT /items/{id}/played` marks an item played: `played` true, the position cleared, `last_played_at` the time of the request, and a play count of at least 1. On a season it marks every episode in it, on a series every episode, the specials too, and on a collection every film. An item already played is left as it is.
- `DELETE /items/{id}/played` clears played and the position, with the same reach. The play count and `last_played_at` stay. An item that is neither played nor started is left as it is.
- `PUT /items/played` takes `{"ids": [4801, 4802, 4803], "played": true}`, at most 1000 ids, and does the same for each of them: with `played` true it marks them played, and with `"played": false` it clears them as `DELETE /items/{id}/played` does. A `played` that is left out is `true`. That is one request for "Mark earlier episodes as played". An id that no item has, such as one a scan has just removed, is skipped. The forms with one id answer `404` for it. There is no `DELETE` of several, since it would need a body (1).

The three return `204`. With `?return=previous` they return `200`, what they replaced, one entry for each item whose state changed, and `seq`, the change sequence value that every state the call wrote is at or below, for Undo. A call that changed nothing gives the value the sequence stands at:

```json
{"previous": [
  {"item_id": 4811, "position_ms": 0, "played": false, "play_count": 0, "last_played_at": null, "file_id": null},
  {"item_id": 4812, "position_ms": 512000, "played": false, "play_count": 0, "last_played_at": 1795200000000, "file_id": 9901}
], "seq": 1310}
```

**A retry.** The three calls take an `Idempotency-Key` header: 1 to 100 visible ASCII characters, such as a UUID, once. A mark that is sent again because its answer was lost finds nothing left to change, and would answer that nothing was replaced, so that the Undo of the first answer is gone. A request with a key that the server has an answer for is not done again: it gets the first answer as it was, status and body, with `Idempotent-Replayed: true`. A key is a person's, so two people's are not each other's, and belongs to one request: the same method, address and body. The same key on another request is `409` with code `conflict`. A request that waits on the first one's end gets its answer too. Only a success is kept, so a request that failed can be sent again under its key. The server keeps the answers in memory, at most 256 of them, 1 MiB together and none over 256 KiB, for 10 minutes each, and a restart forgets them; an answer over 256 KiB is not kept, and its retry is done again. These figures are a proposal, to confirm in use. A malformed key is `400`. Without the header the call is as it was.

**Undo.** `PUT /items/state` with `{"states": [ … ]}` writes each entry as given, for the signed-in user, and returns `204`. Entries have the shape above, at most 2000 of them, so a longer `previous` goes back in several requests, and the body is at most 512 KiB (1). An entry is for a film, an episode or a home video, and one with `played` true has `position_ms` 0: anything else is `400`. An entry for an item that no longer exists is skipped. Its `file_id` is written when it is one of the item's files; null, left out, or a file that is no longer the item's keeps the file the state has, since nothing but a playback names one. A client asks for `previous`, keeps it with its `seq` while its Undo is on screen, and sends it back if Undo is pressed.

**An Undo that leaves what changed since.** Between the mark and Undo another device may report progress on one of the items, and a blind write would lose it. With `"if_seq": 1310`, the `seq` that the mark answered, an item whose stored state was written after that value is left as it is, whatever entry is given for it, and the call answers `200` and the ids it left:

```json
{"skipped": [4812]}
```

The ids come in the order of the first entry for each, and `skipped` is `[]` when nothing had changed. A state is written when a playback reports, when an item is marked and when an Undo writes it, so an item that was marked again, or whose file was deleted, is left too. An `if_seq` below 0 is `400`. Without it every entry is written, as a state is when nothing is known of what came between, and the answer is `204`. Nothing else sets a position or a play count directly: playback uses `POST /progress`.

### 7.8 Track preferences

A track choice is kept at four levels (D110): for a season, for a series, as the user's default for a library, and as the user's general default. Each is set on its own, and a detail gives the ones an item has, in order (2.2).

`PUT /items/{id}/prefs`, sent when the user picks an audio or subtitle track during an episode, with the id of the episode's season (its `season_id`). `204`, and `404` for an id that is neither a season nor a series, as a film's or an episode's is:

```json
{"audio_lang": "jpn", "audio_title": "FLAC 2.0", "audio_channels": 2, "sub_lang": "eng", "sub_title": "Signs & Songs", "sub_forced": false, "sub_mode": "on"}
```

`sub_mode` is required. A language is the `lang` of a track as the detail gives it, or null: at most 16 letters, digits and hyphens. A null language beside what a track looked like says that the chosen track names none (`10-clients.md`, section 3; D94). The other four are what the chosen track looked like, read from the track in the detail, and each may be left out or null:

| Field | Is | Limit |
|---|---|---|
| `audio_title`, `sub_title` | The track's `title`. | 1 to 200 bytes of text. Anything longer, or empty, is `400`: a client sends null for a track without a title. |
| `audio_channels` | The audio track's `channels`. | A whole number from 1 to 255. Null for a file beside the video, which has none known. |
| `sub_forced` | The subtitle track's `forced`. | `true`, `false` or null. |

Two tracks of one language are told apart by these, and by nothing the server decides: a dual-audio release has two English subtitle tracks, "Full" and "Signs & Songs", and often an audio track in stereo beside one in 5.1. The server stores what it is sent, and does not check it against any file. How a client picks the next episode's tracks from it is in `10-clients.md`, section 3.

The call replaces the whole choice. What it leaves out is null afterwards, so a client that sends a language alone, as a settings page does when the language is changed, forgets the title and the channels that belonged to the language before. A choice made before `track_flags` (3.1) has the four null, and is a choice of languages. A server without the name ignores the four and keeps the languages: a client that sends them checks `api.features` first.

What it writes depends on what the id is:

- **A season:** the season's choice, and the same as the series' choice. So a season without a choice of its own follows the last one made in the series, and a season with its own keeps it.
- **The specials,** season 0: theirs alone. The series' choice stays as it is.
- **A season, with `?season_only=true`:** the season's alone, whichever it is. A client uses it to put back a season's choice that it reset, and for nothing else. It is `true` or `false`, and anything else is `400`. With a series' id it is `404`.
- **A series:** the series' choice, and the choices of its seasons, the specials too, are forgotten. That is what a settings page sends, and it is what a client sends that knows no levels, so such a client's pick is what every episode of the series starts on, as before.

The next episode then arrives with the choice in `prefs`, so it starts on the right tracks and no switch is needed.

`PUT /libraries/{id}/prefs` with the same body sets the user's default for a library. `204`, and `404` for a library that is not there or that the user may not see (section 4). `PUT /auth/me/prefs` with the same body sets the user's general default. `204`. All are a person's own settings, so a `playback` token makes them as a `full` one does (3.2).

- `DELETE /items/{id}/prefs` forgets a choice. A season's: the season follows its series again. A series': its seasons' choices are forgotten with it, and the series follows the user's default for its library. `204`, also when there was none. In `/changes` each that was forgotten is a row with `sub_mode` null and every other choice null, in `season_prefs` or `prefs`.
- `DELETE /libraries/{id}/prefs` forgets the default for a library, which then follows the general one. `204`, and a row of `library_prefs` in the same form.
- **Undo of a reset** sends back what was forgotten: for a series, its choice, and then each season's with `season_only=true`; for a season, its own with `season_only=true`; for a library, its own. A client takes them from `GET /auth/me/prefs`, below, before it resets.
- The general default is not in `/changes`. A client reads it with `GET /auth/me/prefs` when it starts, and a detail's `prefs` and `prefs_fallback` already have it. Changing them takes a sequence value, so that person's `ETag`s move (section 1).
- `GET /auth/me/prefs` returns the general default and every library, series and season with a choice of its own, for a settings page: libraries by id, as `GET /libraries` lists them, series by title, and seasons by their series' title, then in order, the specials last. What is hidden from the user is not in it:

```json
{"defaults": {"audio_lang": "eng", "audio_title": null, "audio_channels": null, "sub_lang": "eng", "sub_title": null, "sub_forced": null, "sub_mode": "auto"},
 "libraries": [{"library_id": 2, "name": "Anime", "audio_lang": "jpn", "audio_title": null, "audio_channels": null, "sub_lang": "eng", "sub_title": null, "sub_forced": null, "sub_mode": "on"}],
 "series": [{"series_id": 377, "title": "Harbor Lantern", "audio_lang": "jpn", "audio_title": "FLAC 2.0", "audio_channels": 2, "sub_lang": "eng", "sub_title": "Signs & Songs", "sub_forced": false, "sub_mode": "on"}],
 "seasons": [{"season_id": 378, "series_id": 377, "series_title": "Harbor Lantern", "season": 1, "title": "Season 1", "audio_lang": "jpn", "audio_title": "FLAC 2.0", "audio_channels": 2, "sub_lang": "eng", "sub_title": "Signs & Songs", "sub_forced": false, "sub_mode": "on"}]}
```

### 7.9 Playing in a browser, and a file's fonts and subtitle tracks

A browser cannot open the Matroska stream of 7.3, and most cannot open the files themselves. For a page the server makes fragmented MP4, and the page plays it through Media Source Extensions (D39). It was tried in Chrome, Firefox and WebKitGTK, decoding in software, and not on real hardware: `05-playback.md`, section 13.

**The page decides**, as every client does (7.1), from `files[]` and from what the browser says it can decode (`MediaSource.isTypeSupported`, or `ManagedMediaSource` on an iPhone):

1. Video. If the browser can decode `video.mp4_codecs`, ask for the video as it is: `v=copy`. If not, ask for a codec that `GET /server` lists and the browser decodes: `h264` where the browser has nothing better to say, or `vp9` or `av1` where it decodes that one well (D77).
2. Audio, one track at a time. If the browser can decode that stream's `mp4_codecs`, ask for it as it is. If not, ask for `a=aac`.

What a browser says it decodes is not always what it plays: a page that fails to append what it was sent asks again for what it can, the video re-encoded or the audio as AAC.

**Two requests**, one stream each, appended to two source buffers:

- `GET /files/{id}/video.mp4`
- `GET /files/{id}/audio.mp4`

| Parameter | On | Values | Default | Meaning |
|---|---|---|---|---|
| `v` | video | `copy`, `h264`, `hevc`, `vp9`, `av1` | required | Copy the video, or re-encode it. A re-encode takes a transcode slot, and `depth`, `max_h`, `seek` and `ticket` work as in 7.3. |
| `track` | audio | a stream index | required | Which audio stream: one of the file's own, not a file beside it. |
| `a` | audio | `copy`, `aac` | `copy` | Copy the audio, or re-encode it to AAC, at 96,000 bits a second for each channel, in mono, stereo or 5.1: a track with more channels is mixed down to 5.1. |
| `start_ms` | both | milliseconds | 0 | Where to start, counted from the file's start. One at or past the file's `duration_ms` is `400`. |
| `session` | both | client's playback id, at most 64 characters | none | Ties the streams to their progress reports (7.6), and names what a new request replaces. |

Behaviour:

- `Content-Type: video/mp4` or `audio/mp4`, chunked, `Cache-Control: no-store`. No `Range`: the stream cannot seek.
- The response header `X-Runnel-Codecs` names what is in the stream, such as `av01.0.08M.10` or `mp4a.40.2`, for `addSourceBuffer`: what the stream's own header says, which may differ in its last parts from `mp4_codecs`.
- Each stream is an initialisation segment and then fragments, and each fragment can be appended as it arrives. A fragment is half a second of what is copied, and a fifth of a second of a re-encoded video.
- **Times are the file's, counted from its start, as in 7.3, plus the offset that `X-Runnel-Offset-Ms` gives: 10000.** The page takes it off with the source buffer's `timestampOffset`, `-10`. A frame of a video with B-frames is decoded before it is shown, at the file's start before time 0, which a fragment cannot write (`05-playback.md`, section 13.2).
- Copied video starts at the keyframe at or before `start_ms`, and the audio about there too. The page plays from where both have arrived, or seeks forward inside its buffer to the exact position, which costs decode time. In a transport stream, which has no index, the server asks ffmpeg to start 5 seconds earlier, and the stream starts at the first keyframe after that: a file whose keyframes are further apart than 5 seconds can start after the position (`05-playback.md`, section 4.1).
- A re-encoded video carries the video alone, under the rules of 7.3 for slots, who gives way, the ticket and the headers `X-Runnel-Encoder` and `X-Runnel-Warmed`.
- A copy takes no transcode slot, and the audio none. A token has at most one video and one audio stream for a session: a new request ends the one before it, and, of a re-encode, takes its slot. A token has at most 8 of these streams at once, four playbacks: one more ends the oldest.
- **How the stream ends** is as in 7.3: cleanly only at the file's end, and otherwise with its connection reset, so a page asks again from where its buffer ends. A request that a newer one replaced before it answered is `409` with code `conflict`.
- **A seek** outside what is buffered: stop both requests, empty both buffers, ask again with the new `start_ms`.
- **An audio switch**: stop the audio request, empty the audio buffer, ask for the other `track` from the current position. The video request is untouched.
- A page that reads no more of a stream, as a paused one does, holds its ffmpeg and nothing else. One that was stalled long enough behind a proxy that ends it asks again, as after any early end.
- Errors as in 7.3, the `reason` `dolby_vision` of a re-encode among them, and `409` with code `unsupported` for a stream that cannot be copied, its `mp4_codecs` null, when a copy is asked for, and for an audio track that cannot be decoded.
- An admin's stop (8.7) ends a session's streams, copies too. `GET /admin/sessions` lists a copy by its progress reports, with `mode` `remux` and no `transcode`.
- A page asks for both streams with `fetch` and sends the header, so it needs no media token and puts no token in an address. The calls take `?t=<media token>` all the same, as every `GET` call under `/files/{id}/` does, the subtitle and font calls below too.

**Subtitles and fonts** are separate requests, and the page draws them over the video (D40), with the calls below.

`POST /files/{id}/prepare` takes `"container": "mp4"` with a transcode's parameters, so that the ticket is claimed by `video.mp4`. With `"extract": true`, on a prepare of either mode, it also starts the subtitle pass, so the tracks are ready when Play is pressed.

**A file's fonts and text subtitle tracks, as files** (D67). For every client: an app keeps a file's fonts and gives them to its player, so that a transcode need not carry them (`fonts=false`, 7.3), and a page draws subtitles over its video.

- `GET /files/{id}/attachments/{idx}?fp={fingerprint}` returns one of the file's attachments, a font as a rule, byte for byte as the file holds it. `idx` is the attachment's, from `files[].attachments`.
- `GET /files/{id}/subs/{idx}.ass?fp={fingerprint}` returns one of the file's text subtitle tracks as an ASS file. A track in ASS is copied as it is; one in SSA, SubRip, WebVTT, MP4's `mov_text` or plain text is converted by ffmpeg. Its times are the file's own, counted from its start, as a transcode's stream has them (7.3).
- `fp` is the file's `fingerprint` (2.2), and is needed. Under an address that carries it, what is sent never changes, so it is sent with `Cache-Control: private, max-age=31536000, immutable`: a client fetches it once and keeps it for as long as the file is the same. A file that is replaced has another fingerprint, and so other addresses. Its old ones answer `404`, and its detail has the new.
- An attachment is sent as `font/ttf`, `font/otf`, `font/sfnt`, `font/collection`, `font/woff` or `font/woff2` when its `mime` names a font, by those names or the older `application/…` ones, or else when its `filename` ends in `.ttf`, `.otf`, `.ttc`, `.woff` or `.woff2`. Any other is sent as `application/octet-stream`, whatever it says it is: what a file says is not to be taken as a page or a script. A track is sent as `text/x-ssa; charset=utf-8`. Both by range, and with `X-Content-Type-Options: nosniff`.
- The first request for one of a file's attachments makes the server copy all of them out of the file into its data directory (`02-architecture.md`, section 7): ffmpeg reads the file's header and the attachments, not the whole file. The first request for one of its text tracks makes the server read through the whole file once and write every text track. Each such request waits for its pass. In a development sandbox, on a generated 238 MB file with 30 MB of fonts and two text tracks, held in memory, with ffmpeg 6.1.1 and 8.0.1 (`05-playback.md`, section 10.1): 0.17 to 0.27 s for the fonts, and 0.21 to 0.29 s for the tracks. From a disk, the tracks take as long as reading the whole file does, and the fonts as long as reading them: untested. Later requests are answered from disk.
- A pass is background work: it waits while a playback starts (`02-architecture.md`, section 5; D72), and two run at once on the server. A request whose pass has waited 15 seconds for those is answered `503` with code `busy` and `Retry-After: 5`, and nothing is held for it. So a client asks for a file's fonts when the file's page opens, before Play is pressed.
- Errors: `400` without `fp`. `404` for a file that is unknown or not offered for playback (7.2), an `fp` that is not the file's fingerprint, an `idx` that is not one of its attachments or subtitle tracks, and a file whose content on disk is not what was scanned, which the next scan reads again. `409` with code `unsupported` for a subtitle track of pictures (PGS, VobSub, DVB), which is not available as text in version 1. `503` with code `unavailable` while the file is missing or its disk is away, or cannot be opened, and while the server stops. `500` with code `extract_failed` when ffmpeg could not extract, with what it said, the file named without its path.
- A subtitle file that sits next to the video is a file already: `GET /files/{id}/external/{external_id}` (7.2). The same as ASS, `GET /files/{id}/external/{external_id}.ass`, is for a page: an `.ass` or `.ssa` file as it is, and a `.srt` or `.vtt` file converted, read as UTF-8, UTF-16 with its mark, or else Windows-1252, which is a guess. It is sent as `text/x-ssa; charset=utf-8` with an `ETag` and `Cache-Control: private, no-cache`. `409` with code `unsupported` for `.sub` and `.sup`, and `500 extract_failed` for a file that ffmpeg cannot read.
- Picture subtitles (PGS, VobSub) are not available to a page in version 1.

## 8. Administration

All of these need a `full` token whose user is an admin (3.2). Anyone else gets `403` with code `forbidden`, and an admin's `playback` token `403` with code `playback_only`. The local admin token that the server writes into its data directory works for them too, from the server's own host only (`02-architecture.md`, section 6): it is how the subcommands reach the server. They serve the web interface's administration pages and the command-line tool. The apps use them only to approve a pairing code as someone else, which takes an admin's `full` token: `GET /admin/users` for the list to choose from.

### 8.1 Settings

Three settings can be changed while the server runs, and are kept in the database. Everything the server needs in order to start stays a flag or an environment variable (D17, D34, D54).

`GET /admin/settings`:

```json
{
  "server_name": {"value": "Upstairs", "locked": false},
  "tmdb_key": {"set": true, "hint": "c41f", "ok": true, "checked_at": 1795200000000, "locked": false},
  "anime_files": {"enabled": false, "files": [
    {"name": "anime-offline-database.jsonl", "url": "https://github.com/manami-project/anime-offline-database/releases/latest/download/anime-offline-database.jsonl",
     "source": "https://github.com/manami-project/anime-offline-database",
     "licence": "Open Database License 1.0 (ODbL); its contents under the Database Contents License 1.0 (DbCL)",
     "every_days": 7, "version": null, "entries": 0, "fetched_at": null, "error": null},
    {"name": "anime-list-master.xml", "url": "https://raw.githubusercontent.com/Anime-Lists/anime-lists/master/anime-list-master.xml",
     "source": "https://github.com/Anime-Lists/anime-lists", "licence": null,
     "every_days": 1, "version": null, "entries": 0, "fetched_at": null, "error": null}
  ]},
  "metadata_language": "en-US"
}
```

`PATCH /admin/settings` takes any of them, `{"server_name": "Upstairs", "tmdb_key": "…", "anime_files": true}`, and returns the same body as the `GET`.

- `locked` is true when the server's environment sets the value. The environment wins, and changing a locked value here is `409` with code `locked`.
- The key is never sent back. `hint` is its last four characters, and null for a key shorter than 12 characters, of which four would give away too much.
- The key is TMDB's API read access token or its API key, either of them as TMDB's account settings show it: 1 to 1000 characters, printable, without spaces (`06-library-and-metadata.md`, section 6.4).
- A new key is checked against TMDB before it is stored, with one request. `400` with code `bad_key` when TMDB refuses it, or when it is not of that form. `502` with code `upstream` when TMDB cannot be reached, answers with something else, or has asked the server to wait. Neither stores it. `"tmdb_key": null` removes the key. A key is sent nowhere but to TMDB, and never back.
- `ok` and `checked_at` come from the last request the server made with the key: of the key stored here, or of the environment's. `ok` is null, and `checked_at` too, before any request. Without a key, `set` is false and `hint`, `ok` and `checked_at` are null.
- **`metadata_language`** is the language that titles and details are fetched in, and the country whose age ratings are kept (`RUNNEL_LANGUAGE`; D120; `06-library-and-metadata.md`, section 6.3). Only the server's environment sets it: a `PATCH` that names it is `400`, as for any other field.
- A server name has 1 to 40 characters, no control characters and no space at either end. `"server_name": null` removes it, and the host name is shown again. Any other field is `400`.
- **`anime_files`** is an admin's agreement to the download of the anime profile's two files (D54; `06-library-and-metadata.md`, sections 6.4 and 6.5). It is off until it is set. Each file is named with where it is downloaded from, the project that publishes it, its licence (null when it names none), and how often it is fetched at most; and with what the server holds of it: the release or the version read (`version`), how many entries it kept, when it was last read whole or found unchanged, and the last failure's message. `true` queues their download (`GET /admin/tasks`, kind `anime`); `false` stops it and drops everything read from them, and the anime libraries' series are numbered again without Anime-Lists; matches made by the files stay (`06-library-and-metadata.md`, section 6.5). Anything but `true` or `false` is `400`.

### 8.2 Libraries, folders and scans

| Endpoint | Purpose |
|---|---|
| `GET /admin/libraries` | Libraries with their folders, what a scan is doing now, each folder's last scan, and a scan's changes that are held for an admin. |
| `POST /admin/libraries` | Create: `{"name": "Anime", "kind": "shows", "profile": "anime", "roots": ["/media/anime"]}`, and `"new_on_home": false` to keep its new items off Home (D56). Returns `201` with `{"id": 2, "name": "Anime", "kind": "shows", "profile": "anime", "new_on_home": true, "roots": [{"id": 2, "path": "/media/anime", "available": true}]}`, and the library's first scan starts. |
| `PATCH /admin/libraries/{id}` | Change: `{"name": "Anime", "profile": "anime", "kind": "mixed", "new_on_home": false, "add_roots": ["/media/anime-3"], "remove_roots": [3], "move_roots": [{"id": 2, "path": "/mnt/disk2/anime"}]}`, any of them. Returns the library as `POST` does. |
| `DELETE /admin/libraries/{id}` | Remove the library, with its items and everyone's watch state for them. Returns `204`. |
| `GET /admin/fs` | The folders inside a folder on the server, for choosing a library's folders. Parameter: `path`. |
| `POST /admin/scan` | `{"library_id": 2}` or `{}` for all; an empty body is all too. `{"library_id": 2, "allow_removes": 29}` scans the library and lets its held changes through (below). Returns `202` with `{}`, `404` for a library that does not exist, and `409` with code `conflict` for an `allow_removes` that is not what is held now. A scan asked for while one runs is gathered into the next. A scan asked for here also tries again the files that could not be read, and the probes that were given up (`06-library-and-metadata.md`, section 3). |
| `POST /admin/libraries/{id}/refresh` | Fetch details again for every matched film and series of the library whose metadata is past its age, 30 days, or 7 for a series that airs, and for what failed (`06-library-and-metadata.md`, section 6.3). What is younger is read from the provider's cache, so a second refresh asks the provider for nothing. Returns `202` with `{}`, `404` for a library that does not exist, and `409` with code `no_key` when no metadata key is set. |
| `GET /admin/parse-report` | How every file's name parsed (`06-library-and-metadata.md`, section 4), counted by class for each library, with the files asked for, and the files ffprobe could not read. Parameters: `library`; `class`, a class or `all`; and `noted=true` for the noted files only. A noted file makes an item and has a note: it is one of several files that make an item and whose names do not tell them apart, or it sits in a folder that is not a season folder (sections 4.2 to 4.4 there), or, in a mixed library, it is a film's whose files, read as episodes, give different numbers (section 4.10 there). A file read as an episode's has `season` and `episode`, a film's has neither. Left out, the files listed are those in `guess`, `unnumbered` and `none`, and the noted ones. `unnumbered` is an episode without a number (D51): it makes an item, and its `episode` is null; its reason is its note, which does not count it as noted. A file that a word in its name makes an extra, such as `NCOP`, is not among the files or the counts, as an extra the scanner tells is not (section 4.3 there). The names are parsed again for each request: nothing about it is stored. |

`GET /admin/libraries`:

```json
{"libraries": [
  {"id": 2, "name": "Anime", "kind": "shows", "profile": "anime", "new_on_home": true, "items": 241,
   "scan": {"state": "probing", "done": 1108, "total": 1790},
   "held": null,
   "roots": [
     {"id": 2, "path": "/media/anime", "available": true,
      "last_scan": {"at": 1795190000000, "ms": 96, "added": 2, "changed": 0, "removed": 0, "error": null}},
     {"id": 3, "path": "/media/anime-2", "available": false, "last_scan": null}
   ]}
]}
```

- Creating a library: `kind` is `movies`, `shows`, `mixed` or `videos`, `profile` is `default` (when left out) or `anime`, and `new_on_home` is `true` (when left out) or `false`. The anime profile is for a films, a shows or a mixed library; in a films library it looks each film up among the anime files' film entries first (`06-library-and-metadata.md`, section 6.5). A home-videos library matches nothing, so it has the default profile only: `anime` is `400`, when it is created and when it is changed. A library has 1 to 32 folders, each an absolute path to a folder the server can open, stored without a trailing slash. The server opens it and reads one name from it, without looking at what the name stands for: a folder that it may not list or go into is `400` with code `bad_request`, and so is one that is not open within 30 seconds, the time the folders of a call have together, as on a network mount whose server is gone. When the server waits for so many other folders that it could not look, which takes 64 that do not answer, it is `503` with code `unavailable`. A folder that is, contains or lies inside one that a library already scans is `409` with code `conflict`, and so is a name that is taken. Folders are compared as their paths are written and also where those lead once every symbolic link is followed, so one folder cannot be scanned under two names; a folder that is away, or whose path cannot be followed within 30 seconds, is compared as written. A change that adds and moves no folder compares nothing, and waits for none. Library names are compared with their case.
- Changing a library: `PATCH` changes everything it is given or nothing, and leaves alone what it does not name: a call without `profile` keeps the library's profile, of whichever kind it is. `add_roots` are folders as when creating, and `remove_roots` the ids of the library's own folders. The library keeps 1 to 32 folders. A folder that one call both removes and adds, by the same path, stays as it is, with its id and what was built from it, as if the call had named neither; the web interface puts a folder that was removed and is added again back into the list before it saves. `kind` is `mixed`, for a films or a shows library, or the library's own kind, which changes nothing: no other change of kind is allowed (D49), and a mixed library stays mixed. Any other kind is `400` with code `bad_request`, and so is any other field. `new_on_home` is `true` or `false`; it changes no item, and reaches clients in the library's entry in `/changes` (section 5). A changed `profile` builds the library again at once, so that its series are numbered by Anime-Lists or no longer are; a library that becomes `anime`, with the anime files held, also has everything without a match searched for again at once, the files first (`06-library-and-metadata.md`, section 6.5). Folders added are scanned at once, and so is a library made mixed: its folders are read again as a mixed library's, every folder that reads as it did keeps its items, their ids and everyone's watch state, and a folder that reads as the other kind now is a new item, its old one going to clients in `deleted` with the watch state on it; the server keeps the old one for 30 days, as any item that goes (`06-library-and-metadata.md`, section 5). When many items would go that way, the scan's changes are held (below). The kind cannot be changed back. A folder removed first lets the titles built from it follow their files, where these were moved into another folder that a library scans and a scan has found them there: with their ids, everyone's watch state, their places on My list and their matches, joined with what anyone did with the titles that the moved files had made meanwhile, in this library or in another, which is then scanned too (`06-library-and-metadata.md`, section 2.1, "A folder taken out"). Clients are sent them as items that changed. Everything else that was built from the folder goes at once, with everyone's watch state for it, and reaches clients in `deleted` (section 5). It is deleted, and not kept for 30 days as an item that a scan finds gone is. The collections and the series that counted what went, and the items that played a file of the folder as another version, are sent again with their counts, and the library is scanned, which makes its collections again from the films it has. It is `409` with code `conflict`, and nothing is changed, when the titles cannot follow their files because a scan's changes are held where the files are now (`held`, below), which are put right or let through first, or because they are not read as the titles they were there, as several films read as one, which is put right and scanned first. A change has 4 minutes (`02-architecture.md`, section 9), since a folder of tens of thousands of files takes long on a slow machine; a proxy in front of the server may give it up sooner, and then it is either made whole or not at all. Nothing else is written while the titles follow, as while a large library is built. It is `503` with code `busy`, a `Retry-After`, and nothing changed, when many of the moved files are not probed yet and reading them takes longer than half that time, or when the time is up, as while a library that the titles would follow into is still being built; probing goes on meanwhile. Any other answer than `200` means that nothing was changed.
- Moving a folder: `move_roots` gives folders of the library, each by its `id`, the `path` it is at now, as after a disk was mounted elsewhere or the folder was renamed. The folder keeps its id, its files and what was built from them: the call writes the path and nothing else, deletes nothing, writes no item, and sends clients nothing but the library. The library is scanned at once, and the scan finds each file by its path below the folder, which is as it was. A path is an absolute path to a folder that the server can open, as when creating (`400`), and may not be, hold or lie inside another folder that a library scans (`409` with code `conflict`); the folder's own old path does not count. A folder that is not the library's, that is named twice, or that is in `remove_roots` too is `400` with code `bad_request`. The folder itself is moved first, by the admin: at a path where its files are not, the scan marks them missing and keeps them for 30 days, as any missing file, and finds them again when the path is put right; a path that lists empty reads as a folder that is away, and nothing is marked (`06-library-and-metadata.md`, section 2.1). `runnel library move-root` calls it (`02-architecture.md`, section 6).
- Removing a library: clients learn of it from `library_ids` (section 5). A removed library's id is never given to another, nor a removed item's (`03-data-model.md`, section 4).
- `items` counts the library's films, series and home videos.
- `scan.state` is `idle`, `walking` (going through the folders and building items from them, with no numbers yet), `probing` (reading what was found: `done` of `total` files) or `failed`: nothing is running, and the last scan of one of the folders ended with an error, which that folder's `last_scan.error` holds. A folder that is away is such an error, and so is one whose scan left out links that lead out of it (`06-library-and-metadata.md`, section 2.3). `done` and `total` are there while probing only.
- `last_scan` is the folder's last scan of any kind: asked for, nightly, or set off by a change on disk. `added`, `changed` and `removed` count files.
- `held` is null, or a scan's changes that the server did not make (D59; `06-library-and-metadata.md`, section 5): building the library's items would have taken many of them out of it at once, though the server still knows a file of each. Many is more than 10 films, home videos, series and episodes, or 2 titles or more that are more than half of the titles in one folder of titles, such as a category of three films. That is what a file or a folder in the wrong place does: a video, or a season folder, put straight into a folder of films or of series makes that folder one title of everything in it. Nothing was written below the folders that `held` names: the items there are as they were before the scan, and new files there have made no items yet. Everything else that the scan read is built as ever.

  ```json
  "held": {"since": 1795190000000, "removes": 29,
           "folders": [{"root_id": 2, "path": "/media/anime/films", "removes": 29}],
           "examples": [
             {"type": "movie", "title": "Amber Atlas", "path": "/media/anime/films/Amber Atlas (1969)", "removes": 1, "into": "/media/anime/films"},
             {"type": "series", "title": "Glass Harbor", "path": "/media/anime/Glass Harbor (2020)", "removes": 13, "into": null}]}
  ```

  `since` is when a scan of the library was first held. `removes` is how many items would go, seasons not counted, and `folders` says how many below each folder, or lone file, at the top of the library's folders. `examples` are up to 5 of the titles that would go or lose episodes, taken from each folder of `folders` in turn, each `movie`, `series` or `video`, with its folder or file, how many items it stands for (a series with its episodes), and `into`: the folder or file of the title its files would be part of, or null when they would make no item. A title of another library whose files titles of this one would take is counted and named in the same way. Paths are on the server.
- **Ending a held scan.** Putting the file or the folder right ends it: the next scan of those folders that would take no more out than any scan may goes through, and `held` is null again. Or an admin lets it through: `POST /admin/scan` with `library_id` and `allow_removes`, the `removes` that `held` showed. `allow_removes` is a whole number above 0 and goes with `library_id`: `400` with code `bad_request` otherwise. It is a number and not a yes, and it stands for what was read: it is `409` with code `conflict` when the library has nothing held, or when `held.removes` is another number by now, as after the folders changed again. The message says so, and the admin reads `held` again. Accepted, the library is scanned, and that scan's build may take out, below each folder that `held` named, as many items as `held` said for it. A folder where more would go by then is held again, with the new number, and so is a change in any other folder: nothing is let through that was not read. The answer is kept in memory until the scan has run, so after a restart in between it is asked again. What is let through goes as any item goes: to clients in `deleted`, kept on the server for 30 days, and back with its id and everyone's watch state if a scan finds it again (section 5).

`GET /admin/parse-report`:

```json
{"libraries": [{"id": 2, "name": "Anime", "kind": "shows", "files": 1790,
                "counts": {"explicit": 1650, "anchored": 112, "dash": 20, "guess": 7, "unnumbered": 2, "none": 1}, "noted": 2, "unreadable": 1}],
 "files": [{"file_id": 4410, "library_id": 2, "path": "Salt Road (2010)/Season 01/Low Water 07.mkv", "class": "guess",
            "title": "Salt Road", "year": 2010, "season": 1, "episode": 7},
           {"file_id": 4502, "library_id": 2, "path": "Salt Road (2010)/S02/Salt Road - 03.mkv", "class": "anchored",
            "title": "Salt Road", "year": 2010, "season": 1, "episode": 3,
            "note": "in the folder \"S02\", which is not a season folder; one of 2 files that make S01E03, and their names do not tell them apart as versions or parts"}],
 "unreadable": [{"file_id": 5002, "library_id": 2, "path": "Salt Road (2010)/Season 02/Salt Road - S02E03.mkv",
                 "error": "Invalid data found when processing input"}]}
```

`GET /admin/fs?path=/srv/media`:

```json
{"path": "/srv/media", "parent": "/srv", "truncated": false, "folders": [
  {"name": "films", "path": "/srv/media/films", "entries": 1284, "readable": true},
  {"name": "shows", "path": "/srv/media/shows", "entries": 241, "readable": true}
]}
```

- Folders only, by name, at most 500. `truncated` says when there were more. Names that begin with a dot are left out. A link to a folder is listed as a folder: it can be a library's folder, though a scan follows no link to a folder inside one (`06-library-and-metadata.md`, section 2.3).
- `entries` counts what is directly inside a folder, up to 100,000: a folder that holds more says 100000. Nothing deeper is counted: that would wake disks and could take long. A folder the server cannot read has `readable` false and `entries` null. A request that the client ends is not read on. One whose folders do not open within a minute, as on a disk that is away, is `503` with code `unavailable`, and so is one the server had no room to look at, as above.
- Without `path` it lists `/`, whose `parent` is null. A `path` must be absolute: `400` otherwise. A path that is not a folder, or a folder the server cannot read, is `404`.

### 8.3 Background work

`GET /admin/tasks`:

```json
{"work": [
  {"kind": "probe", "library_id": 2, "state": "paused", "paused_by": "playback", "done": 1108, "total": 1790, "failed": 0, "error": null, "since": 1795189000000},
  {"kind": "image", "library_id": 1, "state": "paused", "paused_by": "playback", "done": 0, "total": 212, "failed": 0, "error": null, "since": 1795189500000},
  {"kind": "fetch", "library_id": 1, "state": "failed", "paused_by": null, "done": 40, "total": 43, "failed": 3, "error": "TMDB answered 401", "since": 1795180000000}
]}
```

- One entry for each kind of work in each library, not one for each file. The kinds are in `06-library-and-metadata.md`, section 9.
- `state` is `running`, `queued`, `paused`, or `failed` when nothing is left to run and some of it failed after its retries.
- `paused_by` is `playback` while something is starting to play, for every kind but `match` and `fetch`, which wait on the provider and go on then (`02-architecture.md`, section 5); or `provider` while a provider has asked the server to wait.
- `done` and `total` count the units since that entry's queue was last empty. `error` is the last failure's message: of a task that failed, or else of one that waits to be tried again.
- `POST /admin/tasks/cancel` with `{"kind": "image", "library_id": 1}` drops what is queued and what failed. What is running finishes. The next scan or refresh finds cancelled work again.
- `POST /admin/tasks/retry` with the same body queues what failed again.
- Both answer `{"count": 12}`: how many tasks they dropped or queued. `library_id` is null, or left out, for work that is no library's, such as `import` and `anime`. Any other `kind` than those is `400`.

### 8.4 Review and matching

| Endpoint | Purpose |
|---|---|
| `GET /admin/review` | Items that are unmatched or matched with low confidence, with why. Parameters: `state` (`unmatched` or `review`; both without it), `limit` (1 to 200, 50 by default), `cursor`. The response carries `counts` for both states. |
| `GET /admin/items/{id}/candidates` | Search a provider for matches, for a film or a series. Parameters: `q` (the item's title without it), `year` (the item's year without it; empty for none), `provider` (`tmdb`, the only one). The candidates are scored as matching scores them, best first. It waits for the provider, at most 10 seconds: `409` `no_key` without a key, `502` `upstream` when the provider cannot be asked or does not answer in that time. |
| `GET /admin/items/{id}/match` | A film's or a series' match as it is, with the numbering and the offsets kept with it: what a dialog that changes it begins from. |
| `PUT /admin/items/{id}/match` | Make, fix or change a match: `{"provider": "tmdb", "value": "123456", "season_offset": 0, "episode_offset": 0, "numbering": "seasons"}`. Stored by folder, so it survives rescans. |
| `DELETE /admin/items/{id}/match` | Forget the match. The item becomes unmatched. |
| `GET /admin/items/{id}/unlisted` | The episodes of a matched series that the provider does not list, each with its file, and those that were left as they are. |
| `PUT /admin/items/{id}/unlisted` | Leave those episodes as they are, which takes the series off the review list until another comes, or put them back: `{"left": true}`. |
| `POST /admin/items/{id}/refresh` | Fetch metadata again, asking the provider whatever the age of what it has: a film's or a series' details, and every season the series holds. A season or an episode refreshes its series. Returns `202` with `{}`; the fetch runs in the background (`GET /admin/tasks`, kind `fetch`). An item that is unmatched or on the review list, without an id and without a manual match, is searched for again instead, asking the provider (kind `match`; `06-library-and-metadata.md`, section 6.2). `404` for an item that does not exist, `400` for another type, `409` with code `no_key` when no metadata key is set. |

- **The review list** holds every film and series that is `unmatched` (`state` `unmatched`) or on review (`review`), every episode with neither a number nor a decimal (D51, D122) that is not left as it is (`review`), and every matched series with an episode that the provider does not list and that is not left as it is (`review`), by library, then title:

```json
{"items": [
  {"id": 12, "type": "movie", "library_id": 1, "library": "Films", "title": "Glass Harbor", "year": null,
   "path": "/media/films/Glass Harbor", "state": "review", "confidence": 0.9,
   "why": {"reason": "too_close", "candidates": 2, "best": 0.9, "second": 0.9}},
  {"id": 31, "type": "series", "library_id": 2, "library": "Shows", "title": "Ferry Signal", "year": 2016,
   "path": "/media/shows/Ferry Signal (2016)", "state": "unmatched", "confidence": null, "why": {"reason": "no_results", "candidates": 0}},
  {"id": 77, "type": "episode", "library_id": 2, "library": "Shows", "title": "Harbor Lantern - The Lighthouse", "year": null,
   "path": "/media/shows/Harbor Lantern (2021)/Season 01/Harbor Lantern - The Lighthouse.mkv", "state": "review", "confidence": null,
   "why": {"reason": "unnumbered"}, "series_id": 30, "series_title": "Harbor Lantern", "season": 1},
  {"id": 40, "type": "series", "library_id": 2, "library": "Shows", "title": "Salt Road", "year": 2010,
   "path": "/media/shows/Salt Road (2010)", "state": "review", "confidence": 0.97, "why": {"reason": "unlisted", "episodes": 2}}
], "counts": {"unmatched": 4, "review": 8}, "next": null}
```

  `path` is the item's folder, or its file, on the server. `why` is the matcher's note without what only it reads (`06-library-and-metadata.md`, section 6.2): `no_results`, `low_score`, `too_close` or `id_not_found`; `unlisted` with `episodes` for a matched series with episodes that the provider does not list, how many of them are not left as they are (`06-library-and-metadata.md`, section 6.8); `unmapped` with `files` in its place where they are all of one running count, and do not map; `not_searched` for an item never searched for, as without a key; `unnumbered` for an episode without a number, whose name gives no decimal either. A film or a series whose folder, in a grouping folder, has no year and holds no season folder is a title of its own (`06-library-and-metadata.md`, section 4.9), and is on the list with `"stray": true` beside its reason, in state `review` while it is matched, until an admin matches it or leaves it unmatched, or its folder fits; `stray` is also its `reason` when the matcher gave none: `{"reason": "stray", "stray": true}`.
- **The same series twice** (D121). A matched series that shares a provider's id with another series of its library is on the list, in state `review`, with that one in `same_as`, and so is the other with this one: `{"reason": "same_series", "same_as": {"id": 30, "title": "Harbor Lantern", "path": "/media/shows/Harbor Lantern (2021)"}}`. `path` is the other's folder on the server, since the two often have one title; of several, it is the one that was made first. A series that is on the list for another reason keeps that reason and has `same_as` beside it. It leaves the list as a `stray` one does: an admin matches it by hand, to the same id where it was right, or to the right one, or leaves it unmatched; or the other is matched to something else, or goes. One matched by hand is not put on the list again for this, whatever shares its id later: the one that came later is. Not the same series are those of two libraries. And a series of an anime library that has an AniDB id, which the anime files gave it, is the same only as another with that AniDB id: several entries are one TMDB series (`06-library-and-metadata.md`, section 6.5).
- **A candidate**: `{"provider": "tmdb", "id": "402", "title": "Glass Harbor", "original_title": "Glass Harbor", "year": 2016, "poster": "https://image.tmdb.org/t/p/w154/p402.jpg", "score": 1}`, in `{"query": "Glass Harbor", "year": null, "candidates": […]}`. `poster` is a link to TMDB's poster at `w154`, or null: the one place where the API gives an address of the provider's, which the client loads from TMDB itself.
- **The match an item has.** `GET /admin/items/{id}/match`, for a film or a series (`400` for another type):

```json
{"match": {"state": "manual", "confidence": null}, "external_ids": {"tmdb": "402"},
 "title": "Salt Road", "year": 2010, "poster": {"key": "9f2c41d07be3", "w": [185, 342, 500], "ar": 0.667, "color": "#26313a"},
 "provider": "tmdb", "value": "402", "season_offset": 0, "episode_offset": 12, "numbering": "seasons", "anime_lists": null}
```

  `title`, `year` and `poster` are the item's own, as its card has them. `provider` is `tmdb`; `none` for an item left unmatched; or null for one without a TMDB id, and `value` is null for both. The offsets and `numbering` are those of a match by hand, and 0, 0 and null for any other. `anime_lists` is `{"season_offset": 1, "episode_offset": 12}` for a series that Anime-Lists numbers (`06-library-and-metadata.md`, section 6.5), and null otherwise.
- **A match by hand.** `provider` is `tmdb` and `value` TMDB's id. The item's ids are replaced by it, its `match.state` is `manual`, and its folder is scanned and built again at once, after which its details are fetched in the background. Where the id is another than before, what was fetched for the old one is removed first, so nothing of the old title stays. The build lets the match take effect without waiting for a scan: a series is numbered by it, and a film leaves the collection it was in. It is stored by its folder in `overrides`: a build that makes an item of that folder again finds it first, before any id in its names, and a folder renamed takes it along. `season_offset`, `episode_offset` and `numbering` (`seasons` or `absolute`) are a series' only (`400` for a negative `season_offset` with `absolute`, since a running count begins at season 1 or later), and are stored with it: a build applies them to its files' numbers (`06-library-and-metadata.md`, section 6.5). The answer is the item's `match` and `external_ids`, and whether anything was changed: `{"match": {"state": "manual", "confidence": null}, "external_ids": {"tmdb": "402"}, "changed": true}`. `400` for an item that takes no match: a season, a numbered episode, a collection, a video. `400` also for an id that TMDB says it has no film, or series, of, so that a mistyped id is not saved and the item does not leave the review list with what it had before. Without a key, or while TMDB cannot be asked or does not answer within 10 seconds, the id is saved as it is given.
- **What an item has already is not saved again.** A `PUT` with the id, the offsets and the numbering that a matched item has changes nothing: nothing is written, built or fetched, a match that matching made stays one (`matched`, not `manual`), and `changed` is false. A series that Anime-Lists numbers has the id alone, with no offset and no numbering of a person's: saved so, it goes on being numbered by it. Two are saved all the same, since a match by hand takes them off the review list: a matched title that is there for its folder (`stray`), and a matched series that is the same as another of its library (`same_as`).
- **Leaving an item unmatched.** `PUT /admin/items/{id}/match` with `{"provider": "none"}`. The item keeps the title from its file name, leaves the review list and is not matched again. Its ids go, and so does what was fetched for it, and its folder is built again, so that it is titled from its names. Its `match.state` is `ignored`. It is stored by folder like a match, and the `DELETE` undoes it. An episode without a number takes only this, and keeps it on itself, not by folder: it leaves the review list.
- **Episodes that the provider does not list.** `GET /admin/items/{id}/unlisted`, for a series (`400` for another type), lists them by season and number, those outside the specials that have a number:

```json
{"episodes": [
  {"id": 52, "season": 1, "episode": 13, "episode_end": null, "absolute": null, "title": "Episode 13",
   "path": "/media/shows/Salt Road (2010)/Season 01/Salt Road - S01E13.mkv", "left": false}
]}
```

  `path` is its first file, `episode_end` the last number of a file of several episodes, and `absolute` its number in a running count; `left` is true for one that was left as it is. The list is empty for a series that is not matched, or not fetched yet. `PUT` there with `{"left": true}` leaves them all as they are, and with `{"left": true, "episodes": [52]}` those alone; `false` puts them back on the review list. An id that is none of them is passed over. It answers `{"episodes": [52]}`, those that it changed, so that an Undo puts back those and no others. What is left stays so until the provider lists it or the episode gets another number, and another episode that the provider does not list puts the series on the review list again, with that one alone counted.
- **Forgetting a match.** `DELETE /admin/items/{id}/match` removes the folder's row, the item's ids and what was fetched for it, its seasons and its episodes, builds its folder again and then searches for the item. Its `match.state` is `unmatched`, or `matched` again at that build when its names carry ids. An episode without a number goes back on the review list.
- **Ids stay.** A match, a new match, forgetting a match and a refresh never change an item's id, nor anyone's watch state on it. Where a change gives a series' files other numbers, each episode goes with its file, and what was watched of it too; a season is its number, so a season offset can end one season item and make another (`06-library-and-metadata.md`, section 5).
- **A preview.** `PUT /admin/items/{id}/match?dry_run=true` writes nothing and returns how the files would map:

```json
{"files": 112, "mapped": 112, "unmapped": 0, "samples": [
  {"n": 1, "file": "Salt Road - 001.mkv", "season": 1, "episode": 1, "title": "The Long Swim"},
  {"n": 27, "file": "Salt Road - 027.mkv", "season": 2, "episode": 1, "title": "Low Water"},
  {"n": 58, "file": "Salt Road - 058.mkv", "season": 3, "episode": 1, "title": "North Light"},
  {"n": 85, "file": "Salt Road - 085.mkv", "season": 4, "episode": 1, "title": "The Ferry"},
  {"n": 112, "file": "Salt Road - 112.mkv", "season": 4, "episode": 28, "title": "Lanterns Out"}
]}
```

`samples` are the first file, the first file of each later season, and the last file, at most ten. `n` is a running count's number, or else the file's place in the series by season and episode; `season`, `episode` and `title` are null for a file that does not map. Specials and episodes without a number are not among `files`. The preview of what the item has already is of how it is numbered now, by Anime-Lists where that numbers it. The preview waits for the provider, as the search for candidates does (section 6), and writes nothing but the provider's answers into the cache. `400` for an item that is not a series, a provider other than `tmdb`, or an id TMDB has no series of; `409` `no_key` without a key; `502` `upstream` when TMDB cannot be asked, or has not answered all that the preview asks within 10 seconds. A file numbered by season maps when its season at the provider lists its number, as a fetch finds it; the seasons are read for that in the first 5 seconds at most, and where that does not do, a season's numbers are taken to run from 1 to its count.

### 8.5 Import from Jellyfin

The import itself is in `06-library-and-metadata.md`, section 7.

| Endpoint | Purpose |
|---|---|
| `POST /admin/import/jellyfin/users` | `{"url": "…", "api_key": "…"}`. Returns Jellyfin's users, `{"version": "12.0", "users": [{"id": "…", "name": "ada"}]}`, for the form that maps them to people here. |
| `POST /admin/import/jellyfin` | Starts the import, or its dry run, with the body of `06-library-and-metadata.md`, section 7. Returns `202` with `{}` once Jellyfin and the people named are checked. `409` with code `conflict` while one is queued or running. |
| `GET /admin/import/jellyfin` | The state and the report of the running or the last import or dry run. With `full=true`, every row that did not join, for download. `404` before any has run. |

```json
{
  "state": "done",
  "dry_run": true,
  "at": 1795200000000,
  "finished_at": 1795200041000,
  "version": "12.4.0",
  "joined": 10480,
  "not_joined": 11,
  "series_joined": 241,
  "series_not_joined": 1,
  "matches": 3361,
  "states": {"ada": 5120, "noor": 2210},
  "added": 10391,
  "listed": {"ada": 48, "noor": 12},
  "favorites_left_out": 7,
  "missing": [{"type": "movie", "path": "/media/films/Old Film (1999)/Old Film (1999).mkv", "reason": "no file at that path here"}],
  "missing_more": 0,
  "error": null
}
```

- `state` is `running`, `done` or `failed`, and `error` says why a run failed. `missing` holds the first 100 rows that did not join, each with its `type` (`movie`, `series`, `episode` or `video`, Jellyfin's type as named here), Jellyfin's path and the reason.
- Without `dry_run` the import is a dry run: it writes only with `"dry_run": false`.
- `joined` and `not_joined` count Jellyfin's films, episodes and videos, the items that are one file each, which exit criterion 2 of stage 2 is about. `series_joined` and `series_not_joined` count its series. `matches` counts the films and series whose provider ids are written. `states` counts, for each person here, the films, episodes and home videos whose play state is written. `added` counts the films, episodes and home videos whose `added_at` becomes the day they were added to Jellyfin. `listed` counts, for each person here, the favourites that go onto their My list, and `favorites_left_out` the favourites of every person mapped that are no film, series or home video, or null when Jellyfin failed to count them for one of them, which does not fail the import. A dry run counts what the import would write.
- Jellyfin's user names and the names of people here are compared without case. A user Jellyfin does not have, a person who is not here, or a path to rewrite that is not absolute is `400` with code `bad_request`.
- `full` is `true` or `false`.
- A run that the server's stop cut short, or that was still queued then, is `failed` after the restart, and is not taken up again: the key was in memory only (`06-library-and-metadata.md`, section 7).
- A redirect is not followed. It is `502` with code `upstream`, and the message names the scheme and host it points to.
- `400` with code `bad_key` when Jellyfin refuses the key. `502` with code `upstream` when it cannot be reached, or answers with something the server does not read.
- `url` is Jellyfin's address, `http` or `https`, with its base path if it has one. `api_key` is a key made in Jellyfin's dashboard: 1 to 200 printable characters, without `"` or `,`. Either one missing or malformed is `400` with code `bad_request`.
- `version` is the `Version` that Jellyfin's `GET /System/Info/Public` gives. The users are listed by name.

### 8.6 People and devices

| Endpoint | Purpose |
|---|---|
| `GET /admin/users` | `{"users": [{"id": 1, "name": "ada", "is_admin": true, "has_password": true, "devices": 3, "last_active_at": 1795203000000, "libraries": null}]}`. `libraries` is `null` for all libraries, or a sorted list of library ids (`[]` for none). |
| `POST /admin/users` | `{"name": "noor", "password": "…", "is_admin": false, "libraries": [1, 2]}`. Without a password the person signs in by pairing only. `libraries` is optional; left out or `null` means all libraries. Returns `201` with `{"id": 2, "name": "noor", "is_admin": false, "libraries": [1, 2]}`. |
| `PATCH /admin/users/{id}` | Rename, set a new password, make admin or not, or set library access: `{"name": "Noor", "password": "…", "is_admin": true, "libraries": [1]}`, any of them. Returns the person as `GET /admin/users` lists them. |
| `DELETE /admin/users/{id}` | Removes the person, with their progress, their list and their sign-ins. Returns `204`. |
| `GET /admin/tokens`, `DELETE /admin/tokens/{id}` | Signed-in devices, one entry for each person on a device, shaped as in 3.5, its `scope` too, with the `user` added: `{"devices": [{"id": 12, "name": "Living room TV", …, "scope": "playback", …, "current": false, "user": {"id": 1, "name": "ada"}}]}`, the one used last first. Deleting one signs it out, its media tokens with it, and returns `204`. |
| `GET /admin/pairings` | Devices waiting with a pairing code: `{"pairings": [{"device": {"name": "Bedroom TV", "client": "runnel-androidtv/1.0.0"}, "created_at": 1795203000000, "expires_in_ms": 412000}]}`. |

- The last admin cannot be removed or made a non-admin: `409` with code `last_admin`.
- `PATCH` changes everything it is given or nothing, and any other field is `400`. A new password leaves the person's devices signed in: an admin signs them out with `DELETE /admin/tokens/{id}`, and the person's own change of password can sign the others out (3.5). `"password": null` takes the password away: the person signs in by pairing only.
- **Library access (`libraries`, D99).** In `PATCH /admin/users/{id}`, leaving `libraries` out changes nothing, `null` sets all libraries (including libraries added later), a list sets those library ids, and `[]` sets none. A library id that does not exist is `400` in both `POST` and `PATCH`. Admins always see every library; a person's stored `libraries` list is kept while they are an admin and has no effect until admin status is removed. When effective library visibility changes, the person's change-feed `access_gen` rises (section 5) and a sequence value is taken so that their cached `ETag`s expire. Taking library access away stops that person's running or starting transcodes, stream copies (`video.mp4`, `audio.mp4`) and warm-ups of files they can no longer see; a direct play's already-open request may run to its end (7.2).
- A removed person's rows of the start-time log keep their name, and their `user.id` is null (8.7). Their id is never given to another (`03-data-model.md`, section 4).
- A name has 1 to 40 characters, no control characters and no space at either end. Names are compared without case. A name that is taken is `409` with code `conflict`.
- The first person is always an admin, whatever `is_admin` says, so that a server always has one.
- The pairings list says that something is waiting. Approving is done against the code on the device's own screen (3.3), and the list does not give it: a device that nobody has in front of them could otherwise be let in from the list. Until 1 January 2027 it had a `code`, which is the one field this version took away (D112; section 1).

### 8.7 Playback

| Endpoint | Purpose |
|---|---|
| `GET /admin/sessions`, `DELETE /admin/sessions/{session}` | Playbacks in progress: who, on which device, what and how far in, how (`mode`, and for a transcode its target, its encoder and the memory of its ffmpeg child), and how long it took to start. Deleting one stops it. |
| `GET /admin/encoders` | What the server found it can encode, and when it checked, and the rungs of the ladder that failed lately. |
| `POST /admin/encoders/check` | Runs the check again (`05-playback.md`, section 8), clears the rungs that failed, and returns the result. It takes a few seconds, and four minutes at most. `503` with code `busy` while a transcode is running. |
| `GET /admin/stats` | Memory, the database, counts and limits. |
| `GET /admin/log` | The server's last log lines, without the requests that were answered without an error. |
| `GET /admin/playlog` | The playback log, which is also called the start-time log: how long each playback took to start, and what went wrong, newest first. Parameters: `limit` (1 to 1000, default 100), `cursor`. The server keeps its last 1,000 starts (P7), and beside them the last 200 failures (D116). |

`GET /admin/sessions`:

```json
{"sessions": [
  {"session": "c7a1e0f2", "user": {"id": 1, "name": "ada"}, "device": {"name": "Living room TV", "client": "runnel-androidtv/1.0.0"},
   "item": {"id": 4812, "title": "Harbor Lantern · S1 E5"}, "file_id": 9001, "state": "playing", "position_ms": 512000,
   "mode": "transcode", "reported_at": 1795200010000, "started_in_ms": 640,
   "transcode": {"state": "streaming", "v": "hevc", "depth": 10, "encoder": "hevc_vaapi", "memory": 117440512,
                 "warmed": true, "first_byte_ms": 140, "since": 1795199990000, "speed": 0.98, "behind": false},
   "transcode_ended": null}
]}
```

- An episode is named `Series · S1 E5` here and in the start-time log below, a double episode `S1 E4–5`, and an episode without a number (`06-library-and-metadata.md`, section 4.3) by its title: `Series · S1 · Title`.
- A row is a session that reports progress (7.6), a transcode that runs, or a transcode's warm-up that waits for its ticket. A transcode and the reports of its session are one row. A session that has ended is not listed: one whose report said `stopped`, and one that the server closed after 5 minutes without a report (7.6), until its next report opens it again.
- `session` is the client's id. A transcode asked for without one has an id of the server's, `s_` and a number, and a warm-up has its ticket.
- `state`, `position_ms`, `reported_at` and `started_in_ms` come from the session's reports, and are null for a transcode or a warm-up that has none. `started_in_ms` is the report's time from Play to the first frame.
- `transcode` is null for a direct play. Its `state` is `warming`, `held` or `streaming` (`05-playback.md`, section 5), `memory` is the ffmpeg child's resident memory, read every 2 seconds, and `first_byte_ms` is the time from the request to its first byte sent, null until then. `speed` is how many seconds of media its stream moved a second over the last 10 seconds, by the times of the Matroska Clusters it relayed, null until it has streamed that long: about 1 for a player that reads at real time, more while a player fills its buffer, and less while it is paused. `behind` is true for a stream below real time whose client held it back less than a tenth of the time, which is a machine that does not keep up (D76; `05-playback.md`, section 4.4).
- `transcode_ended` is why the session's last transcode ended, and when, once it has ended and until the session's next one starts: `{"reason": "failed", "at": 1795200030000}`. `reason` is `eof` (the file's end), `client` (the client went), `failed` (ffmpeg exited with an error, or was killed by something other than the server), `memory` (ffmpeg went past its memory limit), `stopped` (an admin stopped it), `replaced` (the device's next request took its slot), `evicted` (its client had taken no byte for a minute, and another device's request took its slot, 7.3) or `shutdown` (`05-playback.md`, section 5). It is null while a transcode runs and for a session that had none. Only the row of a session that reports progress keeps it: a transcode without reports leaves the list when it ends.
- Rows come oldest first, so that a page that refreshes keeps them in place.
- `DELETE /admin/sessions/{session}` stops a transcode or a warm-up: its ffmpeg child is killed and the stream ends, at once, also for a client that reads slowly or not at all, whose write in progress is cut off. The client sees its connection reset (7.3). When it answers, the transcode has left the list: its row is gone, or, for a session that reports progress, has `transcode` null, and `transcode_ended` says `stopped` once its request has ended, a moment later. It answers `204`. A player may ask again. A session that only plays a file as it is is `409` with code `conflict`: the player reads the file by itself, and the server cannot stop it. An unknown id is `404`. The id is the client's, so two people may have one; `?user=2`, the `id` of the row's `user`, says whose is meant, and without it a stop for an id that two people's transcodes have is `409` with code `conflict` and stops neither. Any other parameter, and a `user` that is no id, are `400`.

`GET /admin/encoders`:

```json
{"checked_at": 1795000001000, "hw": "vaapi", "encoders": [
  {"v": "hevc", "depth": 10, "how": "hardware", "encoder": "hevc_vaapi", "works": true, "error": null},
  {"v": "hevc", "depth": 8, "how": "hardware", "encoder": "hevc_vaapi", "works": true, "error": null},
  {"v": "h264", "depth": 8, "how": "hardware", "encoder": "h264_vaapi", "works": true, "error": null},
  {"v": "h264", "depth": 8, "how": "software", "encoder": "libx264", "works": true, "error": null},
  {"v": "vp9", "depth": 10, "how": "hardware", "encoder": "vp9_vaapi", "works": false, "error": "No usable encoding profile found."},
  {"v": "vp9", "depth": 8, "how": "hardware", "encoder": "vp9_vaapi", "works": false, "error": "No usable encoding profile found."},
  {"v": "vp9", "depth": 10, "how": "software", "encoder": "libvpx-vp9", "works": true, "error": null},
  {"v": "vp9", "depth": 8, "how": "software", "encoder": "libvpx-vp9", "works": true, "error": null},
  {"v": "av1", "depth": 10, "how": "hardware", "encoder": "av1_vaapi", "works": false, "error": "this ffmpeg has no av1_vaapi"},
  {"v": "av1", "depth": 8, "how": "hardware", "encoder": "av1_vaapi", "works": false, "error": "this ffmpeg has no av1_vaapi"},
  {"v": "av1", "depth": 10, "how": "software", "encoder": "libsvtav1", "works": true, "error": null},
  {"v": "av1", "depth": 8, "how": "software", "encoder": "libsvtav1", "works": true, "error": null}
], "tripped": [
  {"source": {"codec": "av1", "profile": "Main", "depth": 10}, "v": "hevc", "depth": 10, "decode": "hardware", "encoder": "hevc_vaapi",
   "failed_at": 1795200000000, "until": 1795200600000, "error": "ffmpeg wrote no media in 10s, and was killed"}
]}
```

A target that has no row, such as VP8, is one this server does not produce.

- The twelve rows are always there, in this order (D77): HEVC at 10 and at 8 bits and H.264 on the GPU, H.264 in software, then VP9 and AV1, each on the GPU and in software, each at 10 and at 8 bits. A client written for four rows takes the rest as it takes any value it does not know. `error` is null for a row that works, and otherwise says why it does not: ffmpeg's first line of error, `this ffmpeg has no hevc_vaapi`, `no render device at /dev/dri/renderD128`, `RUNNEL_HWACCEL is none`, `the test encode took longer than 3s` (for a row that was not tried, because an encode of its encoder, or of the GPU, took that long), or `ffmpeg is not on PATH` (`05-playback.md`, section 8).
- `hw` is `vaapi` when a hardware row works, and `none` otherwise.
- The first check runs before the server listens, so `checked_at` is always set.
- `tripped` lists the rungs of the ladder that transcodes skip now, the oldest first, and is empty when none are (`05-playback.md`, section 4.3): for which kind of source (its video's codec and profile as ffprobe names them, and its bit depth) and which target (`v`, `depth`), the rung by how it decodes (`hardware` for the first rung, `software` for the second) and its encoder, when it failed, when it is tried again (10 minutes later), and what ffmpeg said or why it was killed. The last rung of a ladder is never listed: it is never remembered.
- `POST /admin/encoders/check` answers as `GET` does, with the new result. A check that runs clears every rung that failed, so `tripped` is empty in its answer. A check that is cut short, as by the request running out of time, keeps the result before it.

`GET /admin/stats`:

```json
{
  "version": "v0.4.0",
  "started_at": 1794700000000,
  "memory": {"rss": 25165824},
  "database": {"size": 10066329, "seq": 1259},
  "counts": {"libraries": 2, "movies": 3120, "series": 241, "episodes": 7480, "videos": 0, "files": 10705, "users": 3},
  "limits": {"slots": 16, "slots_auto": true, "warmups": 1, "child_memory": 1073741824},
  "in_use": {"slots": 3, "warmups": 0, "full": "starting"},
  "nightly_copy": null
}
```

`limits` are set when the server starts (P2) and can only be read here. `slots` is the most transcodes at once: the number set, or with `slots_auto` true 16, of which the machine decides how many run (D76). `in_use` counts the transcode slots taken, warm-ups among them, and the transcodes' warm-ups held. `full` is the `reason` that a transcode asked for now would be refused with (7.3), and null while one would be let in. `memory.rss` is the server's resident memory, read from `/proc` (0 where there is none). `database.size` is the database file without its write-ahead log. `nightly_copy` is null while nothing is wrong. After a nightly copy of the database failed, and until a copy is made, it says when and why, and when the newest copy there is was made: `{"failed_at": 1795150800000, "error": "db: no room for a copy of the database: ...", "newest_at": 1795064400000}`, with `newest_at` null when there is no copy. The server keeps it while it runs (D93).

A row of `GET /admin/playlog`:

```json
{"rows": [
  {"id": 412, "at": 1795200000000, "user": {"id": 1, "name": "ada"}, "device": "Living room TV", "client": "runnel-androidtv/1.0.0",
   "item_id": 4812, "title": "Harbor Lantern · S1 E5", "mode": "transcode", "warmed": true,
   "server_first_byte_ms": 140, "client_loaded_ms": 310, "client_playing_ms": 640,
   "decoder": "mediacodec", "hardware": true, "dropped_frames": 0, "encoder": "hevc_vaapi",
   "outcome": "played", "reason": null, "error": null, "tried": []}
], "next": null}
```

A row is a snapshot: it keeps the person's and the device's names and the title as they were, also after the device signs out or the item goes. Once the person is removed, `user.id` is null. `decoder`, `hardware` and `dropped_frames` are the stop's, where the session's `stopped` report gave them, and the first report's otherwise (7.6). A field the report did not carry is null, and `server_first_byte_ms` and `encoder` are null for a direct playback. Medians are the page's own arithmetic over the rows it has whose `outcome` is `played`.

`outcome` is `played` for a start, which its player's report makes. Every other row is a failure, which the server writes by itself (D116). A list that may grow (1).

| `outcome` | What happened | `reason` | What ffmpeg said |
|---|---|---|---|
| `start_failed` | A stream was asked for, and ffmpeg gave no output. | `encode_failed`, or `unavailable` for a file that ffmpeg was the first to find gone: the code it was answered with. | In `tried`, one entry for each rung of the ladder (`05-playback.md`, section 4.3), or in `error` where ffmpeg could not open the file, which no other rung would mend. |
| `busy` | A transcode was refused with `503 busy`. | The `reason` of the answer (7.3), such as `slots`. | Nothing ran. |
| `fell_back` | A stream came from a lower rung than the first, and its player has not reported its start. | null | In `tried`, the rungs above `encoder`. |
| `died` | ffmpeg failed while its stream was being sent. | `failed` or `memory`, as in `transcode_ended` above. | In `error`. |

- **One row for a playback that fell and then played,** however many streams it took. Its start's row, `played`, has the rungs that failed in `tried`, whichever stream of its session and file they failed for before the report, and also when the player then played the file as it is. A `fell_back` row written before its report came goes as the start's row is written. A stream that falls after the report, as of a seek, makes no row: the server's log has it. `tried` holds only the rungs that failed for this request: one skipped because it failed lately is in `GET /admin/encoders`.
- An entry of `tried` has `decode` and `encoder`, as in `tripped` above, and `error`. `encoder` is `copy` and `decode` left out for a stream with no video encoder (7.9). `error` is why the server killed ffmpeg, if it did, and the last lines ffmpeg wrote, 1,000 bytes of them at most, or how it exited when it wrote nothing. In all of it the file is named without its path, an address is without its query, and what cannot be printed is taken out.
- A failure's `mode` is `transcode`, or `remux` for a stream that copies the video or carries the sound (7.9). Its item is found from the file. Its times are null, so that nothing that reads them takes a failure for a start.
- **A client that asks again and again makes one row.** A failure is logged once in ten minutes for a device, a file, a `mode`, an `outcome` and a `reason`, and at most 200 are logged in ten minutes in all. So a player that retries a `503` every 5 seconds is one row, and no number of failures takes the place of a start. A restart of the server forgets what it logged lately.
- **No answer waits for its row.** The row is written after the answer, which matters while a scan writes to the database. At most 16 failures wait so at once, and one more is not logged; the server's log then says so. A row may therefore appear a moment after its failure.
- A `prepare` that fails or is refused is not logged, nor is a request that a newer one of its device replaced, a client that went before the first output, a `409`, or a stream that ended for any other reason: an admin's stop, a seek, or a stalled stream that gave way.

`GET /admin/log`:

```json
{"lines": ["time=2026-12-28T10:42:07.120Z level=INFO msg=listening addr=[::]:8610 version=v0.4.0 data=/var/lib/runnel schema=17",
  "time=2026-12-28T10:42:31.004Z level=INFO msg=request id=5f0c2a9b1d3e method=GET path=/api/v1/home status=401 ms=1"]}
```

What the server wrote to its log, as it wrote it, at the level in force (`RUNNEL_LOG`), the newest last: the last 500 lines since it started, 128 KiB at most, a line longer than 2 KiB cut. One kind of line is left out: that of a request which was answered without an error, with a status below 400. The web interface's Overview alone makes three requests every 5 seconds, which would fill the 500 lines in 14 minutes and push out the warning someone came to read. Those lines are in the server's own output, as before. The lines kept are in memory only. The server logs no token, no key and no request's query. What can stand in its log and is no admin's business is taken out of these lines: the first run's setup code, and a pairing code in the path of its lookup (3.3). So is anything that looks like a token or a key, should one reach a line. Paths of files are in them: that is why they are for admins.

`GET /healthz`, outside `/api/v1`, answers `200` with no authentication, with `ok` as plain text. It reads nothing: it says that the server is up and answering, for a supervisor or a container's health check. A check that passes is logged at debug level only (`02-architecture.md`, section 9).

### 8.8 A newer release

From stage 5 (D47). `GET /admin/update`:

```json
{"check": true, "current": "v0.5.0", "newest": "v0.6.0", "newer": true,
 "url": "https://github.com/gureetk/runnel/releases/tag/v0.6.0", "checked_at": 1795200000000, "error": null,
 "install": "service"}
```

- The server asks GitHub for the list of releases five minutes after it starts, then once a day, and an hour after a failed check. The request sends nothing about the server or its library, not even its version (`02-architecture.md`, section 12.1).
- `current` is the server's version, as `GET /server` gives it. `newest` is the newest release that counts, by Semantic Versioning's order, and `url` its page on GitHub; both are null before the first good check, and when the list holds none that counts.
- `check` is false when the environment sets `RUNNEL_UPDATE_CHECK=off` (`02-architecture.md`, section 6). Then nothing is asked, and `newest`, `newer`, `url`, `checked_at` and `error` are null.
- On a pre-release, and on a build from source, `newest` counts pre-releases too. On a release, it counts releases only. Drafts never count.
- `newer` is true when `newest` comes after `current`. It is null for a build that is not a release, such as one built from source, whose version cannot be ordered against the releases, and before the first good check.
- `checked_at` is when the last good check was made. `error` is the message of the last check, when it failed, and null once one succeeds. The last good answer is kept beside it, in memory: after a restart, everything is null until the first check.
- `install` says how the server was installed, so that a client says how to update it: `service`, the systemd service of `deploy/install.sh`, updated by running the script again (D46), with `--pre` on a pre-release, since the script takes full releases unless it is given that (D66; `02-architecture.md`, section 11.1); or `container`, Runnel's image, updated by starting the container again from the newer image (D57). It is `RUNNEL_INSTALL` (`02-architecture.md`, section 6), which the image sets, and it is given whether the check is on or off. The server never replaces its own binary.
- It is not in `GET /server` (3.1), which needs no sign-in: how far behind a server is, is for its admins.

### 8.9 A copy of the database

From D65. The server copies its whole database file into `backup/` in its data directory before every migration and each night (`03-data-model.md`, section 7). `POST /admin/backup` makes a copy at once, for an admin who is about to do something that is hard to undo, and `runnel backup` calls it (`02-architecture.md`, section 6). The body is empty.

```json
{"path": "/var/lib/runnel/backup/runnel-schema9-20261204-101500-requested.db", "size": 4194304, "schema": 9}
```

- `path` is where the copy is, on the server's disk, and `size` its size in bytes. `schema` is the schema version it holds: a release that knows it opens the copy, put in place of `runnel.db` with the server stopped and the `-wal` and `-shm` files removed.
- The copy is the whole database, written before the answer, as it was when the copy began. Reads and writes go on meanwhile. It is readable by the server's own user only. The newest three copies asked for are kept, and the ones made before a migration and each night are kept apart from them.
- Without room for the copy and as much again in the data directory it answers `507` with `no_room` (section 9), and makes nothing.

## 9. Status and error codes

| HTTP | `code` | When |
|---|---|---|
| 400 | `bad_request` | A parameter is missing or malformed. |
| 400 | `weak_password` | A password under ten characters. |
| 400 | `client_too_old` | `X-Runnel-Client` names an official client below `api.min_client` (1). The body says the version it needs. |
| 400 | `bad_key` | TMDB or Jellyfin refused the key it was given. |
| 401 | `unauthorized` | No token, or one that is unknown or revoked. In an address: a `t` that is not a media token, as a device's token is not, or a media token that has ended or whose device is signed out (1, 3.5). |
| 401 | `wrong_login` | Name or password is wrong. |
| 403 | `forbidden` | The user may not do this. |
| 403 | `playback_only` | The person may do this, and the token may not: it is a `playback` token, and the call takes a `full` one (3.2). Signing in with a password gives one. |
| 403 | `wrong_code` | The setup code is wrong. |
| 404 | `not_found` | No such item, file, image, person or pairing code. |
| 404 | `no_route` | A call this document describes, and that this server has not built yet, such as `GET /files/{id}/sidecar.mkv` before stage 10 (1). |
| 404 | `not_ready` | The sidecar of this file is not built yet (7.4), on a server that has the call. |
| 409 | `unsupported` | The server cannot encode what was asked, or cannot map the colours of a Dolby Vision video (7.3, `reason`), or a subtitle track of pictures was asked for as text (7.9). |
| 500 | `encode_failed` | ffmpeg stopped before its first output, on every way the server has to encode the file (7.3). |
| 500 | `extract_failed` | ffmpeg could not copy a file's attachments or subtitle tracks out of it (7.9). The message is what it said, the file named without its path. |
| 409 | `setup_done` | The first person already exists. |
| 409 | `locked` | The setting is fixed by the server's environment. |
| 409 | `no_key` | No metadata key is set, so nothing can be fetched. |
| 409 | `last_admin` | The change would leave the server without an admin. |
| 409 | `conflict` | It is already running, as a second import while one runs, or it exists already, as a name that is taken, or it answers something that is no longer so, as an `allow_removes` for changes that are not held now (8.2), or a folder's titles cannot follow their files, because changes are held where the files are now or they are not read as the same titles there (8.2), or an `Idempotency-Key` that was used for another request (7.7). |
| 410 | `expired` | A pairing code that ran out or was spent. |
| 413 | `too_large` | A request's body is larger than its call takes (1). |
| 429 | `too_many` | Too many wrong sign-ins, setup codes or code lookups, too many pairings started, or a transcode's warm-up asked for within 3 seconds of the token's last (7.5). |
| 502 | `upstream` | TMDB or Jellyfin could not be reached, or answered with something unexpected. |
| 503 | `unavailable` | The file is missing or its disk is away, or the folders asked for did not open in time, or could not be looked at because too many others do not answer (8.2). |
| 503 | `busy` | No transcode can be let in now, because every slot is in use or the machine is full, with why and who holds each slot (7.3), or the encoders' check is asked for while a transcode runs, or a person's photo cannot be fetched now (6), or a file's fonts or subtitle tracks waited 15 seconds to be extracted (7.9), or the files moved out of a folder that is removed are still being read, or its titles could not follow them in time (8.2). |
| 507 | `no_room` | The data directory has no room for the copy of the database that was asked for (8.9). |
| 500 | `internal` | A bug. The message carries an id that is also in the server's log. |

## 10. Worked examples

**Setting up a new server.** A browser opens the server's address. `GET /server` says `"setup_done": false`, so the web interface shows the first run. `POST /setup` with the code from the server's log makes the first person and signs the browser in. Then `GET /admin/fs` and `POST /admin/libraries` add a library, `PATCH /admin/settings` stores the metadata key, `GET /admin/encoders` shows what can be encoded, and `GET /admin/libraries` shows the first scan's progress.

**First start on a TV.** `GET /server` → `POST /auth/pair/start` → show the code → poll → token. Then `GET /changes?since=0` until `upto` equals `latest`, and draw Home from the local copy. `GET /home` gives Home's rows without waiting for the copy.

**After the server was restarted.** The TV holds a copy at sequence 1259 of epoch `9f2c41d07b3a6e55`. The server is updated overnight: it stops cleanly at 1259 and starts in epoch `c07d19e4a2b85f31`, which carries on from the TV's. The TV opens and calls `GET /changes?since=1259&epoch=9f2c41d07b3a6e55`. The answer is an ordinary page, `"reset": false`, with what changed since and `"epoch": "c07d19e4a2b85f31"`. The TV applies it and keeps that epoch with its copy.

**After a copy of the database was put back.** The TV holds a copy at sequence 1259 of epoch `9f2c41d07b3a6e55`. An admin stops the server, puts last night's copy of the database in place, and starts it: the sequence is at 1100 again, and by the evening at 1300, with other changes. The server's epoch is `41d07b3a6e559f2c`, and it carries on from none, since last night's copy was made while the server ran. The TV opens and calls `GET /changes?since=1259&epoch=9f2c41d07b3a6e55`. The answer is `"reset": true` with the server's epoch. The TV drops its copy, and what it had still to send, and calls `GET /changes?since=0`. Without the epoch it would have been sent the changes from 1260 to 1300 and kept the rest of a library that the server no longer has.

**Letting a TV in from a phone.** The TV calls `pair/start`, shows the code and polls. On the phone, `GET /auth/pair/K7Q2M9` returns the TV's name and client. The person compares the code with the TV's screen and presses Approve: `POST /auth/pair/approve`. The TV's next poll returns its token, a `playback` one: it browses and plays, and reaches nothing of administration.

**Opening a film's page.** With a local copy, the title, artwork, overview, genres, rating and progress draw from the card at once. `GET /items/5031` adds the files, the credits and the collection, and the client keeps them. With the server away the page shows what it has: the card, and the rest if the page was opened before.

**Playing an episode the TV can decode.** Focus rests on the episode's card: its `play` names file 9901, AV1 at 10 bits, which the TV decodes, so it sends `POST /files/9901/prepare` with `mode: direct` without fetching the detail. Play is pressed: the player opens `/files/9901/raw` with a keyframe seek to the saved position and the tracks from `prefs`, and sends the token in its header. A player that cannot send one opens `/files/9901/raw?t=…` with a media token from `POST /auth/media-token`. Progress is reported every 10 seconds. At the end: `stopped`, then the client asks `/changes` and moves to `next`.

**Playing an episode the TV cannot decode.** The episode's page opens: the app has no fonts kept for file 9901 with its `fingerprint`, so it fetches `/files/9901/attachments/4?fp=…` and keeps it. Focus rests: `prepare` with `mode: transcode` returns a ticket. Play is pressed: the player opens `/files/9901/transcode.mkv?v=hevc&depth=10&start_ms=512000&fonts=false&ticket=…`, with its header, or with `&t=…` and a media token, and with the kept fonts given to it. Had the fonts not arrived, the request would say `fonts=true`, without the ticket, and the fonts would come in the stream. If `sidecar.ready` was true, the request says `audio=none&subs=none&fonts=false` and the player adds `/files/9901/sidecar.mkv` as its audio and subtitle source.

**Switching audio during a transcode.** With the sidecar: the player selects another track. Nothing is asked of the server. Without it: the player stops, and opens the transcode URL again with `start_ms` at the current position, `seek=exact`, and the new track chosen when the stream loads. Either way it then sends `PUT /items/377/prefs`, with the title and the channels of the track it switched to.

**Seeking during a transcode.** Inside what the player has buffered: the player seeks by itself. Outside it: a new transcode request with the new `start_ms`.

**Marking a season as played, then Undo.** `PUT /items/378/played?return=previous`, with an `Idempotency-Key`, returns what each episode's state was and the `seq` of the mark, 1310. The client shows Undo. Meanwhile the person's phone reports progress on one of the episodes. If Undo is pressed: `PUT /items/state` with that list and `"if_seq": 1310`. The server puts the others back, leaves the episode that the phone wrote, and answers `{"skipped": [4812]}`.

**Playing an episode in a browser.** The page checks `av01.0.08M.10` and `opus` with the browser. Both are fine, so it asks for `/files/9901/video.mp4?v=copy&start_ms=512000` and `/files/9901/audio.mp4?track=1&start_ms=512000`, appends both, and plays from where the video's buffer starts. It asks for `/files/9901/subs/3.ass?fp=…` and the font in `attachments`, and draws the subtitles on a canvas. When the person picks the English track, it replaces the audio request with `track=2` at the current position. In a browser that cannot decode AV1, the first request says `v=h264` instead.
