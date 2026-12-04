-- SPDX-License-Identifier: GPL-3.0-or-later
--
-- Migration 0011: what the second version of the probe keeps
-- (docs/06-library-and-metadata.md, section 3; docs/03-data-model.md,
-- section 3): a file's start time; a video stream's rotation, field order,
-- transfer, Dolby Vision record and HDR10+; and whether a stream is a
-- commentary, in the original language, or dubbed. The probe's version is
-- raised with it, so every file is probed again once; until then these
-- columns hold NULL or 0. Columns without a constraint, or NOT NULL with
-- a default, are added in place: nothing is rebuilt.

ALTER TABLE files ADD COLUMN start_ms INTEGER;                     -- the container's start time, which may be below 0; NULL when 0 or not known

ALTER TABLE streams ADD COLUMN is_comment INTEGER NOT NULL DEFAULT 0;
ALTER TABLE streams ADD COLUMN is_original INTEGER NOT NULL DEFAULT 0;
ALTER TABLE streams ADD COLUMN is_dub INTEGER NOT NULL DEFAULT 0;
ALTER TABLE streams ADD COLUMN rotation INTEGER;                   -- video: whole degrees, clockwise, 1 to 359, to show it upright; NULL for none
ALTER TABLE streams ADD COLUMN field_order TEXT;                   -- video: 'tt','bb','tb','bt' when interlaced; NULL when progressive or not known
ALTER TABLE streams ADD COLUMN transfer TEXT;                      -- video: 'pq','hlg' or NULL; for Dolby Vision, the base layer's
ALTER TABLE streams ADD COLUMN dv_profile INTEGER;                 -- video: the Dolby Vision record's profile; NULL without one
ALTER TABLE streams ADD COLUMN dv_compat INTEGER;                  -- video: its dv_bl_signal_compatibility_id; NULL without one
ALTER TABLE streams ADD COLUMN hdr10plus INTEGER NOT NULL DEFAULT 0;  -- video: 1 when the first frame carries HDR10+ metadata
