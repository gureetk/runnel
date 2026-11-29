-- SPDX-License-Identifier: GPL-3.0-or-later
--
-- Migration 0009: an admin's setting that keeps a library's new items off
-- Home's Recently added when Home is asked for every library (D56;
-- docs/03-data-model.md, section 3). Every library has it on, as before. A
-- column with a default and a constraint of its own is added in place:
-- nothing is rebuilt.

ALTER TABLE libraries ADD COLUMN new_on_home INTEGER NOT NULL DEFAULT 1 CHECK (new_on_home IN (0, 1));
