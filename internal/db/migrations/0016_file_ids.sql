-- SPDX-License-Identifier: GPL-3.0-or-later
--
-- Migration 0016: a file's id is never given again (docs/03-data-model.md,
-- section 4). The counter starts at the highest id there is.

INSERT INTO meta (key, value) SELECT 'last_file_id', COALESCE(max(id), 0) FROM files;
