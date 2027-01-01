// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
)

// PlayLogKeep is how many starts the playback log keeps (P7), and
// PlayFailuresKeep how many failures: each kind pushes out only its own, so
// that failures never take the place of the starts that the speed goals are
// read from (D116).
const (
	PlayLogKeep      = 1000
	PlayFailuresKeep = 200
)

// What a row of the playback log that is not a start tells
// (docs/04-api.md, section 8.7). A start's outcome is "".
const (
	PlayFailed = "start_failed" // ffmpeg gave no output
	PlayBusy   = "busy"         // no transcode could be let in
	PlayFell   = "fell_back"    // streamed from a lower rung, and no report came
	PlayDied   = "died"         // ffmpeg failed while the stream ran
)

// TriedRung is a rung of the encoder ladder that gave no output, and the
// last of what its ffmpeg said.
type TriedRung struct {
	Decode  string `json:"decode,omitempty"`
	Encoder string `json:"encoder"`
	Error   string `json:"error"`
}

// PlayStart is what the first progress report of a playback tells about
// its start (docs/04-api.md, section 7.6). Its client's stats can be
// replaced by those of the report that ends it (PlayStats). With an Outcome
// it is a failure, which the server tells itself.
type PlayStart struct {
	At                  int64
	UserID, TokenID     int64
	ItemID, FileID      int64
	Mode                string
	Warmed              bool
	LoadedMS, PlayingMS *int64 // Play pressed to the file loaded, and to the first frame
	Decoder             string
	Hardware            *bool
	DroppedFrames       *int64
	// A transcode's request to its first byte sent, and its encoder.
	ServerFirstByteMS *int64
	Encoder           string
	// Tried are the rungs that failed before this stream's, or all of them
	// for a start that failed.
	Tried []TriedRung
	// Outcome is a failure's kind, Reason why, and Error ffmpeg's last
	// lines. ItemID is then 0, and is found by the file.
	Outcome, Reason, Error string
	// InPlaceOf is the PlayFell row that told of this start before its
	// report came, which goes: a playback has one row. 0 is none.
	InPlaceOf int64
}

// playDetail is the snapshot a row of the start-time log keeps, so that it
// reads the same after the device signs out or the item goes
// (docs/03-data-model.md, section 4).
type playDetail struct {
	User          string `json:"user,omitempty"`
	Device        string `json:"device,omitempty"`
	Client        string `json:"client,omitempty"`
	Title         string `json:"title,omitempty"`
	Decoder       string `json:"decoder,omitempty"`
	Hardware      *bool  `json:"hardware,omitempty"`
	DroppedFrames *int64 `json:"dropped_frames,omitempty"`
	Encoder       string `json:"encoder,omitempty"`

	Tried   []TriedRung `json:"tried,omitempty"`
	Outcome string      `json:"outcome,omitempty"`
	Reason  string      `json:"reason,omitempty"`
	Error   string      `json:"error,omitempty"`
}

