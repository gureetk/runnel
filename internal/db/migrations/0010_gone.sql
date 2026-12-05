-- SPDX-License-Identifier: GPL-3.0-or-later
--
-- Migration 0010: a build never deletes an item (D59;
-- docs/03-data-model.md, sections 3 and 4). An item that no file makes
-- any more is marked gone and keeps its row, and what hangs on it, for
-- 30 days; a build that would make many items go at once is held on its
-- library for an admin. Columns without a constraint are added in place,
-- an index is made again and a table is new: nothing is rebuilt.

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
