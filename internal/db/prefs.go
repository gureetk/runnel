// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Prefs is a track choice (docs/04-api.md, section 7.8). An empty string,
// a zero and a SubForced that is not Valid are null: not chosen, or not
// recorded. A series'
// choice without a SubMode was reset: the series follows the user's
// defaults.
//
// The language is what the choice is made of. The title and the channels
// of the audio track and the title and the forced flag of the subtitle
// track are what the track looked like, by which a client tells two tracks
// of one language apart (docs/10-clients.md, section 3). The server keeps
// them as sent: a choice made before they were kept has none.
type Prefs struct {
	AudioLang     string
	AudioTitle    string
	AudioChannels int // 0: not recorded
	SubLang       string
	SubTitle      string
	SubForced     sql.NullBool // not Valid: not recorded
	SubMode       string       // off, forced, auto or on
}

// prefsColumns are the columns of a track choice, in the order that scan
// reads them, under the alias a of a row of series_prefs or of users.
func prefsColumns(a string) string {
	return a + ".audio_lang, " + a + ".audio_title, " + a + ".audio_channels, " + a + ".sub_lang, " + a + ".sub_title, " +
		a + ".sub_forced, " + a + ".sub_mode"
}

// storedPrefs is a track choice as its columns hold it.
type storedPrefs struct {
	audioLang, audioTitle, subLang, subTitle, subMode sql.NullString
	audioChannels                                     sql.NullInt64
	subForced                                         sql.NullBool
}

// dest lists what the columns of prefsColumns are read into.
func (s *storedPrefs) dest() []any {
	return []any{&s.audioLang, &s.audioTitle, &s.audioChannels, &s.subLang, &s.subTitle, &s.subForced, &s.subMode}
}

func (s storedPrefs) prefs() Prefs {
	p := Prefs{AudioLang: s.audioLang.String, AudioTitle: s.audioTitle.String, AudioChannels: int(s.audioChannels.Int64),
		SubLang: s.subLang.String, SubTitle: s.subTitle.String, SubMode: s.subMode.String}
	p.SubForced = s.subForced
	return p
}

// nullBool is a flag as a column holds it: NULL for not recorded.
func nullBool(b sql.NullBool) any {
	switch {
	case !b.Valid:
		return nil
	case b.Bool:
		return 1
	}
	return 0
}

// SeriesPrefs is a series' own choice, with the series' title.
type SeriesPrefs struct {
	SeriesID int64
	Title    string
	Prefs
}

// SetSeriesPrefs stores a user's choice for a series, stamped with a
// sequence value so that /changes carries it. Prefs without a SubMode
// reset it: the row stays, with every choice null (docs/03-data-model.md,
// section 4). A choice that is already stored writes nothing.
// ErrNotFound: no such series, the series is gone, or its library is hidden under acc.
func (d *DB) SetSeriesPrefs(ctx context.Context, userID, seriesID int64, p Prefs, acc Access) error {
	if p.SubMode == "" {
		p = Prefs{}
	}
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		var typ string
		err := tx.tx.QueryRowContext(ctx, `SELECT type FROM items WHERE id = ? AND gone_since IS NULL`+acc.and("library_id"), seriesID).Scan(&typ)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && typ != "series") {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var cur storedPrefs
		err = tx.tx.QueryRowContext(ctx, `SELECT `+prefsColumns("p")+` FROM series_prefs p WHERE p.user_id = ? AND p.series_id = ?`,
			userID, seriesID).Scan(cur.dest()...)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if p.SubMode == "" {
				return nil // nothing to reset
			}
		case err != nil:
			return err
		case p == cur.prefs():
			return nil
		}
		seq, err := tx.SeqOf(ctx, userID)
		if err != nil {
			return err
		}
		_, err = tx.tx.ExecContext(ctx, `INSERT INTO series_prefs (user_id, series_id, audio_lang, audio_title, audio_channels,
			  sub_lang, sub_title, sub_forced, sub_mode, updated_seq)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (user_id, series_id) DO UPDATE SET audio_lang = excluded.audio_lang, audio_title = excluded.audio_title,
			  audio_channels = excluded.audio_channels, sub_lang = excluded.sub_lang, sub_title = excluded.sub_title,
			  sub_forced = excluded.sub_forced, sub_mode = excluded.sub_mode, updated_seq = excluded.updated_seq`,
			userID, seriesID, nullString(p.AudioLang), nullString(p.AudioTitle), nullInt(int64(p.AudioChannels)),
			nullString(p.SubLang), nullString(p.SubTitle), nullBool(p.SubForced), nullString(p.SubMode), seq)
		return err
	})
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return err
		}
		return fmt.Errorf("db: store a series' track choice: %w", err)
	}
	return nil
}

