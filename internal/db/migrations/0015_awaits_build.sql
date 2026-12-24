-- SPDX-License-Identifier: GPL-3.0-or-later
--
-- Migration 0015: a film or a series whose match was changed by hand is not
-- searched for or fetched until a build has titled it from its names again
-- (D86; docs/06-library-and-metadata.md, section 6.1). A column that may be
-- NULL is added in place: nothing is rebuilt.

ALTER TABLE items ADD COLUMN awaits_build INTEGER;  -- 1 until a build has read the item after its match changed
