// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"encoding/json"
	"fmt"
)

// FrameWanted is a home video that wants a frame of its file for its
// thumb (D49; docs/06-library-and-metadata.md, section 8): its file is
// probed and holds a video stream, and the video has no local thumb.
// FrameKey and FrameWidths are those of the frame it has of its file as
// it is now, if any.
type FrameWanted struct {
	ItemID, LibraryID, RootID, FileID int64
	Path, Fingerprint                 string // the file's path below its root
	DurationMS                        int64
	FrameKey                          string
	FrameWidths                       []int
}

// FramesWanted lists the home videos that want a frame: those of a root,
// or of every root with rootID 0, and of one file, or of every file with
// fileID 0.
func (d *DB) FramesWanted(ctx context.Context, rootID, fileID int64) ([]FrameWanted, error) {
	rows, err := d.r.QueryContext(ctx, `SELECT i.id, i.library_id, f.root_id, f.id, f.rel_path, f.fingerprint,
		  COALESCE(f.duration_ms, 0), COALESCE(im.key, ''), COALESCE(im.widths, '[]')
		FROM items i JOIN item_files l ON l.item_id = i.id JOIN files f ON f.id = l.file_id
		LEFT JOIN images im ON im.item_id = i.id AND im.kind = 'thumb' AND im.source = 'frame' AND im.source_ref = f.fingerprint
		WHERE i.type = 'video' AND i.gone_since IS NULL AND (?1 = 0 OR f.root_id = ?1) AND (?2 = 0 OR f.id = ?2)
		  AND f.fingerprint IS NOT NULL AND f.probe_version > 0 AND f.probe_error IS NULL AND f.missing_since IS NULL
		  AND EXISTS (SELECT 1 FROM streams s WHERE s.file_id = f.id AND s.kind = 'video')
		  AND NOT EXISTS (SELECT 1 FROM images x WHERE x.item_id = i.id AND x.kind = 'thumb' AND x.source = 'local')
		ORDER BY i.id`, rootID, fileID)
	if err != nil {
		return nil, fmt.Errorf("db: read the videos that want a frame: %w", err)
	}
	defer rows.Close()
	var out []FrameWanted
	for rows.Next() {
		var w FrameWanted
		var widths string
		if err := rows.Scan(&w.ItemID, &w.LibraryID, &w.RootID, &w.FileID, &w.Path, &w.Fingerprint, &w.DurationMS,
			&w.FrameKey, &widths); err != nil {
			return nil, fmt.Errorf("db: read the videos that want a frame: %w", err)
		}
		json.Unmarshal([]byte(widths), &w.FrameWidths)
		out = append(out, w)
	}
	return out, rows.Err()
}
