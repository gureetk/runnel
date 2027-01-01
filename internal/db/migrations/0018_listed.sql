-- SPDX-License-Identifier: GPL-3.0-or-later
--
-- Migration 0018: whether the metadata provider lists an episode
-- (docs/06-library-and-metadata.md, sections 6.3 and 6.8;
-- docs/03-data-model.md, sections 3 and 4). A column that may be NULL is
-- added in place: nothing is rebuilt.
--
-- An episode that was fetched and took something of the provider's is
-- listed. One that took nothing, and is titled by its number still, may
-- not be: it stays NULL, and its series is read again at the next start,
-- from the answers kept in provider_cache while they are young enough.

ALTER TABLE items ADD COLUMN listed INTEGER;  -- an episode's: 1 the provider lists it, 0 it does not, -1 it does not and an admin left it so; NULL not looked for yet

UPDATE items SET listed = 1
WHERE type = 'episode' AND episode_number IS NOT NULL AND refreshed_at IS NOT NULL
  AND NOT (overview IS NULL AND release_date IS NULL AND runtime_ms IS NULL AND rating IS NULL
    AND title IN ('Episode ' || episode_number, 'Episode ' || COALESCE(absolute_number, episode_number),
      'Episodes ' || episode_number || '–' || COALESCE(episode_number_end, episode_number)));
