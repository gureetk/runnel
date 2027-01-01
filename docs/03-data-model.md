# Data model

One SQLite file holds everything the server knows. This document is the schema, the rules that keep it consistent, and the queries the API is built on. The schema below has been loaded through the Go driver the server will use, and every query in this document has been run against it with sample rows.

**Revised, 20 November 2026,** for what the client designs asked of the server (`11-design-review.md`, section 6; D33 to D36): My list (`user_list`), collections (an item type, and `items.collection_id`), cast and crew (`people`, `credits`), settings and the setup code (keys in `meta`), the last scan's result (`roots`), progress of background work (`tasks.library_id`), and `tokens.last_used_at` in place of `last_seen_at`. For browsers (D39), `streams.level`. The schema and the queries were run again after the change.

## 1. Conventions

- **Identifiers** are SQLite integer primary keys. They are stable for the life of one database and are what the API exposes.
- **Times** are Unix milliseconds in `INTEGER` columns. Durations and positions are milliseconds. Dates without a time (`release_date`) are `YYYY-MM-DD` text.
- **Booleans** are `INTEGER` 0 or 1.
- **Paths** are stored as a root plus a path relative to it, with `/` separators. A library's folder that is at another path, as on another mount, is one `UPDATE roots`: `move_roots` of `PATCH /admin/libraries/{id}` writes it, and nothing else (`04-api.md`, section 8.2).
- **Files and items are separate.** A file is something on disk. An item is something a person browses: a movie, a series, a season, an episode, or a collection of films. A file is playable as soon as it is probed, before any item metadata exists.
- **Nothing is deleted because a disk is away.** Files get `missing_since`. Rows go only after the grace period in section 4.

## 2. Connections and pragmas

- One connection writes. It is used by one goroutine at a time and every write transaction starts with `BEGIN IMMEDIATE`.
- Up to four connections read. WAL mode lets them read while the writer writes.
- Per connection: `journal_mode=WAL`, `synchronous=NORMAL`, `foreign_keys=ON`, `busy_timeout=5000`, `cache_size=-1000` (1 MB). In the prototypes the cache size moved memory under load from 35.7 MB (4 MB caches) to 23.7 MB (1 MB caches).
- The driver must be built with FTS5. With `mattn/go-sqlite3` that is the `sqlite_fts5` build tag.
- SQLite 3.43 or newer is needed, for `contentless_delete` on the search table. `mattn/go-sqlite3` v1.14.53 bundles 3.54, and this schema was loaded through it with the `sqlite_fts5` tag: substring search and deleting from the search table both worked.

## 3. Schema

Migration `0001_init.sql`:

```sql
CREATE TABLE meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
) WITHOUT ROWID;
INSERT INTO meta (key, value) VALUES
  ('schema_version', '1'),
  ('seq', '0'),              -- the change sequence, see section 5
  ('tombstone_floor', '0');  -- changes at or below this may have lost their delete markers
-- Other keys are written when they first have a value: instance_id, setup_code, server_name,
-- tmdb_key, tmdb_key_ok, tmdb_key_checked_at. See section 4, Settings and sign-in.

CREATE TABLE libraries (
  id          INTEGER PRIMARY KEY,
  name        TEXT NOT NULL UNIQUE,
  kind        TEXT NOT NULL CHECK (kind IN ('movies','shows')),
  profile     TEXT NOT NULL DEFAULT 'default' CHECK (profile IN ('default','anime')),
  created_at  INTEGER NOT NULL,
  updated_seq INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE roots (
  id           INTEGER PRIMARY KEY,
  library_id   INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
  path         TEXT NOT NULL UNIQUE,       -- absolute, no trailing slash
  available    INTEGER NOT NULL DEFAULT 1, -- 0 while the mount is away
  last_scan_at INTEGER,                    -- the last scan of any kind: asked for, nightly, or after a change on disk
  last_scan_ms INTEGER,
  last_scan_added   INTEGER,               -- files
  last_scan_changed INTEGER,
  last_scan_removed INTEGER,
  last_scan_error   TEXT
);

CREATE TABLE files (
  id                INTEGER PRIMARY KEY,
  root_id           INTEGER NOT NULL REFERENCES roots(id) ON DELETE CASCADE,
  rel_path          TEXT NOT NULL,
  kind              TEXT NOT NULL DEFAULT 'video' CHECK (kind IN ('video','extra')),
  size              INTEGER NOT NULL,
  mtime_ns          INTEGER NOT NULL,
  fingerprint       TEXT,                        -- size plus a hash of the first and last 64 KiB
  container         TEXT,
  duration_ms       INTEGER,
  bit_rate          INTEGER,
  attachments_bytes INTEGER NOT NULL DEFAULT 0,  -- sizes the warm-up buffer
  probe_version     INTEGER NOT NULL DEFAULT 0,  -- 0 = not probed yet
  probe_error       TEXT,
  probed_at         INTEGER,
  first_seen_at     INTEGER NOT NULL,
  missing_since     INTEGER,
  UNIQUE (root_id, rel_path)
);
CREATE INDEX files_fingerprint ON files(fingerprint);

CREATE TABLE streams (
  file_id     INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
  idx         INTEGER NOT NULL,                  -- ffprobe's stream index
  kind        TEXT NOT NULL CHECK (kind IN ('video','audio','subtitle','attachment')),
  codec       TEXT,
  profile     TEXT,
  lang        TEXT,                              -- as the file tags it
  title       TEXT,
  is_default  INTEGER NOT NULL DEFAULT 0,
  is_forced   INTEGER NOT NULL DEFAULT 0,
  is_hearing_impaired INTEGER NOT NULL DEFAULT 0,
  width       INTEGER,                           -- video
  height      INTEGER,
  pix_fmt     TEXT,
  bit_depth   INTEGER,
  level       INTEGER,                           -- as ffprobe gives it; with profile and depth it makes the name a browser asks by
  fps_num     INTEGER,
  fps_den     INTEGER,
  hdr         TEXT,                              -- 'hdr10','hdr10plus','hlg','dv' or NULL
  channels    INTEGER,                           -- audio
  channel_layout TEXT,
  sample_rate INTEGER,
  bit_rate    INTEGER,
  filename    TEXT,                              -- attachment
  mime        TEXT,
  size        INTEGER,
  PRIMARY KEY (file_id, idx)
) WITHOUT ROWID;

CREATE TABLE chapters (
  file_id  INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
  idx      INTEGER NOT NULL,
  start_ms INTEGER NOT NULL,
  end_ms   INTEGER,
  title    TEXT,
  PRIMARY KEY (file_id, idx)
) WITHOUT ROWID;

-- Subtitle and audio files that sit next to a video.
CREATE TABLE external_tracks (
  id         INTEGER PRIMARY KEY,
  file_id    INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
  rel_path   TEXT NOT NULL,
  kind       TEXT NOT NULL CHECK (kind IN ('subtitle','audio')),
  codec      TEXT,
  lang       TEXT,
  title      TEXT,
  is_default INTEGER NOT NULL DEFAULT 0,
  is_forced  INTEGER NOT NULL DEFAULT 0,
  is_hearing_impaired INTEGER NOT NULL DEFAULT 0,
  size       INTEGER NOT NULL,
  mtime_ns   INTEGER NOT NULL
);
CREATE INDEX external_tracks_file ON external_tracks(file_id);

CREATE TABLE items (
  id               INTEGER PRIMARY KEY,
  library_id       INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
  type             TEXT NOT NULL CHECK (type IN ('movie','series','season','episode','collection')),
  parent_id        INTEGER REFERENCES items(id) ON DELETE CASCADE,  -- season -> series, episode -> season
  series_id        INTEGER REFERENCES items(id) ON DELETE CASCADE,  -- seasons and episodes
  season_number    INTEGER,
  episode_number   INTEGER,
  episode_number_end INTEGER,                    -- a file that holds several episodes
  absolute_number  INTEGER,
  numbering        TEXT CHECK (numbering IN ('seasons','absolute')), -- series only
  root_id          INTEGER REFERENCES roots(id) ON DELETE CASCADE,   -- movies and series
  collection_id    INTEGER REFERENCES items(id) ON DELETE SET NULL,  -- movies: the collection shown for it
  path_key         TEXT,                         -- the folder (or lone file) the item was built from
  title            TEXT NOT NULL,
  sort_title       TEXT NOT NULL,
  original_title   TEXT,
  overview         TEXT,
  release_date     TEXT,
  year             INTEGER,
  runtime_ms       INTEGER,
  rating           REAL,
  content_rating   TEXT,
  match_state      TEXT NOT NULL DEFAULT 'unmatched'
                   CHECK (match_state IN ('unmatched','matched','manual','review','ignored')),
  match_confidence REAL,
  match_note       TEXT,                         -- JSON from the matcher: why the item is on the review list
  added_at         INTEGER NOT NULL,
  refreshed_at     INTEGER,
  updated_seq      INTEGER NOT NULL
);
CREATE UNIQUE INDEX items_path   ON items(root_id, path_key) WHERE path_key IS NOT NULL;
CREATE INDEX items_list   ON items(library_id, type, sort_title, id);
CREATE INDEX items_added  ON items(library_id, type, added_at DESC);
CREATE INDEX items_parent ON items(parent_id, season_number, episode_number);
CREATE INDEX items_series ON items(series_id, type, season_number, episode_number);
CREATE INDEX items_seq    ON items(updated_seq);
CREATE INDEX items_collection ON items(collection_id) WHERE collection_id IS NOT NULL;

CREATE TABLE item_genres (
  item_id INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
  genre   TEXT NOT NULL,
  PRIMARY KEY (item_id, genre)
) WITHOUT ROWID;
CREATE INDEX item_genres_genre ON item_genres(genre, item_id);

-- Which files play an item: versions of a film, parts of a split film, the file of an episode.
CREATE TABLE item_files (
  item_id INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
  file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
  label   TEXT,                        -- version label, such as '1080p'
  part    INTEGER NOT NULL DEFAULT 0,  -- 0 = the whole item, 1..n = parts in order
  PRIMARY KEY (item_id, file_id)
) WITHOUT ROWID;
CREATE INDEX item_files_file ON item_files(file_id);

CREATE TABLE external_ids (
  item_id  INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
  provider TEXT NOT NULL,              -- 'tmdb','imdb','tvdb','anidb','anilist','mal','tmdb_collection'
  value    TEXT NOT NULL,
  PRIMARY KEY (item_id, provider)
) WITHOUT ROWID;
CREATE INDEX external_ids_lookup ON external_ids(provider, value);

-- Cast and crew. A person is shared by every item that credits them.
CREATE TABLE people (
  id               INTEGER PRIMARY KEY,
  provider         TEXT NOT NULL,      -- 'tmdb'
  provider_id      TEXT NOT NULL,
  name             TEXT NOT NULL,
  department       TEXT,               -- what they are known for, such as 'Acting'
  image_key        TEXT,               -- 32 hex characters, as in images.key; NULL = the provider has no photo
  image_ref        TEXT,               -- the provider's path for the photo
  image_color      TEXT,               -- '#rrggbb', known once the photo has been fetched
  image_fetched_at INTEGER,            -- NULL = not fetched yet: photos are fetched when first asked for
  image_tried_at   INTEGER,            -- the last try that failed
  UNIQUE (provider, provider_id)
);
CREATE UNIQUE INDEX people_image ON people(image_key) WHERE image_key IS NOT NULL;

CREATE TABLE credits (
  item_id    INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,   -- a film or a series
  ord        INTEGER NOT NULL,         -- the order shown: cast in billing order, then directing, then writing
  person_id  INTEGER NOT NULL REFERENCES people(id) ON DELETE CASCADE,
  kind       TEXT NOT NULL CHECK (kind IN ('cast','crew')),
  role       TEXT,                     -- the character, or the job
  department TEXT,                     -- crew: 'Directing','Writing'
  episodes   INTEGER,                  -- series: how many episodes the person is in
  PRIMARY KEY (item_id, ord)
) WITHOUT ROWID;
CREATE INDEX credits_person ON credits(person_id, item_id);

CREATE TABLE images (
  id         INTEGER PRIMARY KEY,
  item_id    INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
  kind       TEXT NOT NULL CHECK (kind IN ('poster','backdrop','thumb','logo','banner')),
  key        TEXT NOT NULL,            -- 32 hex characters; names the files on disk and the URL
  widths     TEXT NOT NULL,            -- JSON array of the widths stored, such as [342,500]
  aspect     REAL,                     -- width divided by height
  color      TEXT,                     -- '#rrggbb', shown until the image arrives
  source     TEXT NOT NULL,            -- 'local','tmdb',...
  source_ref TEXT,
  rank       INTEGER NOT NULL DEFAULT 0,  -- 0 is the one shown
  UNIQUE (item_id, kind, key)
);
CREATE INDEX images_item ON images(item_id, kind, rank);

-- Manual matches. Keyed by folder, so they survive a rescan that rebuilds the item.
-- provider 'none' with an empty value: left unmatched on purpose.
CREATE TABLE overrides (
  root_id        INTEGER NOT NULL REFERENCES roots(id) ON DELETE CASCADE,
  path_key       TEXT NOT NULL,
  provider       TEXT NOT NULL,
  value          TEXT NOT NULL,
  season_offset  INTEGER NOT NULL DEFAULT 0,
  episode_offset INTEGER NOT NULL DEFAULT 0,
  numbering      TEXT,
  created_at     INTEGER NOT NULL,
  PRIMARY KEY (root_id, path_key)
) WITHOUT ROWID;

-- Raw provider responses, so that re-parsing never re-fetches.
CREATE TABLE provider_cache (
  provider   TEXT NOT NULL,
  key        TEXT NOT NULL,            -- normalised request path and query
  fetched_at INTEGER NOT NULL,
  status     INTEGER NOT NULL,
  body       BLOB,                     -- gzip
  PRIMARY KEY (provider, key)
) WITHOUT ROWID;

CREATE TABLE users (
  id         INTEGER PRIMARY KEY,
  name       TEXT NOT NULL UNIQUE COLLATE NOCASE,
  pw_hash    BLOB,                     -- NULL = this user signs in by pairing only
  pw_salt    BLOB,
  pw_iter    INTEGER,
  is_admin   INTEGER NOT NULL DEFAULT 0,
  audio_lang TEXT,                     -- defaults for series without their own choice
  sub_lang   TEXT,
  sub_mode   TEXT NOT NULL DEFAULT 'auto' CHECK (sub_mode IN ('off','forced','auto','on')),
  created_at INTEGER NOT NULL
);

CREATE TABLE tokens (
  id           INTEGER PRIMARY KEY,
  hash         BLOB NOT NULL UNIQUE,   -- SHA-256 of the token; the token itself is never stored
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  device_id    TEXT NOT NULL,
  device_name  TEXT,
  client       TEXT,                   -- such as 'runnel-androidtv/1.0.0'
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER,                -- written at most every ten minutes
  revoked_at   INTEGER
);
CREATE INDEX tokens_user ON tokens(user_id);

CREATE TABLE pairings (
  code             TEXT PRIMARY KEY,   -- shown on the device that wants in
  secret_hash      BLOB NOT NULL,      -- the secret stays with that device
  device_id        TEXT NOT NULL,
  device_name      TEXT,
  client           TEXT,
  created_at       INTEGER NOT NULL,
  expires_at       INTEGER NOT NULL,
  approved_user_id INTEGER REFERENCES users(id) ON DELETE CASCADE,
  claimed_at       INTEGER
) WITHOUT ROWID;

CREATE TABLE user_state (
  user_id        INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  item_id        INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
  position_ms    INTEGER NOT NULL DEFAULT 0,
  played         INTEGER NOT NULL DEFAULT 0,
  play_count     INTEGER NOT NULL DEFAULT 0,
  last_played_at INTEGER,
  file_id        INTEGER REFERENCES files(id) ON DELETE SET NULL,  -- the version the position belongs to
  updated_seq    INTEGER NOT NULL,
  PRIMARY KEY (user_id, item_id)
) WITHOUT ROWID;
CREATE INDEX user_state_recent ON user_state(user_id, last_played_at DESC);
CREATE INDEX user_state_seq    ON user_state(user_id, updated_seq);

-- My list: films and series a person has put aside to watch.
CREATE TABLE user_list (
  user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  item_id     INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
  listed_at   INTEGER,                 -- NULL = taken off the list; the row stays so that /changes can say so
  updated_seq INTEGER NOT NULL,
  PRIMARY KEY (user_id, item_id)
) WITHOUT ROWID;
CREATE INDEX user_list_recent ON user_list(user_id, listed_at DESC) WHERE listed_at IS NOT NULL;
CREATE INDEX user_list_seq    ON user_list(user_id, updated_seq);

CREATE TABLE series_prefs (
  user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  series_id   INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
  audio_lang  TEXT,
  sub_lang    TEXT,
  sub_mode    TEXT,                    -- NULL in all three = reset: the series follows the user's defaults
  updated_seq INTEGER NOT NULL,
  PRIMARY KEY (user_id, series_id)
) WITHOUT ROWID;

-- Deleted items, so a client that was away learns what to drop. One transaction can delete
-- several items, all at its one sequence value, so the key is the pair.
CREATE TABLE tombstones (
  seq     INTEGER NOT NULL,
  item_id INTEGER NOT NULL,
  at      INTEGER NOT NULL,
  PRIMARY KEY (seq, item_id)
) WITHOUT ROWID;

-- Background work that must survive a restart.
CREATE TABLE tasks (
  id         INTEGER PRIMARY KEY,
  kind       TEXT NOT NULL,            -- 'probe','match','fetch','image','sidecar','extract','import'
  key        TEXT NOT NULL,            -- what it is about, such as 'file:123'
  library_id INTEGER REFERENCES libraries(id) ON DELETE CASCADE,  -- whose work it is, for progress
  payload    TEXT,                     -- JSON
  state      TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','running','done','failed')),
  attempts   INTEGER NOT NULL DEFAULT 0,
  run_after  INTEGER NOT NULL DEFAULT 0,
  error      TEXT,
  created_at INTEGER NOT NULL,
  UNIQUE (kind, key)
);
CREATE INDEX tasks_queue ON tasks(state, run_after, id);
CREATE INDEX tasks_progress ON tasks(kind, library_id, state);

-- One row per playback start: the evidence for the speed goals.
CREATE TABLE play_log (
  id                   INTEGER PRIMARY KEY,
  at                   INTEGER NOT NULL,
  user_id              INTEGER,
  item_id              INTEGER,
  file_id              INTEGER,
  mode                 TEXT NOT NULL,   -- 'direct','transcode','sidecar'
  warmed               INTEGER NOT NULL DEFAULT 0,
  server_first_byte_ms INTEGER,         -- transcodes: request to first byte sent
  client_loaded_ms     INTEGER,         -- Play pressed to the player's file-loaded event
  client_playing_ms    INTEGER,         -- Play pressed to the first frame
  detail               TEXT             -- JSON, a snapshot: device, client, title, decoder, encoder, speed, dropped frames
);

-- Full-text search over titles. Trigram tokens make it a substring search.
CREATE VIRTUAL TABLE items_fts USING fts5(
  title, original_title, aliases,
  content='', contentless_delete=1, tokenize='trigram'
);
```

