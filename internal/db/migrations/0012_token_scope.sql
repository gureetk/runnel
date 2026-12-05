-- SPDX-License-Identifier: GPL-3.0-or-later
--
-- Migration 0012: a token has a scope, and a pairing keeps the scope its
-- approver gave (D62; docs/03-data-model.md, sections 3 and 4). A column
-- that is added names the smaller scope as its default, so that a row
-- written without one can do less and never more; the tokens there are
-- before it are then made full, as they were. Columns without a
-- constraint, or NOT NULL with a default, are added in place: nothing is
-- rebuilt.

ALTER TABLE tokens ADD COLUMN scope TEXT NOT NULL DEFAULT 'playback';  -- 'full' or 'playback'; any other value is read as 'playback'
UPDATE tokens SET scope = 'full';                                     -- a token made before this migration keeps what it could do

ALTER TABLE pairings ADD COLUMN approved_scope TEXT;                   -- the scope the approver gave, 'full' or 'playback'; NULL until approved, and read as 'playback'
