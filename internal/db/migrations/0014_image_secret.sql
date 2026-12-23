-- SPDX-License-Identifier: GPL-3.0-or-later
--
-- Migration 0014: an image's key is made with a secret of the server's
-- (D83). The keys of the images kept were made without one. This asks the
-- server to make them anew as it next starts, since their files are named
-- by them; a database that holds no image asks nothing.

INSERT INTO meta (key, value)
SELECT 'image_rekey', '1'
 WHERE EXISTS (SELECT 1 FROM images) OR EXISTS (SELECT 1 FROM people WHERE image_key IS NOT NULL);