// SetDefaultPrefs stores a user's track defaults. /changes does not carry
// them (docs/04-api.md, section 7.8), but a detail's prefs show them, so a
// change takes a sequence value, on no row, and their ETags move.
func (d *DB) SetDefaultPrefs(ctx context.Context, userID int64, p Prefs) error {
	err := d.Write(ctx, func(ctx context.Context, tx *Tx) error {
		audio, channels, sub, forced := nullString(p.AudioLang), nullInt(int64(p.AudioChannels)), nullString(p.SubLang), nullBool(p.SubForced)
		aTitle, sTitle := nullString(p.AudioTitle), nullString(p.SubTitle)
		res, err := tx.tx.ExecContext(ctx, `UPDATE users SET audio_lang = ?, audio_title = ?, audio_channels = ?,
			  sub_lang = ?, sub_title = ?, sub_forced = ?, sub_mode = ?
			WHERE id = ? AND (audio_lang IS NOT ? OR audio_title IS NOT ? OR audio_channels IS NOT ?
			  OR sub_lang IS NOT ? OR sub_title IS NOT ? OR sub_forced IS NOT ? OR sub_mode IS NOT ?)`,
			audio, aTitle, channels, sub, sTitle, forced, p.SubMode, userID,
			audio, aTitle, channels, sub, sTitle, forced, p.SubMode)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			_, err = tx.SeqOf(ctx, userID)
		}
		return err
	})
	if err != nil {
		return fmt.Errorf("db: store track defaults: %w", err)
	}
	return nil
}

// PrefsFor is the track choice a user starts with: the user's choice for
// the series if there is one and the series is visible under acc, otherwise
// the user's defaults. A series of 0, for a film, is the defaults.
func (d *DB) PrefsFor(ctx context.Context, userID, seriesID int64, acc Access) (Prefs, error) {
	var own sql.NullString
	var series, defaults storedPrefs
	dest := append(append([]any{&own}, series.dest()...), defaults.dest()...)
	extra := ""
	if seriesID != 0 && !acc.All() {
		extra = ` AND EXISTS (SELECT 1 FROM items i WHERE i.id = p.series_id AND i.gone_since IS NULL` + acc.and("i.library_id") + `)`
	}
	err := d.r.QueryRowContext(ctx, `SELECT p.sub_mode, `+prefsColumns("p")+`, `+prefsColumns("u")+`
		FROM users u LEFT JOIN series_prefs p ON p.user_id = u.id AND p.series_id = ?`+extra+` WHERE u.id = ?`, seriesID, userID).
		Scan(dest...)
	if errors.Is(err, sql.ErrNoRows) {
		return Prefs{}, ErrNotFound
	}
	if err != nil {
		return Prefs{}, fmt.Errorf("db: read track choice: %w", err)
	}
	if own.Valid {
		return series.prefs(), nil
	}
	return defaults.prefs(), nil
}

// AllPrefs is a user's track defaults and every visible series with a choice of
// its own, by title.
func (d *DB) AllPrefs(ctx context.Context, userID int64, acc Access) (Prefs, []SeriesPrefs, error) {
	defaults, err := d.PrefsFor(ctx, userID, 0, acc)
	if err != nil {
		return Prefs{}, nil, err
	}
	rows, err := d.r.QueryContext(ctx, `SELECT p.series_id, i.title, `+prefsColumns("p")+`
		FROM series_prefs p JOIN items i ON i.id = p.series_id AND i.gone_since IS NULL`+acc.and("i.library_id")+`
		WHERE p.user_id = ? AND p.sub_mode IS NOT NULL ORDER BY i.sort_title, i.id`, userID)
	if err != nil {
		return Prefs{}, nil, fmt.Errorf("db: read track choices: %w", err)
	}
	defer rows.Close()
	out := []SeriesPrefs{}
	for rows.Next() {
		var s SeriesPrefs
		var cur storedPrefs
		if err := rows.Scan(append([]any{&s.SeriesID, &s.Title}, cur.dest()...)...); err != nil {
			return Prefs{}, nil, err
		}
		s.Prefs = cur.prefs()
		out = append(out, s)
	}
	return defaults, out, rows.Err()
}