Migration `0002_images_key.sql`, because `GET /img` finds an image by its key, and without an index that read every row of `images`. With 40,000 rows, a request for the key in the last row took a median of 5.5 ms, against 0.5 ms for the first; with the index, 0.5 ms for either (measured in a development sandbox, 22 November 2026). The migration rebuilds no table:

```sql
CREATE INDEX images_key ON images(key);
```

Migration `0003_kinds.sql`, for the two kinds of library of D49, `mixed` and `videos`, and the item type of a home video, `video`. Both lists are CHECK constraints, which SQLite cannot change in place, so the migration makes `libraries` and `items` again by the procedure of section 7. Every column, row and id is copied as it was, and the indexes of `items` are made again:

```sql
CREATE TABLE new_libraries (
  id          INTEGER PRIMARY KEY,
  name        TEXT NOT NULL UNIQUE,
  kind        TEXT NOT NULL CHECK (kind IN ('movies','shows','mixed','videos')),
  profile     TEXT NOT NULL DEFAULT 'default' CHECK (profile IN ('default','anime')),
  created_at  INTEGER NOT NULL,
  updated_seq INTEGER NOT NULL DEFAULT 0
);
INSERT INTO new_libraries (id, name, kind, profile, created_at, updated_seq)
  SELECT id, name, kind, profile, created_at, updated_seq FROM libraries;
DROP TABLE libraries;
ALTER TABLE new_libraries RENAME TO libraries;

CREATE TABLE new_items (
  id               INTEGER PRIMARY KEY,
  library_id       INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
  type             TEXT NOT NULL CHECK (type IN ('movie','series','season','episode','collection','video')),
  parent_id        INTEGER REFERENCES items(id) ON DELETE CASCADE,  -- season -> series, episode -> season
  series_id        INTEGER REFERENCES items(id) ON DELETE CASCADE,  -- seasons and episodes
  season_number    INTEGER,
  episode_number   INTEGER,
  episode_number_end INTEGER,                    -- a file that holds several episodes
  absolute_number  INTEGER,
  numbering        TEXT CHECK (numbering IN ('seasons','absolute')), -- series only
  root_id          INTEGER REFERENCES roots(id) ON DELETE CASCADE,   -- movies and series
  collection_id    INTEGER REFERENCES items(id) ON DELETE SET NULL,  -- movies: the collection shown for it
  path_key         TEXT,                         -- the folder (or lone file) the item was built from
  title            TEXT NOT NULL,
  sort_title       TEXT NOT NULL,
  original_title   TEXT,
  overview         TEXT,
  release_date     TEXT,
  year             INTEGER,
  runtime_ms       INTEGER,
  rating           REAL,
  content_rating   TEXT,
  match_state      TEXT NOT NULL DEFAULT 'unmatched'
                   CHECK (match_state IN ('unmatched','matched','manual','review','ignored')),
  match_confidence REAL,
  match_note       TEXT,                         -- JSON from the matcher: why the item is on the review list
  added_at         INTEGER NOT NULL,
  refreshed_at     INTEGER,
  updated_seq      INTEGER NOT NULL
);
INSERT INTO new_items (id, library_id, type, parent_id, series_id, season_number, episode_number, episode_number_end, absolute_number, numbering, root_id, collection_id, path_key, title, sort_title, original_title, overview, release_date, year, runtime_ms, rating, content_rating, match_state, match_confidence, match_note, added_at, refreshed_at, updated_seq)
  SELECT id, library_id, type, parent_id, series_id, season_number, episode_number, episode_number_end, absolute_number, numbering, root_id, collection_id, path_key, title, sort_title, original_title, overview, release_date, year, runtime_ms, rating, content_rating, match_state, match_confidence, match_note, added_at, refreshed_at, updated_seq FROM items;
DROP TABLE items;
ALTER TABLE new_items RENAME TO items;
CREATE UNIQUE INDEX items_path   ON items(root_id, path_key) WHERE path_key IS NOT NULL;
CREATE INDEX items_list   ON items(library_id, type, sort_title, id);
CREATE INDEX items_added  ON items(library_id, type, added_at DESC);
CREATE INDEX items_parent ON items(parent_id, season_number, episode_number);
CREATE INDEX items_series ON items(series_id, type, season_number, episode_number);
CREATE INDEX items_seq    ON items(updated_seq);
CREATE INDEX items_collection ON items(collection_id) WHERE collection_id IS NOT NULL;
```

Migration `0004_episode_order.sql`, for D51's episodes without a number. Such an episode has no `episode_number`; `episode_order` places it in its season: a name that gives a decimal, such as `08.5`, stores the decimal and comes after episode 8; any other is NULL and comes after the season's numbered episodes, by title (section 4). A column without a constraint is added in place, so the migration rebuilds nothing:

```sql
ALTER TABLE items ADD COLUMN episode_order REAL;  -- episodes without a number: a decimal's value, such as 8.5; NULL otherwise
```

Migration `0005_airing.sql`, for whether a series still airs, which its provider's details say, so that it is fetched again weekly, and everything else every 30 days (`06-library-and-metadata.md`, section 6.3). A column without a constraint is added in place, so the migration rebuilds nothing:

```sql
ALTER TABLE items ADD COLUMN airing INTEGER;  -- series: 1 while the provider says it still airs; NULL otherwise
```

Migration `0006_season_counts.sql`, for how many episodes each of a series' seasons holds at the provider, which its details say, so that a series numbered in one running count is mapped to the provider's seasons by counting (`06-library-and-metadata.md`, section 6.5). A column without a constraint is added in place, so the migration rebuilds nothing:

```sql
ALTER TABLE items ADD COLUMN season_counts TEXT;  -- series: JSON [[season, episodes], ...] for seasons 1 and up, in order; NULL until fetched
```

Migration `0007_anime.sql`, for the two files of the anime profile, which the server downloads only after an admin agrees (D54; `06-library-and-metadata.md`, sections 6.4 and 6.5): anime-offline-database's titles and synonyms of the titles AniDB has, and Anime-Lists' mapping from AniDB to TMDB. A file's rows are written under a new generation, which replaces the old one only once the whole file is read (section 4). New tables only, so the migration rebuilds nothing:

```sql
CREATE TABLE IF NOT EXISTS anime_sources (
  name       TEXT PRIMARY KEY,        -- the file's name, such as 'anime-list-master.xml'
  version    TEXT,                    -- what says the file is unchanged: a release's tag, or an ETag
  generation INTEGER NOT NULL DEFAULT 0,  -- the rows of this file that are read
  entries    INTEGER NOT NULL DEFAULT 0,  -- how many it holds
  fetched_at INTEGER,                 -- the last download that was read whole, or found the file unchanged
  tried_at   INTEGER,                 -- the last download that failed
  error      TEXT
);

-- One row for each title and synonym of an anime that AniDB has,
-- normalised as matching compares titles.
CREATE TABLE IF NOT EXISTS anime_titles (
  generation INTEGER NOT NULL,
  title      TEXT NOT NULL,
  anidb_id   INTEGER NOT NULL,
  type       TEXT,                    -- TV, MOVIE, OVA, ONA, SPECIAL or UNKNOWN
  year       INTEGER,                 -- of its first release, when known
  PRIMARY KEY (generation, title, anidb_id)
) WITHOUT ROWID;

-- Anime-Lists' mapping of an AniDB entry to TMDB.
CREATE TABLE IF NOT EXISTS anime_map (
  generation  INTEGER NOT NULL,
  anidb_id    INTEGER NOT NULL,
  tmdb_tv     INTEGER,                -- TMDB's series
  tmdb_season INTEGER,                -- the series' season the entry is
  tmdb_offset INTEGER,                -- added to the entry's episode numbers in that season
  tmdb_movie  TEXT,                   -- TMDB's films, comma-separated, for a film
  PRIMARY KEY (generation, anidb_id)
) WITHOUT ROWID;
```

Migration `0008_created.sql`, for when a video was recorded, as its container says, which dates a home video (D49; `06-library-and-metadata.md`, section 4.11). The probe writes it from now on. A file probed before has none; only a home-videos library reads it, and no such library existed before this migration, so no file is probed again for it. A column without a constraint is added in place, so the migration rebuilds nothing:

```sql
ALTER TABLE files ADD COLUMN created_at INTEGER;  -- the container's creation_time, ms since 1970 UTC; NULL when it gives none
```

Migration `0009_new_on_home.sql`, for an admin's setting that keeps a library's new items off Home's Recently added when Home is asked for every library (D56; `04-api.md`, section 4.2). Every library has it on, as before. A column with a default and a constraint of its own is added in place, so the migration rebuilds nothing:

```sql
ALTER TABLE libraries ADD COLUMN new_on_home INTEGER NOT NULL DEFAULT 1 CHECK (new_on_home IN (0, 1));
```

Migration `0010_gone.sql`, for items that go without being deleted and for a build that is held (D59; section 4, and `06-library-and-metadata.md`, section 5). Every item there is has `gone_since` NULL and every library `held` NULL, as before. Columns without a constraint are added in place, an index is made again and a table is new, so the migration rebuilds nothing:

