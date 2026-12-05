-- SPDX-License-Identifier: GPL-3.0-or-later
--
-- Migration 0014: a track choice remembers more than a language
-- (docs/03-data-model.md, sections 3 and 4; docs/04-api.md, section 7.8).
-- A series' choice, and a person's defaults, gain the chosen audio track's
-- title and channels and the chosen subtitle track's title and forced flag,
-- by which a client tells two tracks of one language apart. A row that is
-- there keeps NULL in all four: it was made of languages, and reads so.
-- Columns without a constraint are added in place: nothing is rebuilt.

ALTER TABLE series_prefs ADD COLUMN audio_title    TEXT;     -- the audio track's title; NULL when not recorded
ALTER TABLE series_prefs ADD COLUMN audio_channels INTEGER;  -- its channel count, 1 or more; NULL when not recorded
ALTER TABLE series_prefs ADD COLUMN sub_title      TEXT;     -- the subtitle track's title; NULL when not recorded
ALTER TABLE series_prefs ADD COLUMN sub_forced     INTEGER;  -- 1 or 0 for the subtitle track's forced flag; NULL when not recorded

ALTER TABLE users ADD COLUMN audio_title    TEXT;
ALTER TABLE users ADD COLUMN audio_channels INTEGER;
ALTER TABLE users ADD COLUMN sub_title      TEXT;
ALTER TABLE users ADD COLUMN sub_forced     INTEGER;