// LogPlay writes a row of the playback log, keeps the newest of its kind
// (PlayLogKeep starts, PlayFailuresKeep failures), and returns the row's id.
func (d *DB) LogPlay(ctx context.Context, p PlayStart) (int64, error) {
	var id int64
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		detail := playDetail{Decoder: p.Decoder, Hardware: p.Hardware, DroppedFrames: p.DroppedFrames, Encoder: p.Encoder,
			Tried: p.Tried, Outcome: p.Outcome, Reason: p.Reason, Error: p.Error}
		if p.ItemID == 0 {
			err := tx.tx.QueryRowContext(ctx, `SELECT item_id FROM item_files WHERE file_id = ? ORDER BY item_id LIMIT 1`, p.FileID).Scan(&p.ItemID)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		var user, device, client sql.NullString
		if err := tx.tx.QueryRowContext(ctx, `SELECT (SELECT name FROM users WHERE id = ?),
			  (SELECT device_name FROM tokens WHERE id = ?), (SELECT client FROM tokens WHERE id = ?)`,
			p.UserID, p.TokenID, p.TokenID).Scan(&user, &device, &client); err != nil {
			return err
		}
		detail.User, detail.Device, detail.Client = user.String, device.String, client.String
		var typ, title string
		var series sql.NullString
		var season, episode, end sql.NullInt64
		err := tx.tx.QueryRowContext(ctx, `SELECT i.type, i.title, s.title, i.season_number, i.episode_number, i.episode_number_end
			FROM items i LEFT JOIN items s ON s.id = i.series_id WHERE i.id = ? AND i.gone_since IS NULL`, p.ItemID).
			Scan(&typ, &title, &series, &season, &episode, &end)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		case typ == "episode":
			detail.Title = loggedEpisode(series.String, title, season, episode, end)
		default:
			detail.Title = title
		}
		js, err := json.Marshal(detail)
		if err != nil {
			return err
		}
		res, err := tx.tx.ExecContext(ctx, `INSERT INTO play_log
			  (at, user_id, item_id, file_id, mode, warmed, server_first_byte_ms, client_loaded_ms, client_playing_ms, detail)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			p.At, p.UserID, nullInt(p.ItemID), p.FileID, p.Mode, p.Warmed, p.ServerFirstByteMS, p.LoadedMS, p.PlayingMS, string(js))
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		keep := PlayLogKeep
		if p.Outcome != "" {
			keep = PlayFailuresKeep
		}
		_, err = tx.tx.ExecContext(ctx, `DELETE FROM play_log WHERE id = ? OR id IN (SELECT id FROM play_log
			  WHERE (json_extract(detail, '$.outcome') IS NOT NULL) = ? ORDER BY id DESC LIMIT -1 OFFSET ?)`,
			p.InPlaceOf, p.Outcome != "", keep)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("db: log a playback's start: %w", err)
	}
	return id, nil
}

// PlayStats is what a playback's client says of it as it ends: its
// decoder, whether that is hardware, and the frames it dropped. A field
// that is empty or nil was not said.
type PlayStats struct {
	Decoder       string
	Hardware      *bool
	DroppedFrames *int64
}

// SetPlayStats replaces, in a row of the start-time log, what its client
// said of its decoder and its dropped frames with what it said as the
// playback ended (D64). What the end did not say stays as the start said
// it. A row that the log no longer keeps is left alone.
func (d *DB) SetPlayStats(ctx context.Context, id int64, st PlayStats) error {
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		var js sql.NullString
		err := tx.tx.QueryRowContext(ctx, `SELECT detail FROM play_log WHERE id = ?`, id).Scan(&js)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var detail playDetail
		if js.String != "" {
			if err := json.Unmarshal([]byte(js.String), &detail); err != nil {
				return err
			}
		}
		if st.Decoder != "" {
			detail.Decoder = st.Decoder
		}
		if st.Hardware != nil {
			detail.Hardware = st.Hardware
		}
		if st.DroppedFrames != nil {
			detail.DroppedFrames = st.DroppedFrames
		}
		out, err := json.Marshal(detail)
		if err != nil {
			return err
		}
		if string(out) == js.String {
			return nil
		}
		_, err = tx.tx.ExecContext(ctx, `UPDATE play_log SET detail = ? WHERE id = ?`, string(out), id)
		return err
	})
	if err != nil {
		return fmt.Errorf("db: keep a playback's stats at its end: %w", err)
	}
	return nil
}

// PlayRow is a row of the start-time log, with its snapshot.
type PlayRow struct {
	ID                int64
	At                int64
	UserID            int64
	ItemID, FileID    int64
	Mode              string
	Warmed            bool
	ServerFirstByteMS *int64
	LoadedMS          *int64
	PlayingMS         *int64
	User, Device      string
	Client, Title     string
	Decoder           string
	Hardware          *bool
	DroppedFrames     *int64
	Encoder           string
	Tried             []TriedRung
	Outcome           string // "" for a start
	Reason, Error     string
}

// PlayLog reads the start-time log, newest first: at most limit rows with
// an id below before, or from the newest when before is 0.
func (d *DB) PlayLog(ctx context.Context, before int64, limit int) ([]PlayRow, error) {
	if before == 0 {
		before = math.MaxInt64
	}
	rows, err := d.r.QueryContext(ctx, `SELECT id, at, user_id, item_id, file_id, mode, warmed,
		  server_first_byte_ms, client_loaded_ms, client_playing_ms, detail
		FROM play_log WHERE id < ? ORDER BY id DESC LIMIT ?`, before, limit)
	if err != nil {
		return nil, fmt.Errorf("db: read the start-time log: %w", err)
	}
	defer rows.Close()
	var out []PlayRow
	for rows.Next() {
		var p PlayRow
		var user, item, file sql.NullInt64
		var first, loaded, playing sql.NullInt64
		var detail sql.NullString
		if err := rows.Scan(&p.ID, &p.At, &user, &item, &file, &p.Mode, &p.Warmed, &first, &loaded, &playing, &detail); err != nil {
			return nil, err
		}
		p.UserID, p.ItemID, p.FileID = user.Int64, item.Int64, file.Int64
		p.ServerFirstByteMS, p.LoadedMS, p.PlayingMS = ptrOf(first), ptrOf(loaded), ptrOf(playing)
		var snap playDetail
		if detail.String != "" {
			if err := json.Unmarshal([]byte(detail.String), &snap); err != nil {
				return nil, fmt.Errorf("db: read a start-time row's snapshot: %w", err)
			}
		}
		p.User, p.Device, p.Client, p.Title = snap.User, snap.Device, snap.Client, snap.Title
		p.Decoder, p.Hardware, p.DroppedFrames, p.Encoder = snap.Decoder, snap.Hardware, snap.DroppedFrames, snap.Encoder
		p.Tried, p.Outcome, p.Reason, p.Error = snap.Tried, snap.Outcome, snap.Reason, snap.Error
		out = append(out, p)
	}
	return out, rows.Err()
}

func ptrOf(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	return &n.Int64
}

// loggedEpisode is how the start-time log names an episode, as
// docs/04-api.md, section 8.7, shows it: "Harbor Lantern · S1 E5". An
// episode without a number (D51) has no E: it is named by its title,
// "Harbor Lantern · S1 · Behind the Lantern".
func loggedEpisode(series, title string, season, episode, end sql.NullInt64) string {
	t := series
	if season.Valid {
		t += " · S" + strconv.FormatInt(season.Int64, 10)
	}
	if !episode.Valid {
		return t + " · " + title
	}
	t += " E" + strconv.FormatInt(episode.Int64, 10)
	if end.Valid && end.Int64 > episode.Int64 {
		t += "–" + strconv.FormatInt(end.Int64, 10)
	}
	return t
}

// Stats is what GET /admin/stats tells about the database
// (docs/04-api.md, section 8.7).
type Stats struct {
	Size                                                      int64 // bytes in the database file, without its write-ahead log
	Seq                                                       int64
	Libraries, Movies, Series, Episodes, Videos, Files, Users int
}

// StatsOf counts what the database holds. Items that are gone are not
// counted (D59).
func (d *DB) StatsOf(ctx context.Context) (Stats, error) {
	var s Stats
	err := d.r.QueryRowContext(ctx, `SELECT
		  (SELECT page_count FROM pragma_page_count()) * (SELECT page_size FROM pragma_page_size()),
		  (SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'seq'),
		  (SELECT count(*) FROM libraries),
		  (SELECT count(*) FROM items WHERE type = 'movie' AND gone_since IS NULL),
		  (SELECT count(*) FROM items WHERE type = 'series' AND gone_since IS NULL),
		  (SELECT count(*) FROM items WHERE type = 'episode' AND gone_since IS NULL),
		  (SELECT count(*) FROM items WHERE type = 'video' AND gone_since IS NULL),
		  (SELECT count(*) FROM files),
		  (SELECT count(*) FROM users)`).Scan(&s.Size, &s.Seq, &s.Libraries, &s.Movies, &s.Series, &s.Episodes, &s.Videos, &s.Files, &s.Users)
	if err != nil {
		return Stats{}, fmt.Errorf("db: count for stats: %w", err)
	}
	return s, nil
}

// Playing is who plays what in a session, for GET /admin/sessions: the
// person, the device, and the item with its title as the start-time log
// writes it.
type Playing struct {
	UserID         int64
	User           string
	Device, Client string
	ItemID         int64
	Title          string
}

// WhoOf reads a token's person and device, and leaves the item out. What
// is gone reads as empty.
func (d *DB) WhoOf(ctx context.Context, tokenID int64) (Playing, error) {
	var p Playing
	var user, device, client sql.NullString
	var userID sql.NullInt64
	err := d.r.QueryRowContext(ctx, `SELECT t.user_id, u.name, t.device_name, t.client
		FROM tokens t LEFT JOIN users u ON u.id = t.user_id WHERE t.id = ?`, tokenID).Scan(&userID, &user, &device, &client)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return p, fmt.Errorf("db: read who plays: %w", err)
	}
	p.UserID, p.User, p.Device, p.Client = userID.Int64, user.String, device.String, client.String
	return p, nil
}

// PlayingOf reads who plays what: the token's person and device, and the
// item, or the item a file plays when itemID is 0. What is gone reads as
// empty.
func (d *DB) PlayingOf(ctx context.Context, tokenID, itemID, fileID int64) (Playing, error) {
	p, err := d.WhoOf(ctx, tokenID)
	if err != nil {
		return p, err
	}
	if itemID == 0 {
		err := d.r.QueryRowContext(ctx, `SELECT item_id FROM item_files WHERE file_id = ? ORDER BY item_id LIMIT 1`, fileID).Scan(&itemID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return p, fmt.Errorf("db: read what plays: %w", err)
		}
	}
	var typ, title string
	var series sql.NullString
	var season, episode, end sql.NullInt64
	err = d.r.QueryRowContext(ctx, `SELECT i.type, i.title, s.title, i.season_number, i.episode_number, i.episode_number_end
		FROM items i LEFT JOIN items s ON s.id = i.series_id WHERE i.id = ? AND i.gone_since IS NULL`, itemID).
		Scan(&typ, &title, &series, &season, &episode, &end)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return p, fmt.Errorf("db: read what plays: %w", err)
	case typ == "episode":
		p.ItemID, p.Title = itemID, loggedEpisode(series.String, title, season, episode, end)
	default:
		p.ItemID, p.Title = itemID, title
	}
	return p, nil
}
