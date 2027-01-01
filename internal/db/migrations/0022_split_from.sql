-- SPDX-License-Identifier: GPL-3.0-or-later
--
-- Migration 0022: which film or series a new one was split from
-- (docs/08-decisions.md, D124; docs/06-library-and-metadata.md, section
-- 5), so that one that is moved in parts takes its new folder once the
-- last of its files is there. It is no foreign key: an id is not given
-- again, and one that names nothing says nothing. Clients are not sent it.
-- The index finds what was split from a title that gives its folder up, or
-- goes, which is asked for every title whose folder another one takes.

ALTER TABLE items ADD COLUMN split_from INTEGER;  -- a film's or a series': the title whose files it was made of
CREATE INDEX items_split_from ON items(split_from) WHERE split_from IS NOT NULL;
