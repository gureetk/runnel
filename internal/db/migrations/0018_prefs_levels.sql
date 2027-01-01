-- SPDX-License-Identifier: GPL-3.0-or-later
--
-- Migration 0018: a track choice for a season and a person's own default
-- for a library (docs/08-decisions.md, D110; docs/03-data-model.md,
-- sections 3 and 4), beside the series' choice in series_prefs and the
-- person's general default in users. The columns are those of
-- series_prefs, in both tables, and a row with sub_mode NULL is a reset.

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
