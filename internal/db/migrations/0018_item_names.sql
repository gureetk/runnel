-- SPDX-License-Identifier: GPL-3.0-or-later
--
-- Migration 0018: the other names of an item, its original title and a
-- series' alternative titles, each folded as titles are searched (D119;
-- docs/03-data-model.md, section 4, Search index), so that a search of one
-- or two letters finds them by their start. The first start after it fills
-- the table (db.FoldTitles).

CREATE TABLE item_names (
  item_id INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
  name    TEXT NOT NULL,
  PRIMARY KEY (item_id, name)
) WITHOUT ROWID;
CREATE INDEX item_names_name ON item_names(name);
