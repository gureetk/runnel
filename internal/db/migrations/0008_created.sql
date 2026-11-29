-- SPDX-License-Identifier: GPL-3.0-or-later
--
-- Migration 0008: when a video was recorded, as its container says, which
-- dates a home video (D49; docs/06-library-and-metadata.md, section 4.11;
-- docs/03-data-model.md, section 3). A column without a constraint is
-- added in place: nothing is rebuilt.

ALTER TABLE files ADD COLUMN created_at INTEGER;  -- the container's creation_time, ms since 1970 UTC; NULL when it gives none
