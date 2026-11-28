-- SPDX-License-Identifier: GPL-3.0-or-later
--
-- Migration 0007: the two files of the anime profile, which the server
-- downloads only after an admin agrees (docs/06-library-and-metadata.md,
-- sections 6.4 and 6.5; D54): anime-offline-database's titles and
-- synonyms of titles AniDB has, and Anime-Lists' mapping from AniDB to
-- TMDB. A file's rows are written under a new generation, which replaces
-- the old one only once the whole file is read. New tables only: nothing
-- is rebuilt.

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
