-- SPDX-License-Identifier: GPL-3.0-or-later
--
-- Migration 0020: the watch state that names a file, found by the file
-- (docs/03-data-model.md, sections 3 and 4). A file that is deleted is
-- taken off it. Without an index every row of watch state is read for
-- every file, and a folder of many files that is taken out of a library
-- outlasts the call that asks for it.

CREATE INDEX user_state_file ON user_state(file_id) WHERE file_id IS NOT NULL;
