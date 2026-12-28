-- SPDX-License-Identifier: GPL-3.0-or-later
--
-- Migration 0017: per-person library access (docs/08-decisions.md, D99;
-- docs/03-data-model.md, sections 3 and 4). Existing users keep access to
-- all libraries (all_libraries = 1) and access_gen = 0 so no local copy
-- is reset on upgrade.

ALTER TABLE users ADD COLUMN all_libraries INTEGER NOT NULL DEFAULT 1;
ALTER TABLE users ADD COLUMN access_gen    INTEGER NOT NULL DEFAULT 0;

CREATE TABLE user_libraries (
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  library_id INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
  PRIMARY KEY (user_id, library_id)
) WITHOUT ROWID;
