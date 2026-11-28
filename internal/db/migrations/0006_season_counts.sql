-- SPDX-License-Identifier: GPL-3.0-or-later
--
-- Migration 0006: how many episodes each of a series' seasons holds at
-- the provider, which its details say, so that a series numbered in one
-- running count is mapped to the provider's seasons by counting
-- (docs/06-library-and-metadata.md, section 6.5; docs/03-data-model.md,
-- section 3). A column without a constraint is added in place: nothing is
-- rebuilt.

ALTER TABLE items ADD COLUMN season_counts TEXT;  -- series: JSON [[season, episodes], ...] for seasons 1 and up, in order; NULL until fetched