```sql
ALTER TABLE items ADD COLUMN gone_since INTEGER;  -- when a build found that no file makes the item; NULL while one does
ALTER TABLE items ADD COLUMN stray INTEGER;       -- 1 = a film or a series whose folder, in a grouping folder, fits none of its rules: on the review list; NULL otherwise

-- A gone item keeps its folder, so that a build that makes the folder
-- again finds it. Only the items that are there hold a folder alone.
DROP INDEX items_path;
CREATE UNIQUE INDEX items_path ON items(root_id, path_key) WHERE path_key IS NOT NULL AND gone_since IS NULL;
CREATE INDEX items_gone ON items(gone_since) WHERE gone_since IS NOT NULL;

-- The files a gone item played when it went, so that a build in which
-- they make an item again finds it. A gone item has no rows in item_files.
CREATE TABLE gone_files (
  item_id INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
  file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
  PRIMARY KEY (item_id, file_id)
) WITHOUT ROWID;
CREATE INDEX gone_files_file ON gone_files(file_id);

-- An item that comes back takes its delete markers with it.
CREATE INDEX tombstones_item ON tombstones(item_id);

ALTER TABLE libraries ADD COLUMN held TEXT;  -- JSON: the build that is held for an admin; NULL when none is
```

Migration `0011_probe_facts.sql`, for what the second version of the probe keeps (`06-library-and-metadata.md`, section 3): the facts that a transcode of a file that is not Matroska needs (its start time, and its video's rotation and field order), that a track is chosen by (whether it is a commentary, in the original language, or dubbed), and that say what high dynamic range a video has (the transfer, which `hdr` hides when it says `dv`, the Dolby Vision record's profile and compatibility, and HDR10+). `hdr` keeps its meaning, and an HDR10+ file's `hdr` stays `hdr10`: the value `hdr10plus` that 0001's comment lists is never written. The probe's version is raised to 2 with it, so every file is probed again once, and until then these columns hold NULL or 0. Columns without a constraint, or NOT NULL with a default, are added in place, so the migration rebuilds nothing:

```sql
ALTER TABLE files ADD COLUMN start_ms INTEGER;                     -- the container's start time, which may be below 0; NULL when 0 or not known

ALTER TABLE streams ADD COLUMN is_comment INTEGER NOT NULL DEFAULT 0;
ALTER TABLE streams ADD COLUMN is_original INTEGER NOT NULL DEFAULT 0;
ALTER TABLE streams ADD COLUMN is_dub INTEGER NOT NULL DEFAULT 0;
ALTER TABLE streams ADD COLUMN rotation INTEGER;                   -- video: whole degrees, clockwise, 1 to 359, to show it upright; NULL for none
ALTER TABLE streams ADD COLUMN field_order TEXT;                   -- video: 'tt','bb','tb','bt' when interlaced; NULL when progressive or not known
ALTER TABLE streams ADD COLUMN transfer TEXT;                      -- video: 'pq','hlg' or NULL; for Dolby Vision, the base layer's
ALTER TABLE streams ADD COLUMN dv_profile INTEGER;                 -- video: the Dolby Vision record's profile; NULL without one
ALTER TABLE streams ADD COLUMN dv_compat INTEGER;                  -- video: its dv_bl_signal_compatibility_id; NULL without one
ALTER TABLE streams ADD COLUMN hdr10plus INTEGER NOT NULL DEFAULT 0;  -- video: 1 when the first frame carries HDR10+ metadata
```

Migration `0012_token_scope.sql`, for what a token may do (D62; section 4, and `04-api.md`, section 3.2): a token's scope, `full` or `playback`, and the scope that a pairing's approver gave, which the token made from it takes. The column's default is the smaller scope, so that a row written without one can do less and never more, and the statement after it makes every token there is `full`, as it was before. Neither column has a CHECK: a later scope is then a new value and no rebuild, and a value the server does not know is read as `playback`. Columns without a constraint, or NOT NULL with a default, are added in place, so the migration rebuilds nothing:

```sql
ALTER TABLE tokens ADD COLUMN scope TEXT NOT NULL DEFAULT 'playback';  -- 'full' or 'playback'; any other value is read as 'playback'
UPDATE tokens SET scope = 'full';                                     -- a token made before this migration keeps what it could do

ALTER TABLE pairings ADD COLUMN approved_scope TEXT;                   -- the scope the approver gave, 'full' or 'playback'; NULL until approved, and read as 'playback'
```

Migration `0013_track_flags.sql`, for what a track choice keeps besides a language (`04-api.md`, section 7.8; section 4 below): a series' choice and a person's defaults gain the audio track's title and channels and the subtitle track's title and forced flag, by which a client tells two tracks of one language apart (`10-clients.md`, section 3). The server keeps them as a client sends them, and does not look at the file's tracks to do so. A row that is there keeps NULL in all four, and reads as a choice of languages, which it was. The columns have no constraint: the limits are the API's, and a later one is no rebuild. They are added in place, so the migration rebuilds nothing:

```sql
ALTER TABLE series_prefs ADD COLUMN audio_title    TEXT;     -- the audio track's title; NULL when not recorded
ALTER TABLE series_prefs ADD COLUMN audio_channels INTEGER;  -- its channel count, 1 or more; NULL when not recorded
ALTER TABLE series_prefs ADD COLUMN sub_title      TEXT;     -- the subtitle track's title; NULL when not recorded
ALTER TABLE series_prefs ADD COLUMN sub_forced     INTEGER;  -- 1 or 0 for the subtitle track's forced flag; NULL when not recorded

ALTER TABLE users ADD COLUMN audio_title    TEXT;
ALTER TABLE users ADD COLUMN audio_channels INTEGER;
ALTER TABLE users ADD COLUMN sub_title      TEXT;
ALTER TABLE users ADD COLUMN sub_forced     INTEGER;
```

Migration `0014_image_secret.sql`, for images' keys (D83; `06-library-and-metadata.md`, section 8): a key is made with a secret of the server's, which is kept in `meta` as `image_secret` and made when it is first needed. The keys made before it are made anew by the server as it next starts, since their files need the new names too: each file is linked under its new key, and keeps the old name for a week (D90), so that a copy of the database from before, put back, still has its pictures. The migration asks for that with `image_rekey` in `meta`, which goes in the transaction that changes the rows. A database that holds no image asks nothing. The schema does not change:

```sql
INSERT INTO meta (key, value)
SELECT 'image_rekey', '1'
 WHERE EXISTS (SELECT 1 FROM images) OR EXISTS (SELECT 1 FROM people WHERE image_key IS NOT NULL);
```

Migration `0015_awaits_build.sql`, for a change of match by hand (D86; `06-library-and-metadata.md`, section 6.1): a film or a series whose match was changed is marked until a build has titled it from its names again, and nothing searches or fetches for it while the mark stands. The mark is in the database, so it holds over a restart. A column that may be NULL is added in place:

```sql
ALTER TABLE items ADD COLUMN awaits_build INTEGER;  -- 1 until a build has read the item after its match changed
```

Migration `0016_file_ids.sql`: a file's id is no longer given again (section 4), so the counter of ids given starts at the highest id there is:

```sql
INSERT INTO meta (key, value) SELECT 'last_file_id', COALESCE(max(id), 0) FROM files;
```

Migration `0017_library_access.sql`, for choosing which libraries each person sees (D99; section 4 below): `all_libraries` defaults to 1 so an upgrade leaves everyone seeing all libraries, `user_libraries` holds the picked list for a person with `all_libraries = 0`, and `access_gen` counts changes to what a person can see for the change feed's epoch. The columns are added in place and the new table rebuilds nothing:

```sql
ALTER TABLE users ADD COLUMN all_libraries INTEGER NOT NULL DEFAULT 1;
ALTER TABLE users ADD COLUMN access_gen    INTEGER NOT NULL DEFAULT 0;

CREATE TABLE user_libraries (
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  library_id INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
  PRIMARY KEY (user_id, library_id)
) WITHOUT ROWID;
```

Migration `0018_item_names.sql`, for searches of one or two letters (D119; section 4, Search index): the original title and the alternative titles of each item, folded, where the start of each can be looked up. The server fills it at its first start after the migration, when it folds the titles:

```sql
CREATE TABLE item_names (
  item_id INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
  name    TEXT NOT NULL,
  PRIMARY KEY (item_id, name)
) WITHOUT ROWID;
CREATE INDEX item_names_name ON item_names(name);
```

Migration `0019_prefs_levels.sql`, for a track choice for a season and a person's own default for a library (D110; section 4 below, and `04-api.md`, section 7.8): `season_prefs` and `library_prefs`, with the columns of `series_prefs` in both. A season's choice is not a row of `series_prefs`, since an app from before it reads every row that `/changes` gives of that table as a series'. The migration makes two empty tables and rebuilds nothing, and a choice that is there stays as it was:

```sql
CREATE TABLE season_prefs (
  user_id        INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  season_id      INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
  audio_lang     TEXT,
  audio_title    TEXT,
  audio_channels INTEGER,
  sub_lang       TEXT,
  sub_title      TEXT,
  sub_forced     INTEGER,
  sub_mode       TEXT,                 -- NULL = reset: the season follows the series
  updated_seq    INTEGER NOT NULL,
  PRIMARY KEY (user_id, season_id)
) WITHOUT ROWID;

CREATE TABLE library_prefs (
  user_id        INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  library_id     INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
  audio_lang     TEXT,
  audio_title    TEXT,
  audio_channels INTEGER,
  sub_lang       TEXT,
  sub_title      TEXT,
  sub_forced     INTEGER,
  sub_mode       TEXT,                 -- NULL = reset: the library follows the person's general default
  updated_seq    INTEGER NOT NULL,
  PRIMARY KEY (user_id, library_id)
) WITHOUT ROWID;
```

Migration `0020_listed.sql`, for the episodes that the metadata provider does not list (`06-library-and-metadata.md`, section 6.8; section 4 below). The column is added in place and nothing is rebuilt. An episode that was fetched and took something of the provider's is listed. One that took nothing and is titled by its number still may not be, and stays NULL, so its series alone is read again at the next start (section 6.8 there):

```sql
ALTER TABLE items ADD COLUMN listed INTEGER;  -- an episode's: 1 the provider lists it, 0 it does not, -1 it does not and an admin left it so; NULL not looked for yet

UPDATE items SET listed = 1
WHERE type = 'episode' AND episode_number IS NOT NULL AND refreshed_at IS NOT NULL
  AND NOT (overview IS NULL AND release_date IS NULL AND runtime_ms IS NULL AND rating IS NULL
    AND title IN ('Episode ' || episode_number, 'Episode ' || COALESCE(absolute_number, episode_number),
      'Episodes ' || episode_number || '–' || COALESCE(episode_number_end, episode_number)));
```

Migration `0021_user_state_file.sql`, for taking a deleted file off the watch state that names it (section 4): the delete looks each file up there, and read every row of it for each. Taking out a folder of 15,000 files whose files were all found elsewhere took 29.6 s without the index and 4.6 s with it, in a development sandbox on 1 January 2027, on generated rows with one person's watch state for every episode:

```sql
CREATE INDEX user_state_file ON user_state(file_id) WHERE file_id IS NOT NULL;
```

Migration `0022_split_from.sql`, so that a film or a series that is moved in parts takes its new folder once the last of its files is there (D124; `06-library-and-metadata.md`, section 5). Its default is right for every row: of a title that was split before this version, nothing is known. The index finds what was split from a title, which is asked for every title whose folder another one takes: without it, taking out a folder of 50,000 files read every item 1,000 times:

```sql
ALTER TABLE items ADD COLUMN split_from INTEGER;  -- a film's or a series': the title whose files it was made of
CREATE INDEX items_split_from ON items(split_from) WHERE split_from IS NOT NULL;
```

## 4. Rules that keep it consistent

**Files**

- A file's identity is `(root_id, rel_path)`. Its `fingerprint` is the size plus a hash of the first and last 64 KiB: two small reads.
- A scan that finds a new path whose fingerprint equals that of a file of the same root with `missing_since` set, or one that this scan did not see where it was, treats it as a move: it updates `rel_path` and clears `missing_since`. The file keeps its id, its probe, its items and its watch state.
- `first_seen_at` is the day the file counts as added, from which a build works out `items.added_at`. It is when a scan found the file; on the first scan that finds files in its folder of a library, when the file was last changed (D114); and the day another server gives, once an import has brought it (D115; `06-library-and-metadata.md`, sections 5 and 7). So it does not say in which order files were found. Their ids do.
- A changed `size` or `mtime_ns` resets `probe_version` to 0 and queues a probe.
- `probe_version` is a number in the code. Raising it re-probes every file once, after a change to how probe output is mapped.
- A root that cannot be listed, or lists empty when it held files before, is marked `available = 0` and skipped. None of its files is marked missing. Nothing in a folder below a root that cannot be read is marked missing either.
- A root going away or coming back bumps its library's `updated_seq`, and nothing else. That one record is how a client knows that everything under the folder is unavailable (`04-api.md`, sections 2.1 and 5).
- A file that is gone from a healthy root gets `missing_since`. It stays, shown as unavailable, for 30 days. After that the file row goes, and an item left with no file is marked gone at the build that follows, and kept for 30 days more (below). The 30 days are one constant for both, `db.KeptFor`.

**Images**

- A local image has `source = 'local'` and `rank` 0. Its `source_ref` holds the root, the path below it, the size and the time of the file it was made from, so that a scan can tell an unchanged file without reading it.
- An item has one image of a kind. Writing a local image replaces any other of that kind, the provider's too; a provider's image (`source = 'tmdb'`, `source_ref` its path at TMDB) replaces the provider's other image of that kind, and is not written while the item has a local one (`06-library-and-metadata.md`, section 8). Either bumps the item's `updated_seq`. So does removing one. D53's drop deletes the provider's images of what it drops. A home video's frame (`source = 'frame'`, `source_ref` the fingerprint of the file it was taken from) is written as a provider's image is, so a local thumb comes first and replaces it; D53's drop keeps it. The files of a key that no image has any more are deleted: at once when an image is replaced or removed, and when its item went, by a sweep of `images/` at start and each night, after D53's drops and the removal of people without credits, so that what those leave goes the same night. The sweep leaves files younger than an hour, since an image task writes its files before the row that names them, and keys that a person's photo has. It also deletes what a download left when the server stopped during it. For a week after images were given new keys it deletes nothing (D90).

**External tracks**

- A row of `external_tracks` is a subtitle or audio file beside a video, named for it (`06-library-and-metadata.md`, section 4.7). Its `id` is the `external_id` that clients fetch it by, so a row that stays keeps it.
- A scan of a folder replaces the rows of the videos in it with what it found there, writing only what differs. A row that came, went or changed bumps the `updated_seq` of its video's items.

**Items**

- Movies and series are keyed by `(root_id, path_key)`: the folder they were built from, or the lone file for a film that has no folder. The folder is its path below the root, with any grouping folders above it: `films/Amber Atlas (1969)` (`06-library-and-metadata.md`, section 4.9).
- A home video (`type = 'video'`) is keyed by `(root_id, path_key)` too: its file's path below the root, `2019/Summer/Lake Day.mp4`. It plays that one file. Its `release_date`, `year` and `runtime_ms` come from the file, not from a provider: the day of `files.created_at`, or else of `mtime_ns`, in UTC, and `duration_ms`. Every build writes them, and so does the probe when it saves the file's row, in its transaction, so they never wait for the next build. It has no `external_ids`, `match_state` stays `unmatched`, and it is never on the review list.
- In a mixed library (`kind = 'mixed'`) a folder is a film's or a series', never both. When a folder changes kind, the item it made is marked gone, with its tombstone, before the new item is written, in the same transaction. A gone item keeps its `path_key`, and the unique index on `(root_id, path_key)` covers only the items that are there, so it never holds two.
- Seasons belong to a series by `parent_id`. Episodes belong to a season by `parent_id` and carry `series_id` as well, so episode queries need no join through seasons.
- Season 0 holds specials. Sorting by `(season_number, episode_number)` with season 0 last is the display order.
- `numbering = 'absolute'` on a series means its files carry one running count. `absolute_number` is that count, and the episode's key. `season_number` and `episode_number` then hold the provider's numbers once they are mapped, and until then the season the file is in, or 1, and the running number (`06-library-and-metadata.md`, section 5). On an episode outside the specials that a decimal places (D51), `numbering` is how its place is read at the provider (D122; section 6.9 there): `seasons` by the numbers of its season, `absolute` by the places there, where a running count put it, and NULL where no build has found it one. It is NULL for every other item, and only a series' is in the API.
- An episode's key is `(series, season_number, episode_number)`, or `(series, absolute_number)` where that is set. Building keeps an episode's id while its key is wanted, and otherwise lets it follow its files (`06-library-and-metadata.md`, section 5).
- A file that holds episodes 1 and 2 is one episode item with `episode_number = 1` and `episode_number_end = 2`.
- An episode without a number (D51) has `episode_number` NULL, and its key is its one file. Its `episode_order` is the decimal its name gives, such as 8.5, or NULL. An episode's place in its season, which lists, cursors and `prev` and `next` order by, is `COALESCE(episode_number, episode_order, 1e9)`, then `sort_title`: after the number its decimal follows, or after every number by title. Next up, a series' resume and a series' and a library's `unplayed` (section 6) take only episodes with a number.
- Two files that resolve to the same item are versions: two rows in `item_files` with different labels, the main version's NULL. The parts of one version are rows with the same label and `part` 1 to n.
- Rebuilding items from files must be idempotent. Running it twice changes nothing and bumps no `updated_seq`.
- **A build never deletes an item** (D59; `06-library-and-metadata.md`, section 5). An item that no file makes any more is marked gone when items are built: `gone_since` is set, a tombstone is written at a sequence value of the transaction, its rows in `item_files` go, and the files it played are written to `gone_files`. Everything else stays: the row with its `path_key`, its metadata, ids, images, credits and genres, its row in `items_fts`, and every row of `user_state`, `user_list`, `series_prefs` and `season_prefs` that names it. One transaction can mark several items, so `tombstones` is keyed by the sequence value and the item together.
- **A gone item is read by nothing but the build and the sweep.** Every query that reads `items` for a list, a count, a search, a detail, the feed, the review list or a provider's work carries `gone_since IS NULL` for each item it reads, and a call for a gone item by id answers as for one that does not exist. A write by id that is already on its way, a provider's answer or an image, still lands on the row, and so does a progress report of a playback that began before the item went, for a file that `gone_files` holds for it (`04-api.md`, section 7.6): its `user_state` row is written and stamped, and is in no page of the feed until the item is back. A test reads the package's source and fails for a query that reads `items` without the predicate, unless it is listed there with its reason.
- **A build takes a gone item back** when a title is built that no item that is there has the key of. First the gone item that has the title's `(root_id, path_key)` and that `gone_files` says played one of its files: it is the title's own, and comes before an item that is there and would follow the files. Then, when no item that is there follows them, the gone item with the title's key, or else the one that played one of its files (`06-library-and-metadata.md`, section 5, has the order and why). `gone_since` is cleared, the row is stamped, its rows in `gone_files` and its tombstones are deleted, and every row of `user_state`, `user_list`, `series_prefs` and `season_prefs` that names it is stamped again, so that `/changes` sends them (section 5). A gone series' seasons and episodes come back under it by their numbers.
- **The sweep deletes a gone item for good** once `gone_since` is 30 days old (`db.KeptFor`), with everything that references it, after the walk of every library at start and each night has built their items, so that what a walk takes back is back before it runs. A gone series' or season's seasons and episodes are deleted with it, whenever they went. A gone item with a season or an episode that is there is left alone: no build makes one, and the delete would take the child with it. It writes no tombstone and takes no sequence value: the item's tombstone was written when it went.
- **A held build** (D59) is kept on its library as `libraries.held`, JSON: when it was first held, how many items would go below each top folder of the library's roots that it held, and up to 5 titles with where their files would go. A held build writes nothing else below those top folders, and writes this only when it differs, without a sequence value; what it read outside them it builds (`06-library-and-metadata.md`, section 5). A later build that reads a held top folder and holds it no more takes the folder out of the record, and the record is NULL when none is left. A record that cannot be read counts as none. `GET /admin/libraries` reads it (`04-api.md`, section 8.2).
- `items.split_from` is, on a film or a series, the title whose files it was made of when a build made it or took it back, or whose copies it was made of, while that one still had others: one that is moved in parts (`06-library-and-metadata.md`, section 5; D124). NULL says that there is none, or that it is not known. It is set and cleared without a sequence value, since clients are not sent it, and it is no foreign key: the title may be swept, and an id is not given again. Where a title takes the folder of one that was split from it, what was split from that one is split from it; where one goes for good, by the sweep or with its folder or its library, what was split from it is split from what it was split from. Following it from title to title never comes back to one that was passed.
- `items.stray` is 1 on a film or a series whose folder, in a grouping folder, fits none of its rules (`06-library-and-metadata.md`, section 4.9). The build sets and clears it, without a sequence value: only the review list reads it.
- Taking a folder out of a library first looks for each of its files that an item plays elsewhere, by size and fingerprint: the file's row takes the root and the path of the one found, whose row goes. It builds the libraries that hold those, so that the items follow (D123; `06-library-and-metadata.md`, section 2.1, "A folder taken out"). Then it deletes the folder with the items still built from it, gone or not: a tombstone for each that was there. It is one transaction. Removing a library deletes its items too, with no tombstone (section 5), and nothing follows. A held build of a folder that is taken out goes with it.
- An item's id is never given again once the item is gone, and neither is the id of a file, a library, a library folder, a user, a token or a person. SQLite gives a new row the highest id plus one, so the id of a row that had the highest would come back. A client that missed the removal, work queued for the old row, or a call made from a page loaded before would take the new one for it. `meta.last_item_id`, `last_file_id`, `last_library_id`, `last_root_id`, `last_user_id`, `last_token_id` and `last_person_id` hold the highest ids given. They are rows of the database, so they go back with it when a copy is put back (section 7), or when a power cut takes its last transactions. So a start whose epoch carries on from none (below) raises each of them to the time in milliseconds, before anything is given from it: an id given since the state the database went back to is not given again, and an id that a client kept names the same thing or nothing (D92). A new database, and every clean stop and start, count on from where they were. It rests on the server's clock: a copy put back on a machine whose clock is behind the time the lost ids were given can give one of them again.
- A collection is an item of type `collection`. It has a library and no folder: its `root_id` and `path_key` are NULL.

**Metadata on items**

- `refreshed_at` is when a provider's metadata was last written onto an item: a film's or a series' details, or a season's, which write the season and its numbered episodes. An episode that the provider's season does not have is marked too, and keeps its own title until the season is read again.
- What is written: `title`, `sort_title`, `original_title` (NULL when it is the title), `overview`, `release_date` and the `year` read from it, `runtime_ms`, `rating`, `content_rating`, the genres in `item_genres`, the other providers' ids the details give (`imdb`, `tvdb`), and a series' `airing`. Writing what is already there stamps nothing; a change stamps the item (section 5). The search table's row is written again with the title, the original title and the alternative titles.
- **Once `refreshed_at` is set, building leaves the item's `title`, `sort_title` and `year` as they are**: they are the provider's. An episode whose files now give it another number is the exception: its `overview`, `release_date`, `runtime_ms`, `rating` and `refreshed_at` are cleared, and its name titles it until its season is read again.
- **After 180 days without a refresh** (D53), what was written is cleared: every column above but the title, the sort title and the year, the genres, `airing` and `refreshed_at`. The build that follows, the nightly walk's, titles the item from its name again. The providers' ids in `external_ids` stay. A collection with no `refreshed_at`, never fetched, counts from `added_at`, when it took its title from its films' details: 180 days later it is titled "Collection".

**Collections**

- A film whose metadata names a collection gets an `external_ids` row with provider `tmdb_collection`. The row is there whether or not a collection is shown.
- A library shows a collection when it holds two or more films with the same `tmdb_collection` value (D33). The collection item is made in that library then, with the same `external_ids` row and `match_state` `matched`, and those films point at it with `collection_id`. Films of other libraries are not counted.
- When fewer than two of its films are left, the collection item is deleted, with a tombstone, and `collection_id` is cleared on the film that remains. A film whose file is only missing is still an item, and still counts. A film that is gone does not count, and keeps the `collection_id` it had: a collection is itself never marked gone. A film that goes or comes back stamps its collection, whose count changed.
- The count runs after every build and after each film's fetch (`06-library-and-metadata.md`, section 6.6). Running it again changes nothing and stamps nothing.
- Setting or clearing `collection_id` bumps the film's `updated_seq`.
- A collection's films are ordered by `release_date`, then `sort_title`.

**People and credits**

- A `people` row is one person at the provider.
- An item's `credits` rows are replaced as a whole when its metadata is fetched: at most 20 of the cast in billing order, then at most 10 directors, then at most 10 writers, with a series' creators first among the writers (P7). `ord` is the order shown.
- Replacing an item's credits bumps its `updated_seq`, when what they show changed: a fetch that gives the same credits, names and photos stamps nothing.
- A person's `name` and `department` are rewritten by every fetch that credits them. A photo path that changes gives a new `image_key`, and clears `image_color`, `image_fetched_at` and `image_tried_at`. A key is one person's: a person whose key another person's new path gives loses it.
- D53's drop of an item's metadata takes its credits too.
- A photo is not downloaded when an item is matched. `image_key` is derived from the provider's path at that time, so the photo's URL exists at once. The photo is fetched when a client first asks for it, and `image_fetched_at` and `image_color` are set then, and `image_tried_at` cleared; nothing is stamped. After a try that failed, `image_tried_at` keeps the server from asking again for a day (`04-api.md`, section 6). Either is written only while the row still has the key and the path the download was made from.
- A photo has no widths or aspect of its own in the database: every one is kept at 240 and 420 wide, cropped to 2:3 (`06-library-and-metadata.md`, section 8). Its files are found by `image_key`, and the sweep keeps them while a person has the key.
- A photo fetched 180 days ago is dropped (D53): `image_fetched_at`, `image_color` and `image_tried_at` are cleared and its files deleted, at start and each night. The key and the path stay, so the next request fetches it again.
- A person with no credits left is deleted by the nightly cleanup.

**The provider cache**

- A row is one answer of a provider: its status and its body, gzip-compressed. `key` is the request's path with its query, the parameters sorted by name, and without the key it was sent with: `/movie/603?append_to_response=credits%2Cimages`. The same request asked again finds the row.
- Answers `200` and `404` are kept: a `404` says that the provider has no such thing, which is as worth not asking again. Others are not kept.
- A row is read again only while it is younger than what its reader allows (`06-library-and-metadata.md`, section 6.3); an older one is fetched again and replaced.
- A row not fetched again for 180 days is deleted, at start and each night (D53).

**Ids in names**

- The providers' ids that a film's or a series' names carry (`06-library-and-metadata.md`, section 4.5) are written into `external_ids` by every build, and make the item `matched`, unless its `match_state` is `manual` or `ignored`. Ids that differ from the item's replace all of its rows of `external_ids` and set `refreshed_at` to NULL, so that the new title is fetched. A change stamps the item.

**Matching by search**

- A search may match a film or a series that is `unmatched` or `review`, has no `tmdb`, `imdb` or `tvdb` row in `external_ids`, and whose folder has no `overrides` row (`06-library-and-metadata.md`, section 6.2).
- A match writes the `tmdb` row, sets `match_state` to `matched`, `match_confidence` to the score, clears `match_note` and `refreshed_at`, and stamps the item. A search that takes no match sets `review` with candidates, or `unmatched` without, the best score as the confidence, and `match_note`; the item is stamped when its state or its confidence changed.
- `match_note` keeps the title, the year and the time searched for: a build that gives the item another title or year makes it searched for again.
- A search's outcome is written only while the item may still be searched for under the same title and year: a manual match, or a rename, that comes meanwhile wins.
- A match from the import, or from ids in names, clears `match_confidence` and `match_note`.
- In a library with the anime profile, a `match` task looks the item up in the anime files first (`06-library-and-metadata.md`, section 6.5), under the same rules as a search: a match there writes the `tmdb` row and an `anidb` row, sets `matched`, and clears `match_confidence`, `match_note` and `refreshed_at`.
- A `match` task is keyed `item:<id>`, as a fetch is; its `payload` is `{"force":true}` for an item's refresh.

**A running count's mapping**

- `season_counts` on a series holds, as JSON `[[season, episodes], …]`, how many episodes each of its seasons 1 and up has at the provider, from its details. It is written by the fetch. When the counts change, the fetch builds the series again if it is numbered in one running count, or if one of its episodes runs past its season's count, since a series without season folders is then one running count (`06-library-and-metadata.md`, section 5). D53's drop clears it.
- A build maps each episode of a running count by counting (`06-library-and-metadata.md`, section 6.5), with the offsets of its folder's `overrides` row, or without one, in a library with the anime profile, those of the `anime_map` row in use for the series' `anidb` id that names its `tmdb` id: `season_number` and `episode_number` are the provider's, `absolute_number` stays the key. An episode that does not map keeps its season folder's season, or 1, and its running number. A matched series with episodes that do not map has `match_note` `{"reason": "unmapped", "files": N}`, written and cleared by builds, and is on the review list.
- A season's metadata goes onto a running count's episode only where its running number maps to that season and number.

**Episodes that the provider does not list**

- `items.listed` is written on a numbered episode when its season is fetched: 1 where the provider lists one of its numbers, and 0 where it lists none, or where its running number maps to none of the provider's episodes (`06-library-and-metadata.md`, section 6.8). It is NULL until then. On an episode outside the specials that a decimal places it is 1 where a special gave it its details, and 0 where none or several could (D122; section 6.9 there), and only says that this was looked for. A change of how it is placed makes it NULL again. It is NULL for every other item. An admin who leaves one as it is writes -1, which a fetch keeps until the provider lists the episode.
- A matched series with a numbered episode outside the specials that has 0 is on the review list. Nothing is written on the series for it, so the entry goes with the last such episode, and a gone episode does not count.
- An episode that gets another number, or another series, has NULL again, and so has one that had 0 when it went and is back. So have all of a series whose match is changed to another title, or forgotten. A match by hand that keeps the title makes every 0 NULL, and leaves -1 on an episode that keeps its number.
- D53's drop makes it NULL, unless it is -1.
- A series with an episode outside the specials, numbered or placed by a decimal, whose `listed` is NULL is fetched as one with an episode that was never fetched is: that is how a library from before `listed` learns it.
- No change of it takes a sequence value: only the review list reads it.

**The anime profile's files**

- `anime_sources` holds one row for each of the two files once it was asked for: the generation of its rows in use, what says it is unchanged (`version`: a release's tag as `tag:2026-27`, or an ETag), how many entries were kept, and when it was last read whole, or tried and failed, with why.
- A download writes its rows under the next generation, 1,000 to a transaction, and, once the whole file is read, makes that generation the one in use and deletes the rows of every other in one transaction. A download cut short leaves its rows behind, and the next one deletes them before it writes.
- `anime_titles` holds each normalised title and synonym of an anime AniDB has, with its AniDB id, type and year; `anime_map` each Anime-Lists entry that names a TMDB series or film. Only the rows of the generation in use are read.
- Withdrawing the admin's agreement (D54) deletes every row of the three tables, and so does a download that finishes after it. The ids and matches written by them stay.
- An `anime` task keyed `changed` builds the anime libraries' series with an `anidb` id again after a withdrawal.

**Manual matches**

- A manual match writes `overrides`, keyed by folder. Matching reads `overrides` before anything else. A rescan that drops and rebuilds an item therefore finds the same match again.
- A row with provider `none` means the item was left unmatched on purpose. Matching skips that folder, and the item's `match_state` is `ignored`.
- Every build applies a folder's row to the film or the series it makes there, before the ids in its names: a row with a provider's id makes the item `manual` with that id as its only provider's id; `none` makes it `ignored` without any. An item that already says so is left alone. When a film or a series takes a new key, as when its folder is renamed, its folder's row moves with it, unless the new folder has one.
- Writing a row replaces the item's providers' ids (`tmdb`, `imdb`, `tvdb`, `anidb`, `anilist`, `mal`, `tmdb_collection`) and stamps it; `none`, and forgetting a match, also clear what was fetched for it, as D53's drop does, its seasons' and episodes' too. Forgetting deletes the row and makes the item `unmatched`.
- An episode without a number (D51) takes no row: `ignored` on the episode itself takes it off the review list, and forgetting makes it `unmatched` again. One with a decimal is never on that list (D122).

**Watch state**

- State hangs on items, never on files, so replacing a file with a better copy keeps the position. `file_id` is the file the position was saved from: its version, and for an item in parts the part that was playing.
- `file_id` is written by a playback's report that keeps a position or marks the item played, from the report's file (`04-api.md`, section 7.6). A report below 30 seconds leaves it as it was, and so do Mark as played and Mark as unplayed. Undo writes the file its entry names when that is one of the item's files, and otherwise keeps the one the row has (section 7.7 there). The Jellyfin import writes the file of a position it brings. Nothing else writes it, and nothing writes a file away: a row's `file_id` becomes NULL only when its file is deleted, 30 days after it went missing, with its folder or its library, or as the copy of a file that moved. That transaction stamps each row it clears, before it deletes the file, since `ON DELETE SET NULL` would clear it without a sequence value, and a client's copy would go on naming a file that is not there (section 5).
- `played = 1` sets `position_ms = 0`, and a position that is kept sets `played = 0`. The play count stays either way. The thresholds that turn progress into `played` are in `04-api.md`, section 7.6: they are applied when a playback ends, by its stop or by the server's close of a session that sent no report for five minutes, the 90% rule before the 30-second rule (D64). A playback raises `play_count` once at most.
- What the server knows of a playback in progress, the session, is in its memory and not in the database: what its last report said, when its position was last written, the highest `seq` it took, whether it ended, and whether it counted a play. A session that ended is kept for 30 minutes after its last report, so that a report that comes late is known for one. A restart forgets them all, and a session that went silent less than five minutes before it is not closed.
- Only films, episodes and home videos have rows (`04-api.md`, section 7.6). A series' and a season's `unplayed` counts are the user's and are counted when asked for, so a row changes nothing on any item, and no item's `updated_seq` moves for it.
- Every row written is stamped like any other (section 5). Marking a series played writes a row for each of its episodes, so it can take several sequence values.

**My list**

- One row per user and item, for films, series and home videos only (`04-api.md`, section 4.7).
- Taking an item off the list keeps the row, sets `listed_at` to NULL and stamps a new `updated_seq`, so that `/changes` can say it went. Such a row is deleted once its `updated_seq` is at or below `meta.tombstone_floor`. While it is there, an import from Jellyfin does not put the item back (`06-library-and-metadata.md`, section 7).
- Resetting a series' track choice works the same way: the `series_prefs` row stays, with every choice NULL: `sub_mode`, the two languages, and the four that migration 0013 added. A row is a reset when its `sub_mode` is NULL, and a write that resets clears them all, so a title never outlives the choice it belonged to.
- **A track choice is kept as it was sent** (`04-api.md`, section 7.8). The two languages, the audio track's title and channels, the subtitle track's title and its forced flag are what the person's pick looked like, at the time of the pick. The server does not check them against any file: the next episode's tracks are not the same tracks, and which of them the choice names is the client's to say (`10-clients.md`, section 3). `sub_forced` is NULL for a choice that did not record it, 1 and 0 for one that did. A write that changes none of the seven writes nothing and takes no sequence value, as it did for three.

- **A track choice is kept at four levels** (D110; `10-clients.md`, section 3, rule 5): a season's in `season_prefs`, a series' in `series_prefs`, a person's default for a library in `library_prefs`, and the person's general default in `users`. Each is a whole choice of its own, and the server never merges two: it gives a client every level that an item has, in order, and the client goes down them.
  - A choice for a season writes the season's row and the series' row, in one transaction, with the same choice. One for the specials, season 0, writes the season's alone, and so does `season_only` (`04-api.md`, section 7.8), which Undo uses.
  - A choice for a series, and its reset, resets the rows of its seasons too, for that person. A season that is gone has its row reset with the others: one that comes back follows the series.
  - A reset of a season or of a library leaves the other levels as they are. In all three tables a reset keeps the row with every choice NULL, and the row goes as a series' does, once it is at or below `meta.tombstone_floor`.
  - A row goes with what it names: a season's with the season, a library's with the library, and all of them with the person. What is hidden from a person (D99) keeps its rows, which are read by nothing until it is seen again. A season that moves with its series to another library keeps its choice, and from then on the default behind it is that library's.

**The change feed's epoch** (D60, D73)

- `meta.epoch` is the epoch of the change sequence: 16 hexadecimal digits, made at random by each start of the server. A client's copy of the library is of the epoch that the last page it applied carried, and carries on from a sequence value only when the server vouches for that epoch (`04-api.md`, section 5). `GET /server` gives the server's epoch, and the `ETag`s are built from it (sections 3.1 and 1 there).
- **Why.** The sequence can go back while the instance id stays what it was, in ordinary ways. A copy of the database put back (section 7) is the same instance at an earlier value. So is a whole data directory, or a machine, set back to an earlier state. And a power cut can take the last transactions, since a commit is not synced, only a checkpoint is (section 2) [run in a development sandbox, 4 December 2026, with the server's pragmas and the driver's SQLite 3.54: five commits made no `fsync`; closing the last connection synced the log and the database, and removed the log; a process killed after five more commits and opened again had all ten, and with its `-wal` file removed first, the first five]. A client that syncs while the server is behind it is told to start again (section 5). One that syncs after the sequence has passed its value again is not: it keeps rows that the server no longer has, is never sent the rows that now carry the values it thinks it has, and holds ids that may have been given to other items. Nothing fails, and nothing puts it right.
- **Every start makes a new epoch**, after the migrations and before anything takes a sequence value. With it the start writes which epochs before it this one carries on from: `meta.epoch_before`, a JSON list, the oldest first, of `{"epoch":"9f2c41d07b3a6e55","seq":1259}`: an epoch, and the sequence value its clean stop left. The row is absent when the epoch carries on from none.
- **A clean stop** records where the sequence stands, in `meta.epoch_stopped`, as the server's last write before it closes the database. The next start deletes the row as it makes its epoch. So the row is there only between a clean stop and a start, and a database without it was not closed by the server whose epoch it holds.
- **The check.** A start's epoch carries on from the one before, and from every epoch that one carried on from, when `meta.epoch_stopped` is there and equals `meta.seq`. Equal, and not at or above: the server vouches for the database that was closed and for no other. Anything else carries on from none, and the server's log says which it was:
  - No epoch (`first`). This is the first start, also of a release with the epoch on a database from before it.
  - No record of a stop (`not_stopped`). The server that made the epoch never closed the database: it was killed, it crashed, or the power went. Or the database is a copy made while the server ran, as the nightly copies of section 7 and those asked for are. The server cannot tell which, so each of them counts, though a kill by itself loses nothing.
  - A record of another sequence value, behind it or ahead (`sequence`). Something wrote to the database after the server closed it.
- **What a copy is told.** A copy that names the server's epoch carries on, and so does one that names an epoch the server's carries on from, at or below the value that one stopped at. Any other starts again, wherever its sequence value stands (`04-api.md`, section 5). The page a copy is given is of the server's epoch, and the copy is of that one from then on. So a clean stop and start costs a copy nothing.
- **Why it is in the database, and not beside it.** After a copy was put back, a directory or a machine set back, or commits lost with the power, the database is in a state it was once in. That is what SQLite's atomic commit gives, and it is the premise here. That state holds the epochs it could answer for then, and none made since. An epoch is 64 random bits, so the start that follows cannot make again one that the lost run used. A copy that synced in the lost run names an epoch that the database has not heard of, and starts again. A copy that last synced before the state the database went back to names an epoch that this state still answers for, at or below its stop, and carries on, rightly: every change a client can see takes a value (section 5), so the database holds each of those rows as that copy saw it.
- **A whole data directory put back** is seen as a copy of the database is. Copied while the server was stopped, it holds the record of that stop: the start on it carries on from the epoch that stopped there, and has not heard of any made after the copy. Copied while the server ran, it holds no record of a stop, and the start carries on from none [each is a test, at the database and through the API: an app that synced after the directory was copied is told to start again, and one that last synced before is carried on, and both end as a copy made from nothing]. A file system set back to a snapshot is the same case, and so is a machine set back to a snapshot of its disks alone, or to one taken while it was shut down: the server starts on what was put back. A record kept in a file beside the database, which was built first, could not see this: the copy brought the file with it (D73).
- **A machine set back with its memory is not seen.** A snapshot that holds a machine's memory with its disks brings back the server that ran when it was taken: the same process, in the epoch it made, on the database as it was then. No start is made, so no epoch is, and everything above rests on the start that follows. An app that synced after the snapshot names that server's own epoch and is answered from the sequence. While the sequence is behind its value it is told to start again, as any copy ahead of the server is (`04-api.md`, section 5). Once the sequence has passed its value it is carried on in silence, and an `ETag` from after the snapshot can be answered `304` for other content: the case the epoch is for. The server cannot tell, since its memory and its files went back together. A clean stop does not mend it: the stop is recorded under the same epoch, and the start after it carries on every copy of that epoch at or below where the sequence then stood, so the app starts again only when the stop came before the sequence had passed its value. A server ended with SIGKILL records no stop, and the start after it carries on from none: every app starts again. So after a machine is set back to such a snapshot, its server is killed and not stopped (section 7) [a test of the check, not of a machine: the database's files set back under a handle that holds the epoch it made and makes no start, then stopped late, stopped at once, and killed. No machine was set back with its memory, and what a hypervisor brings back was not run: untested]. Anything else that brings a running server back together with its files is the same case.
- **Nothing depends on what is on disk when.** The rows of a start are a commit like any other, and are not synced before the server listens. If they are lost with the power, the epoch they made is one that no later start has heard of. If the record of a clean stop is lost, the database says that a server was running, and the next start carries on from none. A start that cannot write its epoch fails, and leaves the database as the stop before left it. A stop that cannot be recorded says so, and the next start carries on from none [a test, with a database that refuses writes]. A clean stop leaves the database synced when no read is open as it closes. With one open, such as a page of `/changes` that a client is still reading, that connection is closed only when the read ends, no checkpoint is made, and the record of the stop is in the write-ahead log alone [a test: the start after carries on from that stop with the log, and from the stop before without it]. A disk that reports a sync it has not done is not covered, and what a real power cut leaves has not been run: untested. The tests take away the write-ahead log of a server that was killed.
- **The epochs kept** are the newest 256 (`db.EpochsKept`). A copy that last synced more clean starts ago than that starts again. It is what keeps the row bounded: under 12 KiB [a test, with a sequence of ten digits].
- The check runs after the migrations, so a migration that took sequence values would leave the sequence away from where the stop left it, and the start that applied it would carry on from none. None does: an upgrade stamps no row (`04-api.md`, section 1) [a test: a database at schema 9, with a clean stop recorded, is carried on from by the start that applies the migrations after it].
- **One server to a data directory.** `runnel serve` locks the directory before it opens the database, and a second server stops there (`02-architecture.md`, section 7). The check does not rest on the lock. It reads, decides and writes in one write transaction, so of two starts at the same moment one carries on and the other finds an epoch that no stop has ended [a test: 200 rounds, and in none did both carry on]. A server whose epoch is no longer the one the database holds records no stop. So where a second server does get onto a database, the first serves on in an epoch that no later start carries on from, and the second's is carried on from only when the database is where the second's own stop left it [a test: six ways the two can end].
- **The cost** is one full copy of the library for each app after each stop that was not clean and each copy put back: for 20,000 generated items, 3.8 MiB of JSON (D58, D60). Since cards carry `play` and `sort_title` (`04-api.md`, section 2.1), 20,000 generated items with a probe written for each file are 5.6 MiB, 0.37 MiB gzipped, where the build before gave 3.4 MiB and 0.18 MiB on the same database [sandbox, 5 December 2026]. After a start, no `ETag` from before it is answered `304`, which costs each page a browser kept one answer in full. What is stored is three rows of `meta`.

**Settings and sign-in**

- What the server needs in order to start is a flag or an environment variable, and is not in the database (D17).
- `meta` holds, besides its counters, the values the `ETag`s are built from (`seq_catalogue` and a `seq_user_<id>` for each person; section 5) and the change feed's `epoch`, `epoch_before` and `epoch_stopped` (above): `instance_id` (made at the first start), `setup_code` (only while no user exists), `server_name`, `tmdb_key`, `tmdb_key_ok` and `tmdb_key_checked_at` (D34, D35), `image_secret` (the secret images' keys are made with, from when the first key is made), `image_rekey` (only until the keys kept from before the secret are made anew; D83) and `image_rekeyed_at` (when they were; D90), `titles_folded` (Search index, below; D119), and `metadata_language` (the language that metadata was last fetched in, `en-US` where there is none; D120). `tmdb_key_ok` is `1` or `0`, from the last request made with the key, of the key in `meta` or of the environment's; it is written when it changes, and `tmdb_key_checked_at` with it, or at most every ten minutes otherwise. Removing the key deletes all three.
- A value that the environment sets is used as it is and is never written to `meta`.
- `tmdb_key` is stored in plain text. Whoever can read the database file can read it. The API never returns it.
- `setup_code` is made at a start without users and kept by later ones, and is deleted in the transaction that makes the first user, whichever call makes them.
- The local admin token of the subcommands is not in the database. The server keeps its hash in memory (`02-architecture.md`, section 6).
- `tokens.last_used_at` is written at most once in ten minutes for a token (P7). Otherwise every request would be a write.
- `tokens.scope` is `full` or `playback` (D62). A sign-in with a password and the first run write `full`. Claiming a pairing writes the pairing's `approved_scope`, which is `playback` unless its approver asked for `full`, and `playback` too when it is NULL. Only the exact text `full` is read as `full`: any other value is `playback`. A device that signs in again gets a new row, with the scope of the new sign-in.
- A media token is not in the database (`02-architecture.md`, section 10). It names a `tokens` row by its id and is signed over that row's `hash`, so it ends when the row is deleted, and nothing is written when one is given.
- A person's change of password that signs their other devices out deletes their other `tokens` rows in the transaction that writes the password, and with them the `pairings` rows approved as them (`approved_user_id`) that are not claimed, so that none of them gives a token afterwards (`04-api.md`, section 3.5). A claimed row stays for its hour.
- A pairing is deleted an hour after it expires or is claimed. Until then a lookup can say that the code has expired. The deleting is done when a pairing starts, and a row older than the hour answers as if it were gone already.
- **Library access** (D99). Each user has `all_libraries` (default 1) and rows in `user_libraries`. An admin (`is_admin = 1`) always sees every library; their `all_libraries` flag and `user_libraries` rows are kept while they are an admin and take effect again if admin status is removed. A non-admin with `all_libraries = 1` sees every library, including libraries added later; one with `all_libraries = 0` sees only the libraries in `user_libraries`. Watch state, My list and series preferences for a hidden library stay in the database and return if access is restored. A file's library is the library of its folder (`files.root_id` → `roots.library_id`), which may temporarily differ from its item's library while a build catches up or is held; a limited user sees a file only if its folder's library is allowed.

**Background work and the playback log**

- A task carries the library it works for, where it has one. Removing a library removes its queued work.
- An `image` task is keyed `image:<item>:<kind>` for a local file and `tmdb:<item>:<kind>` for a provider's image. A thumb's waits behind every other: it is queued with `run_after = 1` where the others have 0, and the queue takes the lowest `run_after` first, then the lowest id. Listing a season's episodes sets its thumbs' to 0.
- A `fetch` task is keyed `item:<id>`, for a film or a series. Its `payload` is `{"force":true}` for an item's refresh, which asks the provider whatever the age of what it has, and NULL otherwise.
- The Jellyfin import's task, of no library, has the `payload` `{"dry_run":true,"at":1795200000000}`, and nothing of Jellyfin's address or key: those are in the server's memory only (D115). Its done row goes like any other. One that is there at a start belongs to a run that the stop ended: it is deleted, its content overwritten with `PRAGMA secure_delete`, and the report says that the run failed.
- A `done` row stays until no row of its kind and library is queued or running. Then all of them are deleted together. Progress is counted from that: the `done` rows out of all rows.
- A `failed` row stays until it is retried or cancelled. A failed probe of a file that has changed since goes when the scan sees the change, and the file is probed afresh.
- A row left `running` by a server that stopped is queued again at the next start, and that run does not count in `attempts`. The Jellyfin import's is the exception, above.
- A probe queued again while it runs, for a file that changed meanwhile, stays queued when the run ends, and runs again.
- `play_log` has two kinds of row: starts, and failures, which have an `outcome` in `detail` (D116). It keeps the newest 1,000 starts (P7) and the newest 200 failures. Inserting a row deletes what is older of its own kind.
- A failure's row is written by the server itself: a start that failed, a `503 busy`, a fall down the encoder ladder that no report has told of, and a stream that died (`04-api.md`, section 8.7). `detail` has its `outcome`, its `reason`, ffmpeg's last lines as `error`, and the rungs that failed as `tried`. Its times are NULL, and its item is the first that plays the file. It is written after the client has its answer, and the server's stop waits for it. When a report makes the start's row of a playback that fell, in any of its streams so far, that row takes `tried`, and the failure's row is deleted in the same transaction.
- A start's `play_log` row comes from the first progress report of a playback that carries timings or stats (`04-api.md`, section 7.6). Its `mode` is the report's, so it can also be `remux` (section 7.9 there), which the comment in migration 0001 leaves out. When the session had a transcode, `server_first_byte_ms`, the encoder in `detail` and `warmed` come from the session's last stream (`05-playback.md`, section 5). `detail` keeps the user's name, the device's name and client, the item's title and the client's stats as they were, so that the row still reads the same after the device signs out or the item goes. The `stopped` report of the same session may carry the stats again: its decoder, hardware and dropped frames replace those in `detail`, each that it gives, and nothing else in the row changes (D64). A row that the log no longer keeps is left as it is. Removing a user sets `user_id` to NULL in their rows.

**Search index**

- `items_fts` rows use the item id as `rowid`. Writing an item deletes its row and inserts the new one in the same transaction.
- `aliases` holds alternative titles, one per line.
- **What goes in is folded** (D119): lower case, Latin letters without their marks, as `sort_title` is, and a query is folded the same way before it is looked up (`internal/fold`). `title` and `original_title` in `items` stay as they are shown. FTS5's own `remove_diacritics`, which its trigram tokenizer takes as `1`, is not used: tried with the SQLite that is bundled, 3.54.1, it finds `Ångström` by `angstrom` and not `Smørrebrød` by `smorre`, `Łódka` by `lodka`, `Straße` by `strasse` or `Æther` by `aether`, and `sort_title` and a short search would then fold otherwise than a long one.
- Trigram search needs three characters, counted once folded. A shorter query looks for the start of `sort_title`, of `title`, or of a row of `item_names`, which holds each item's original title and alternative titles, folded, each with its leading article and without. Its rows are written with the item's row of `items_fts`, and go with the item.
- `meta.titles_folded` is the version of the folding that the database was last folded with. A start of a server with another folds every title again, before anything reads them: `sort_title`, `items_fts`, `item_names`, and the titles of the anime files. It stamps the items whose `sort_title` changed, and no other, so a client's copy takes those with its next `/changes`. A series' alternative titles are only in the search table, which cannot be read back, so they are read from the provider's answer in `provider_cache`; a series whose answer is gone is made due for a fetch.

## 5. The change sequence

Clients keep a local copy of the library and ask "what changed since I last looked". One counter answers that.

- `meta.seq` is a counter. Every transaction that changes something a client can see takes the next value and stamps it on the rows it touched: `items.updated_seq`, `user_state.updated_seq`, `user_list.updated_seq`, `series_prefs.updated_seq`, `season_prefs.updated_seq`, `library_prefs.updated_seq`, `libraries.updated_seq`.
- An item that goes, marked gone by a build (section 4) or deleted with its folder, writes a row to `tombstones` with the transaction's value. To a client the two are the same: the id is in `deleted`. A gone item is on no page of `/changes`, and neither is a row of `user_state`, `user_list`, `series_prefs` or `season_prefs` that names one, nor is any of them counted into a page.
- An item that comes back is stamped, its tombstones are deleted, and the rows of `user_state`, `user_list`, `series_prefs` and `season_prefs` that name it are stamped with it. A client that had applied the delete receives the item again with those rows; one that had not yet read the delete never sees it leave.
- **One value is on at most 500 rows.** A transaction that stamps more, such as the first build of a large library, takes the next value for every 500 rows it stamps, counting tombstones and the rows of every table together. A page of `/changes` never splits a value, so this is what keeps a page bounded: at most its limit, or 500 rows when the limit is lower (`04-api.md`, section 5). The 500 is `db.StampBatch`.
- Within a transaction, a parent is written before its children and children are deleted before their parent. A client that applies a page before the rest of a large transaction has arrived then never holds an episode without its season.
- A client that last saw sequence S asks for items, state and tombstones above S, and names the epoch its copy is of.
- **The sequence belongs to an epoch** (`meta.epoch`; section 4). Every start of the server makes one. Within an epoch, and from an epoch into one that carries on from it, the sequence only moves forward, and S means what it meant. A client that names an epoch the server does not vouch for, or none, is told to start again from a full copy, wherever S stands (D60, D73).
- **Per-person access generation (`users.access_gen`, D99).** A person's feed carries the server's epoch, followed by `.` and their `access_gen` when that is above 0 (for example `9f2c41d07b3a6e55.3`). People whose access has never changed keep the plain epoch, so an upgrade resets nobody. A clean restart carries on across epochs with the same `.access_gen` suffix. `access_gen` rises — and a sequence value is taken so that the person's cached `ETag`s expire — whenever what a person's picked list lets them see changes, when a limited person is made an admin or an admin with a picked list is made a non-admin, and when a build moves an item from one library to another (raised for every limited person who can see the library the item left and not the one it moved into, so their local copy drops the stale card).
- A client whose S is ahead of the sequence is told to start again too.
- Tombstones older than 90 days are pruned, at start and each night before the walk at 04:00, and `meta.tombstone_floor` moves up to the highest pruned value. A client whose S is below the floor is told to start again from a full copy. The same pruning deletes the rows of `user_list` taken off and of `series_prefs`, `season_prefs` and `library_prefs` reset at or below the floor (section 4).
- A transaction may take a value and stamp no row, when what changed shows only through other rows: a user's track defaults, which a detail's `prefs` applies, or a change to a person's library access. That moves the `ETag`s (`04-api.md`, section 1).
- **Whose a change is** (D118). There is one sequence, and `/changes` uses that alone. For the `ETag`s, a transaction that took a value also writes, as its last statement, the value it ended at into one or more rows of `meta`: `seq_user_<id>` of each person, when all that it changed is theirs alone, and otherwise `seq_catalogue`. A tag is built from the catalogue's value and the person's, so a person's own changes move no other person's tags.
  - What is a person's alone is their rows of `user_state`, `user_list`, `series_prefs`, `season_prefs` and `library_prefs`, their general track default, and a change by an admin to which libraries they see. An import of several people's play states or favourites writes the row of each of them. Everything else is the catalogue's. That includes changes to a person's rows that a change to the library brings: a file that is deleted, an item that comes back or moves to another library, a library that is removed.
  - The catalogue's is the default in the code. `Tx.Seq` takes a value for the catalogue, and only a writer that calls `Tx.SeqOf` with a person's id says otherwise. A writer that forgets costs everyone one more answer in full, and never a stale one.
  - The rows are written in the transaction they speak for, so one that is rolled back leaves them as they were, and a reader never sees them ahead of the data. They are read before the data of an answer: the person's in the statement that reads their token and which libraries they see, the catalogue's next. A tag can be older than its answer, which costs a request, and is never newer.
  - They are values of the sequence, so they mean something only within its epoch, which is in the tag too. No row is 0: a database from before them needs no migration. A person's row is deleted with the person.
- An image change, a genre change, a credits change or a file change bumps the `updated_seq` of the item it belongs to. That includes a file going missing or coming back, and a probe, which changes what a card plays (`04-api.md`, section 2.1). A new episode also bumps its season and series, because their counts changed.
- **A card shows more than its own row**, and a change to what it shows stamps it. A file that goes missing, comes back or moves also stamps the season, the series and the collection of its items, whose `available` follows their files. A file purged after 30 days stamps the items that keep another version of it, whose `play.versions` is fewer, and so does a folder or a library that is removed. A series whose title changes, by a build or by a provider's answer, stamps its seasons and episodes, which show it as `series_title`. A folder removed from a library stamps the collections of the films that went. A film that joins or leaves a collection that stays stamps it too. An item that moves to another library is stamped with the rows of `user_state`, `user_list`, `series_prefs` and `season_prefs` that name it, as one that comes back is: a client that dropped its old library, and the item with it, reads them again with the item.
- A file that is deleted stamps the rows of `user_state` that name it, which it sets to no file (section 4).
- A root going away or coming back bumps its library, not the items under it.
- Removing a library writes no tombstones. `/changes` lists the libraries the signed-in user may see, and a client drops a removed or hidden library together with its items.

Taking the next value, inside the write transaction:

```sql
UPDATE meta SET value = CAST(value AS INTEGER) + 1 WHERE key = 'seq' RETURNING CAST(value AS INTEGER) AS seq;
```

There is no separate change log table. The earlier sketch had one; stamping rows needs less code and cannot grow without bound.

## 6. Queries the API is built on

Named parameters are as the server binds them.

**Gone items are left out of every one of them.** Each query below that reads `items` carries `gone_since IS NULL` for every item it reads: the item listed, the episodes counted into a series, the films counted into a collection, the episode played last and the one that follows it. It is written out in the first query and left out of the others, to keep them readable. The exceptions are the build, which reads the gone items of what it builds to take them back, and the sweep:

```sql
-- the gone items a build can take back, with the files each played
SELECT i.id, i.type, i.root_id, i.path_key, g.file_id
FROM items i LEFT JOIN gone_files g ON g.item_id = i.id
WHERE i.library_id = :library AND i.gone_since IS NOT NULL;

-- the sweep, 30 days after: the gone items that no item that is there
-- hangs on, and with each its seasons and episodes
WITH due(id) AS (
  SELECT g.id FROM items g
  WHERE g.gone_since IS NOT NULL AND g.gone_since < :before
    AND NOT EXISTS (SELECT 1 FROM items c
                    WHERE (c.parent_id = g.id OR c.series_id = g.id) AND c.gone_since IS NULL))
DELETE FROM items
WHERE id IN (SELECT id FROM due) OR parent_id IN (SELECT id FROM due) OR series_id IN (SELECT id FROM due);
```

The server reads those ids first and deletes their rows of `items_fts` with them, since the search table has no foreign key.

**A page of a library**, sorted by title, continuing after the last row of the page before:

```sql
SELECT id, type, title, sort_title, year, runtime_ms, updated_seq
FROM items
WHERE library_id = :library AND type = :type AND gone_since IS NULL
  AND (sort_title, id) > (:after_title, :after_id)
ORDER BY sort_title, id
LIMIT :limit;
```

**The same page by position**, for a grid that jumps to a letter:

```sql
SELECT id, type, title, sort_title, year, runtime_ms, updated_seq
FROM items
WHERE library_id = :library AND type = :type
ORDER BY sort_title, id
LIMIT :limit OFFSET :offset;
```

**Letters**: for a library sorted by title, which letters have titles, how many, and where each begins. `#` is everything that sorts before `a`, `~` everything that sorts after `z`.

```sql
WITH letters AS (
  SELECT CASE WHEN substr(sort_title, 1, 1) < 'a' THEN '#'
              WHEN substr(sort_title, 1, 1) > 'z' THEN '~'
              ELSE upper(substr(sort_title, 1, 1)) END AS letter,
         COUNT(*) AS n,
         MIN(sort_title) AS first
  FROM items
  WHERE library_id = :library AND type = :type
  GROUP BY letter
)
SELECT letter, n,
       COALESCE(SUM(n) OVER (ORDER BY first ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING), 0) AS starts_at
FROM letters
ORDER BY first;
```

**Continue watching**: started, not finished, most recent first.

```sql
SELECT i.id, i.type, i.title, i.series_id, i.season_number, i.episode_number,
       s.position_ms, s.last_played_at
FROM user_state s JOIN items i ON i.id = s.item_id
WHERE s.user_id = :user AND s.played = 0 AND s.position_ms > 0
ORDER BY s.last_played_at DESC
LIMIT :limit;
```

**Next up**: for each series, the first episode that is not played after the one played most recently, unless that episode is started: a series whose next episode is under Continue watching has no entry. Specials are neither the one played most recently nor what is offered.

```sql
WITH last_played AS (
  SELECT e.series_id, e.season_number AS s, e.episode_number AS n, us.last_played_at AS t,
         ROW_NUMBER() OVER (PARTITION BY e.series_id
                            ORDER BY us.last_played_at DESC, e.season_number DESC, e.episode_number DESC) AS r
  FROM user_state us JOIN items e ON e.id = us.item_id
  WHERE us.user_id = :user AND us.played = 1 AND e.type = 'episode'
    AND e.season_number > 0 AND e.episode_number IS NOT NULL
)
SELECT nx.id, nx.series_id, nx.season_number, nx.episode_number, nx.title, lp.t AS series_last_played_at
FROM last_played lp
JOIN items nx ON nx.id = (
  SELECT c.id FROM items c
  WHERE c.series_id = lp.series_id AND c.type = 'episode' AND c.season_number > 0
    AND c.episode_number IS NOT NULL AND (c.season_number, c.episode_number) > (lp.s, lp.n)
    AND NOT EXISTS (SELECT 1 FROM user_state u
                    WHERE u.user_id = :user AND u.item_id = c.id AND u.played = 1)
  ORDER BY c.season_number, c.episode_number
  LIMIT 1)
WHERE lp.r = 1
  AND NOT EXISTS (SELECT 1 FROM user_state u
                  WHERE u.user_id = :user AND u.item_id = nx.id AND u.position_ms > 0)
ORDER BY lp.t DESC
LIMIT :limit;
```

The episode chosen is the first one not played, started or not, and a started one is then left out, with its series. Continue watching shows it, so the series is in that row alone, and not in Next up with the episode after it, which would show the series twice. Only the next episode decides: one started before the episode played most recently leaves its series in Next up, which is then in both rows with a different episode in each. A started episode is one with a position above zero (`04-api.md`, section 7.6). A special (season 0) and an episode without a number (D51) are neither where Next up counts from nor what it offers: a special watched last leaves the one played most recently as it was, and a series with only a special played has no entry. Episodes marked played together share one `last_played_at`, so the latest of them in order counts as the one played most recently. A series' `resume` (`04-api.md`, section 2.2) asks the same question for one series, and answers the episode in progress where Next up leaves the series out.

**Recently added**: films and home videos as they are, episodes folded into their series. `:since` is the start of the day 30 days back (P7), so that Home's `ETag` can carry it. `:library` is 0 for every library, and then a library whose `new_on_home` is off is left out (D56); asked for by its id, it is not.

```sql
WITH libs(id) AS (SELECT id FROM libraries WHERE (:library = 0 AND new_on_home = 1) OR id = :library)
SELECT id, type, title, added_at, 0 AS new_count
FROM items WHERE type IN ('movie', 'video') AND added_at > :since AND library_id IN (SELECT id FROM libs)
UNION ALL
SELECT s.id, s.type, s.title, MAX(e.added_at) AS added_at, COUNT(*) AS new_count
FROM items e JOIN items s ON s.id = e.series_id
WHERE e.type = 'episode' AND e.added_at > :since AND e.library_id IN (SELECT id FROM libs)
GROUP BY s.id
ORDER BY added_at DESC
LIMIT :limit;
```

**Episodes of a season with the user's state:**

```sql
SELECT e.id, e.episode_number, e.episode_number_end, e.absolute_number, e.title, e.runtime_ms,
       COALESCE(s.position_ms, 0) AS position_ms, COALESCE(s.played, 0) AS played
FROM items e LEFT JOIN user_state s ON s.item_id = e.id AND s.user_id = :user
WHERE e.parent_id = :season AND e.type = 'episode'
ORDER BY COALESCE(e.episode_number, e.episode_order, 1e9), COALESCE(e.absolute_number, 0), e.sort_title, e.id;
```

An episode without a number (D51) comes after the numbered ones, or right after the whole number its decimal follows (section 4).

**Unplayed count of a series:**

```sql
SELECT COUNT(*) AS unplayed
FROM items e
WHERE e.series_id = :series AND e.type = 'episode' AND e.season_number > 0 AND e.episode_number IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM user_state s WHERE s.user_id = :user AND s.item_id = e.id AND s.played = 1);
```

Only episodes with a number are counted (`e.episode_number IS NOT NULL`, D51), as Next up steps over the others: a series whose numbered episodes are all played has none unplayed, and reads as played, with an episode without a number left in it. A series whose episodes outside the specials all lack a number has none to count, and reads as played. The count of one season is over its own episodes, all of them, without that condition: a season's Mark as played, and what it says is left in it, go by the episodes it lists.

**The files of an item**, as the detail response lists them (`04-api.md`, section 2.2): the main version, then the versions whose label is a number and a `p` or an `i`, the highest first, then the others by label, and a version's parts in order. Each file's streams and chapters are read after, by its id. A file not probed yet, or that ffprobe could not read, is not offered for playback, and is left out.

```sql
-- :resolution stands for the test that the label is a number and a p or an i:
-- length(l.label) > 1 AND lower(substr(l.label, -1)) IN ('p', 'i')
--   AND substr(l.label, 1, length(l.label) - 1) NOT GLOB '*[^0-9]*'
SELECT f.id, l.label, COALESCE(l.part, 0), f.missing_since IS NULL AND r.available = 1 AS available,
       f.container, f.size, f.duration_ms, f.bit_rate, f.attachments_bytes
FROM item_files l JOIN files f ON f.id = l.file_id JOIN roots r ON r.id = f.root_id
WHERE l.item_id = :item AND f.probe_version > 0 AND f.probe_error IS NULL
ORDER BY l.label IS NOT NULL, NOT :resolution,
         CASE WHEN :resolution THEN -CAST(substr(l.label, 1, length(l.label) - 1) AS INTEGER) END,
         lower(l.label), l.label, l.part, f.id;
```

`lower` changes the letters A to Z alone, so a label in other letters is compared as it is written.

**What a card plays** (`play`, `04-api.md`, section 2.1), a column of every card of a film, an episode or a home video: the first file in the order above, of the first version none of whose files is missing, with its first video stream and how many versions the item has. A card shows the same whoever asks, so the change feed can send it.

```sql
SELECT json_object('file_id', f.id, 'codec', v.codec, 'profile', v.profile, 'bit_depth', v.bit_depth, 'hdr', v.hdr,
         'versions', (SELECT count(DISTINCT COALESCE(m.label, '')) FROM item_files m JOIN files g ON g.id = m.file_id
                      WHERE m.item_id = i.id AND g.probe_version > 0 AND g.probe_error IS NULL))
FROM item_files l JOIN files f ON f.id = l.file_id
LEFT JOIN streams v ON v.file_id = f.id
  AND v.idx = (SELECT min(s.idx) FROM streams s WHERE s.file_id = f.id AND s.kind = 'video')
WHERE l.item_id = i.id AND f.probe_version > 0 AND f.probe_error IS NULL
ORDER BY EXISTS (SELECT 1 FROM item_files m JOIN files g ON g.id = m.file_id
                 WHERE m.item_id = i.id AND m.label IS l.label AND g.missing_since IS NOT NULL),
         -- then the order of the files above
         l.label IS NOT NULL, NOT :resolution, …, f.id
LIMIT 1;
```

A cover's picture is a stream of kind `attachment`, so the stream is the film itself. An item none of whose files is offered for playback yet has no `play`.

**The formats of each library** (`formats`, `04-api.md`, section 4.1): the first video stream of every file that counts, which the server counts by library, codec and bit depth as it reads them.

```sql
SELECT r.library_id, v.codec, v.bit_depth
FROM files f JOIN roots r ON r.id = f.root_id
JOIN streams v ON v.file_id = f.id
  AND v.idx = (SELECT min(s.idx) FROM streams s WHERE s.file_id = f.id AND s.kind = 'video')
WHERE f.kind = 'video' AND f.probe_version > 0 AND f.probe_error IS NULL AND f.missing_since IS NULL
  AND EXISTS (SELECT 1 FROM item_files l JOIN items i ON i.id = l.item_id
              WHERE l.file_id = f.id AND i.gone_since IS NULL);
```

It reads every file of every library, and is asked once for each `GET /libraries`. A `GROUP BY` would have SQLite sort a row for each file, and the memory of that sort stays with the server: in the sandbox, 20 library lists and 20 Home answers on 19,000 generated files, each with a probe written for it, left the memory outside the Go heap 2.7 to 5.3 MiB higher with a `GROUP BY`, in three runs, and from 1.2 MiB lower to 1.4 MiB higher with the count made by the server, in five. The count takes 41 to 43 ms an answer there, where the `GROUP BY` took 32 to 33 ms [5 December 2026].

**Whether an item's own files are there**, for `available` on a card. For a series the same test runs over its episodes.

```sql
SELECT EXISTS (
  SELECT 1 FROM item_files l JOIN files f ON f.id = l.file_id
  WHERE l.item_id = :item AND f.missing_since IS NULL
) AS available;
```

**My list**, newest first:

```sql
SELECT i.id, i.type, i.title, i.year, l.listed_at
FROM user_list l JOIN items i ON i.id = l.item_id
WHERE l.user_id = :user AND l.listed_at IS NOT NULL
ORDER BY l.listed_at DESC
LIMIT :limit;
```

**The collections a library should show**: those with two or more of their films in it.

```sql
SELECT x.value AS provider_collection, COUNT(*) AS films
FROM external_ids x JOIN items i ON i.id = x.item_id
WHERE x.provider = 'tmdb_collection' AND i.type = 'movie' AND i.library_id = :library
GROUP BY x.value
HAVING COUNT(*) >= 2;
```

**The films of a collection**, in order, with the user's state:

```sql
SELECT i.id, i.title, i.release_date, i.runtime_ms,
       COALESCE(s.position_ms, 0) AS position_ms, COALESCE(s.played, 0) AS played
FROM items i LEFT JOIN user_state s ON s.item_id = i.id AND s.user_id = :user
WHERE i.collection_id = :collection
ORDER BY i.release_date, i.sort_title;
```

**The credits of an item**, in the order shown:

```sql
SELECT c.ord, c.kind, c.role, c.department, c.episodes,
       p.id AS person_id, p.name, p.image_key, p.image_color
FROM credits c JOIN people p ON p.id = c.person_id
WHERE c.item_id = :item
ORDER BY c.ord;
```

**A person's titles**, newest first. Someone credited twice on one item appears once, under the credit that is shown first.

```sql
SELECT i.id, i.type, i.title, i.year, c.kind, c.role, c.episodes, MIN(c.ord) AS ord
FROM credits c JOIN items i ON i.id = c.item_id
WHERE c.person_id = :person
GROUP BY i.id
ORDER BY i.release_date DESC, i.id;
```

**Genres across every library**, with the libraries that hold each:

```sql
SELECT g.genre, COUNT(*) AS items, group_concat(DISTINCT i.library_id) AS libraries
FROM item_genres g JOIN items i ON i.id = g.item_id
WHERE i.type IN ('movie','series')
GROUP BY g.genre
ORDER BY g.genre;
```

**Series with an unplayed episode**, for a shows library's `unplayed`:

```sql
SELECT COUNT(DISTINCT e.series_id) AS unplayed
FROM items e
WHERE e.library_id = :library AND e.type = 'episode' AND e.season_number > 0 AND e.episode_number IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM user_state s WHERE s.user_id = :user AND s.item_id = e.id AND s.played = 1);
```

**Search.** The query text is wrapped in double quotes by the server, so user input is matched as a phrase and never parsed as FTS syntax.

```sql
SELECT i.id, i.type, i.title, i.year
FROM items_fts f JOIN items i ON i.id = f.rowid
WHERE items_fts MATCH :q AND i.type IN (:types)  -- the call's `types`: 'movie','series','video' unless it names others
ORDER BY rank, i.sort_title, i.id
LIMIT :limit;
```

A query of one or two characters does not use the index: it matches the start of `title` or `sort_title` with `LIKE`, or the start of a name in `item_names`, which has an index for it. Items found by their own title come first, then by `sort_title` (`04-api.md`, section 4.5).

**What changed since a sequence**: one read for each kind of row. `series_prefs`, `season_prefs`, `library_prefs` and `libraries` are read the same way.

```sql
SELECT id, type, title, updated_seq FROM items WHERE updated_seq > :since AND gone_since IS NULL ORDER BY updated_seq LIMIT :limit;
```

```sql
SELECT item_id, position_ms, played, play_count, last_played_at, file_id, updated_seq
FROM user_state WHERE user_id = :user AND updated_seq > :since
  AND item_id NOT IN (SELECT id FROM items WHERE gone_since IS NOT NULL)  -- an item that is gone takes its rows out of the feed
ORDER BY updated_seq LIMIT :limit;
```

```sql
SELECT item_id, listed_at, updated_seq
FROM user_list WHERE user_id = :user AND updated_seq > :since
  AND item_id NOT IN (SELECT id FROM items WHERE gone_since IS NOT NULL)  -- an item that is gone takes its rows out of the feed
ORDER BY updated_seq LIMIT :limit;
```

```sql
SELECT seq, item_id FROM tombstones WHERE seq > :since ORDER BY seq LIMIT :limit;
```

A page from 0 also counts what the copy will hold, in the same read, for the first sync's `total`:

```sql
SELECT count(*) FROM items WHERE gone_since IS NULL;
```

**The scanner's comparison set** for one root:

```sql
SELECT id, rel_path, size, mtime_ns, missing_since FROM files WHERE root_id = :root;
```

**Progress of background work**, one row for each kind and library:

```sql
SELECT kind, library_id,
       SUM(state = 'done') AS done, COUNT(*) AS total,
       SUM(state = 'failed') AS failed, SUM(state = 'running') AS running,
       MIN(created_at) AS since
FROM tasks
GROUP BY kind, library_id;
```

**Trimming the playback log** after a start was added, to its newest 1,000 starts. After a failure the condition is `= 1`, and the number 200:

```sql
DELETE FROM play_log WHERE id IN (SELECT id FROM play_log
  WHERE (json_extract(detail, '$.outcome') IS NOT NULL) = 0 ORDER BY id DESC LIMIT -1 OFFSET 1000);
```

## 7. Migrations

- Numbered SQL files in the binary (`embed`). `meta.schema_version` records the last one applied.
- At start the server applies what is missing, each file in its own transaction, and refuses to start on a database newer than itself.
- A merged migration is never edited, not even a comment in it. A database made with it may exist anywhere, and the server never applies a migration twice, so an edit would go unnoticed where it has run. A change to the schema is a new migration. A test holds every merged migration to the SHA-256 it was merged with, and a new migration adds its own in the pull request that adds it.
- A migration never rewrites watch state in a way that cannot be reversed from a backup. A backup is the whole database file (D65), made before every migration, once a night, and when an admin asks. It goes into `backup/` in the data directory (`02-architecture.md`, section 7):
  - **Before a migration.** At start, before the first pending migration, whatever it does, and only for a database that held a schema already. A new database is not copied. One copy covers every migration of that start. A migration that only adds a column is copied too: the server refuses a database newer than itself, so after an update that only added a column there would be no way back to the release before without the copy.
  - **Nightly.** As the night's work begins, at 04:00 local time, before the walk and before the cleanup of section 5 deletes anything. At the server's start too, but only when the newest nightly copy is over 20 hours old, so that a server that restarts, or one that is off at 04:00, still gets a copy a day, and a restart loop does not push the week's copies out. A copy dated after now, made while the clock was ahead, does not count (D89). It waits at the playback gate (`02-architecture.md`, section 5), as the rest of the background work does. `RUNNEL_NIGHTLY_BACKUP=off` turns it off (`02-architecture.md`, section 6); the other two do not depend on it.
  - **On request.** `runnel backup` and `POST /admin/backup` (`04-api.md`, section 8.9) make one at once and answer its path and size.
  - **How.** `VACUUM INTO`, which writes a consistent snapshot of the database into a new file [checked: SQLite's page on VACUUM, 27 November 2026]. It only reads the database, unlike a plain `VACUUM` (the same page), and with a write-ahead log readers and the writer do not wait for each other (SQLite's page on write-ahead logging, 1 January 2027). So a copy takes no write lock: sign-ins, watch reports and scans go on while it is written, read back and synced, and what they write meanwhile is not in it. It runs on a connection of its own, since on a reader's SQLite answers "attempt to write a readonly database" [run in a development sandbox, 4 December 2026]. Run there on 1 January 2027, with a write every millisecond: during a copy of a database of 1.7 GB, which took 2.9 s, the slowest of some 2,100 writes took 6 ms; with the write lock held, one waited 2.7 s. One copy is made at a time, and a stop waits for it or ends it. What is left: a copy uses the disk that the writes use, which a slow disk shows, and the write-ahead log cannot start over until the snapshot is written, so it grows by what is written meanwhile, for which the room below is meant. It is written as `….partial`, readable by the server's own user only, synced, and renamed once complete, so a copy cut short by a crash or a power loss is never taken for a backup. Partial files left by an earlier start are deleted.
  - **Checked** (D93). Before the rename, the copy is opened and given to `PRAGMA quick_check`, which reads every page and row and leaves out only the comparison of the indexes with their tables. A copy that does not pass is deleted and counts as not made: the copies there are stay, the failure is logged, and a migration whose copy fails does not run. After a nightly copy fails, `GET /admin/stats` says so, and Overview shows it, until a copy is made (`04-api.md`, section 8.7).
  - **What is in it: all of it.** Run in a development sandbox on 4 December 2026, on a database at schema 9 with gaps in the ids of its tables and in the search index, and with a write that was only in the write-ahead log: the copy had the same 65 entries in its schema, the same rows in all 23 tables (read with their rowids), the search index (the same search found the same rowid), and the write from the log, and its integrity check passed. Put in place of `runnel.db`, it opened as the server's own database, with its people. A copy of a database of 50 to 750 MB took 0.1 to 2.7 s there, with the files in the page cache. The databases of section 8 are far smaller. The call of `04-api.md`, section 8.9 answers when the copy is done, and has ten minutes (`02-architecture.md`, section 9); a copy that needs longer is cut short, and the call fails.
  - **Its name**: `backup/runnel-schema<N>-<YYYYMMDD-HHMMSS>.db` before a migration, `…-requested.db` when asked for, `…-nightly.db` for the night: `N` is the schema version it holds and the time is in UTC. A copy is an ordinary database: copied back over `runnel.db` with the server stopped, and with the `-wal` and `-shm` files removed, it is the server as it was then, and a release that knows schema `N` opens it.
  - **Putting one back.** Stop the server, copy the file over `runnel.db`, remove `runnel.db-wal` and `runnel.db-shm`, and start the server. What comes back is the server as it was when the copy was made, under the same instance id: its people, its settings and its watch state as they were. A device that signed in after the copy was made signs in again, since its token is not in it. The other way round too: a device signed out since is signed in again, and a password changed since is the old one again. After putting a copy back, look at the list of devices, sign out what should not be there, and change again what was changed. The change sequence and the counters that ids are given from go back too. The server sees that by itself, counts ids on from the time (section 4; D92), and nothing else is to be done. A copy made each night or on request is made while the server runs, so it holds no record of a clean stop, and the start's epoch carries on from none, which the log says (section 4). Every app then drops its copy of the library and fetches it again when it next syncs, and no page a browser kept is answered `304` (`04-api.md`, sections 1 and 5). A copy made before a migration is made before the start's epoch is, of the database as the stop before left it: put back, it carries on from the epoch that stopped there, so an app that has synced since the copy starts again and one that has not is carried on [a test]. Without the epoch an app would keep what was changed after the copy was made, and, after a power cut or a copy put back, rows it does not know are gone [each of these is a test: a copy made by `runnel backup`, put back this way, with the sequence taken past what an app had seen; a library made after the copy was put back had the sequence value of one made before and lost, and not its id]. A whole data directory put back from a copy of it needs nothing more either, and nor does a file system set back to a snapshot, or a machine set back to a snapshot of its disks alone or to one taken while it was shut down. The server starts on what was put back, and an app that synced after the copy was made starts again. One that did not is carried on when the copy was made with the server stopped, and starts again too when it was made while the server ran (section 4). **A machine set back to a snapshot that holds its memory is the exception, and does need something.** The server that runs afterwards is the one that ran when the snapshot was taken. It makes no start, so nothing tells an app that synced after the snapshot, or a browser that kept a page (section 4). As soon as the machine is back, end that server with SIGKILL, and do not stop it, then start it if nothing has. A kill loses no commit (section 4), the start finds no record of a stop, and every app starts again. A stop would be recorded, and the start after it could carry such an app on. Under the unit of `02-architecture.md`, section 11, `systemctl kill --signal=KILL runnel` sends the signal [the command and its option are in the help of systemd 255; it was not run under systemd, and nor was whether the unit's `Restart=on-failure` then starts the server by itself: untested]. A database that its server closed, moved to another directory or machine, carries on there [a test].
  - **How many.** Of each kind, a few: the newest three asked for, the newest seven nightly, and of those made before a migration the newest of each schema version, for the three highest versions (D89). A start that fails part way through its migrations and is made again copies the database each time, and those copies do not push out the one the release before can open. The others are deleted after a new copy is made, and the copy just made never is, whatever time the clock gave it. The kinds are counted apart, so that a week of nightly copies never pushes out the copy a migration made, which is the way back to the release before.
  - **Without room.** A copy needs the database's size free in the data directory, and as much again for what the server does meanwhile. Before a migration, without it, or when the copy cannot be written, the server refuses to start, says how much room it needs and where, and changes nothing. A nightly copy that cannot be made is logged as an error, and the server goes on. One asked for answers `507` with `no_room` (`04-api.md`, section 9).
- **A migration that rebuilds a table that others point at** follows SQLite's procedure for it [checked: SQLite's page on ALTER TABLE, section "Making Other Kinds Of Table Schema Changes", 27 November 2026]. Foreign keys are turned off first, on the writing connection and outside any transaction, since the pragma does nothing inside one. Then, in one transaction: the new table is made under a new name, filled from the old, the old one dropped, the new one renamed to the old name, and its indexes made again; `PRAGMA foreign_key_check` must find nothing, or the transaction is rolled back and the server does not start. Then foreign keys are turned on again. With them on, dropping `items` would delete every row that points at it, watch state among them. Since SQLite 3.26.0 a renamed table's foreign key references are always rewritten, so a table that others point at is never renamed out of the way first: that is the order the procedure warns against.
- Anything derived from the media or from providers (`files`, `streams`, `chapters`, `items`, `images`, `people`, `credits`, `provider_cache`) can be rebuilt by a rescan. Only `users`, `tokens`, `user_state`, `user_list`, `series_prefs`, `season_prefs`, `library_prefs`, `overrides` and the settings in `meta` are irreplaceable. A backup is still the whole file, not those tables: `user_state`, `user_list`, `series_prefs` and `season_prefs` point at item ids, and a rescan gives out new ones, so the irreplaceable tables alone would restore nothing. A smaller export, if one is wanted later, has to carry each item's path key and provider ids beside its state.

## 8. Sizes to expect

- A test database with 14,720 file rows and nothing else was 3.1 MB.
- A prototype with 10,741 items, 10,491 files and 52,455 stream rows was 9.6 MB.
- People and credits, on synthetic rows: 30,000 people and 78,360 credits (3,300 films and 240 series with 22 to 24 credits each) added 9.2 MB to the file. Reading one item's credits took 0.04 ms. How many different people a real library credits is not known, so the 30,000 is an assumption.
- The provider cache, on generated answers in TMDB's shape, gzip-compressed: the 2,400 answers for 2,000 films and 100 series with 300 seasons, beside 5,000 files and their items, made a database of 15.8 MB (development sandbox, 27 November 2026); with their credits stored, about 84,000 rows, 20.3 MiB (28 November 2026). How large real answers are is not measured.
- The anime profile's two files, read into an empty database: 146,020 titles and 8,475 mapping entries, from the files as published on 28 November 2026, made 7.6 MiB; files of the same size with invented titles, 174,180 titles and 7,104 entries, 8.2 MiB (development sandbox).
- The image cache and the sidecar cache are files on disk, not rows. See `02-architecture.md`.
