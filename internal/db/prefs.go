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

// The levels a track choice is made at, the most specific first
// (docs/08-decisions.md, D110): a client goes down them until one names a
// track that the file has (docs/10-clients.md, section 3, rule 5).
const (
	LevelSeason  = "season"
	LevelSeries  = "series"
	LevelLibrary = "library"
	LevelGeneral = "general"
)

// LevelPrefs is a user's track choice at one level.
type LevelPrefs struct {
	Level string
	Prefs
}

// SeriesPrefs is a series' own choice, with the series' title.
type SeriesPrefs struct {
	SeriesID int64
	Title    string
	Prefs
}

// SeasonPrefs is a season's own choice, with its title and its series'.
type SeasonPrefs struct {
	SeasonID    int64
	SeriesID    int64
	SeriesTitle string
	Season      int
	Title       string
	Prefs
}

// LibraryPrefs is a user's default for a library, with the library's name.
type LibraryPrefs struct {
	LibraryID int64
	Name      string
	Prefs
}

// UserPrefs is every track choice of a user that is not reset.
type UserPrefs struct {
	Defaults  Prefs
	Libraries []LibraryPrefs // by library id
	Series    []SeriesPrefs  // by title
	Seasons   []SeasonPrefs  // by the series' title, then in order, the specials last
}

// prefsTable is a table of track choices, one row for a user and a thing
// of theirs: its name, and the column that names the thing.
type prefsTable struct{ name, id string }

var (
	seasonPrefs  = prefsTable{"season_prefs", "season_id"}
	seriesPrefs  = prefsTable{"series_prefs", "series_id"}
	libraryPrefs = prefsTable{"library_prefs", "library_id"}
)

// setPrefs writes a user's choice for id into a table, stamped with a
// sequence value so that /changes carries it. Prefs without a SubMode
// reset it: the row stays, with every choice null (docs/03-data-model.md,
// section 4). A choice that is stored already writes nothing, and neither
// does a reset of none.
func (t *Tx) setPrefs(ctx context.Context, tab prefsTable, userID, id int64, p Prefs) error {
	if p.SubMode == "" {
		p = Prefs{}
	}
	var cur storedPrefs
	err := t.tx.QueryRowContext(ctx, `SELECT `+prefsColumns("p")+` FROM `+tab.name+` p WHERE p.user_id = ? AND p.`+tab.id+` = ?`,
		userID, id).Scan(cur.dest()...)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if p.SubMode == "" {
			return nil
		}
	case err != nil:
		return err
	case p == cur.prefs():
		return nil
	}
	seq, err := t.SeqOf(ctx, userID)
	if err != nil {
		return err
	}
	_, err = t.tx.ExecContext(ctx, `INSERT INTO `+tab.name+` (user_id, `+tab.id+`, audio_lang, audio_title, audio_channels,
		  sub_lang, sub_title, sub_forced, sub_mode, updated_seq)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id, `+tab.id+`) DO UPDATE SET audio_lang = excluded.audio_lang, audio_title = excluded.audio_title,
		  audio_channels = excluded.audio_channels, sub_lang = excluded.sub_lang, sub_title = excluded.sub_title,
		  sub_forced = excluded.sub_forced, sub_mode = excluded.sub_mode, updated_seq = excluded.updated_seq`,
		userID, id, nullString(p.AudioLang), nullString(p.AudioTitle), nullInt(int64(p.AudioChannels)),
		nullString(p.SubLang), nullString(p.SubTitle), nullBool(p.SubForced), nullString(p.SubMode), seq)
	return err
}

// prefsItem is the series or the season that a choice is for.
type prefsItem struct {
	typ      string
	seriesID int64
	specials bool // a season of specials, season 0
}

// prefsItem reads what a choice for id is for. ErrNotFound: no such series
// or season, it is gone, or its library is hidden under acc.
func (t *Tx) prefsItem(ctx context.Context, id int64, acc Access) (prefsItem, error) {
	var it prefsItem
	var series, number sql.NullInt64
	err := t.tx.QueryRowContext(ctx, `SELECT type, series_id, season_number FROM items WHERE id = ? AND gone_since IS NULL`+acc.and("library_id"), id).
		Scan(&it.typ, &series, &number)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && it.typ != "series" && it.typ != "season") {
		return it, ErrNotFound
	}
	it.seriesID, it.specials = series.Int64, number.Valid && number.Int64 == 0
	return it, err
}

// SetItemPrefs stores a user's track choice for a series or a season, or
// with no SubMode resets it (D110).
//
// A season's choice is the season's own and, but for the specials, the
// series' too: the seasons without one of their own follow the series. A
// reset of a season is the season's alone. A series' choice, and its
// reset, forgets those of its seasons, so that a client which knows only
// series still has the last word with what it sends.
//
// ErrNotFound: no such series or season, it is gone, or its library is
// hidden under acc.
func (d *DB) SetItemPrefs(ctx context.Context, userID, id int64, p Prefs, acc Access) error {
	return d.writePrefs(ctx, func(ctx context.Context, tx *Tx) error {
		it, err := tx.prefsItem(ctx, id, acc)
		if err != nil {
			return err
		}
		if it.typ == "season" {
			if err := tx.setPrefs(ctx, seasonPrefs, userID, id, p); err != nil || it.specials || p.SubMode == "" {
				return err
			}
			return tx.setPrefs(ctx, seriesPrefs, userID, it.seriesID, p)
		}
		if err := tx.setPrefs(ctx, seriesPrefs, userID, id, p); err != nil {
			return err
		}
		// Its seasons' choices go, those of seasons that are gone too: one
		// that comes back follows the series (D59).
		var seasons []int64
		rows, err := tx.tx.QueryContext(ctx, `SELECT p.season_id FROM season_prefs p JOIN items i ON i.id = p.season_id
			WHERE p.user_id = ? AND i.series_id = ? AND p.sub_mode IS NOT NULL ORDER BY p.season_id`, userID, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var s int64
			if err := rows.Scan(&s); err != nil {
				return err
			}
			seasons = append(seasons, s)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for _, s := range seasons {
			if err := tx.setPrefs(ctx, seasonPrefs, userID, s, Prefs{}); err != nil {
				return err
			}
		}
		return nil
	})
}

// SetSeasonOnlyPrefs stores a user's track choice for a season and leaves
// the series' as it is, which is what Undo of a reset needs (D110).
// ErrNotFound: no such season, it is gone, or its library is hidden under
// acc.
func (d *DB) SetSeasonOnlyPrefs(ctx context.Context, userID, id int64, p Prefs, acc Access) error {
	return d.writePrefs(ctx, func(ctx context.Context, tx *Tx) error {
		it, err := tx.prefsItem(ctx, id, acc)
		if err == nil && it.typ != "season" {
			err = ErrNotFound
		}
		if err != nil {
			return err
		}
		return tx.setPrefs(ctx, seasonPrefs, userID, id, p)
	})
}

// SetLibraryPrefs stores a user's track default for a library, or with no
// SubMode resets it. ErrNotFound: no such library, or it is hidden under
// acc.
func (d *DB) SetLibraryPrefs(ctx context.Context, userID, id int64, p Prefs, acc Access) error {
	return d.writePrefs(ctx, func(ctx context.Context, tx *Tx) error {
		var there int
		err := tx.tx.QueryRowContext(ctx, `SELECT 1 FROM libraries WHERE id = ?`+acc.and("id"), id).Scan(&there)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return tx.setPrefs(ctx, libraryPrefs, userID, id, p)
	})
}

// writePrefs runs a write of track choices.
func (d *DB) writePrefs(ctx context.Context, fn func(context.Context, *Tx) error) error {
	err := d.Write(ctx, fn)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return fmt.Errorf("db: store a track choice: %w", err)
	}
	return err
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

// PrefsAt says where an item stands among the levels of a track choice: its
// season, its series and its library. A 0 is a level it does not have, as
// a film has no season.
type PrefsAt struct {
	Season, Series, Library int64
}

// PrefLevels is a user's track choices for an item, the most specific
// first: the season's, the series', the library's default and the general
// default. A level with no choice, or whose choice was reset, is left out,
// and so is one that is not visible under acc. The general default is
// always there, and last.
func (d *DB) PrefLevels(ctx context.Context, userID int64, at PrefsAt, acc Access) ([]LevelPrefs, error) {
	visible := func(col string) string {
		if acc.All() {
			return ""
		}
		return ` AND EXISTS (SELECT 1 FROM items i WHERE i.id = ` + col + ` AND i.gone_since IS NULL` + acc.and("i.library_id") + `)`
	}
	rows, err := d.r.QueryContext(ctx, `
		SELECT 0 AS n, '`+LevelSeason+`', `+prefsColumns("p")+` FROM season_prefs p
		WHERE p.user_id = ?1 AND p.season_id = ?2 AND p.sub_mode IS NOT NULL`+visible("p.season_id")+`
		UNION ALL SELECT 1, '`+LevelSeries+`', `+prefsColumns("p")+` FROM series_prefs p
		WHERE p.user_id = ?1 AND p.series_id = ?3 AND p.sub_mode IS NOT NULL`+visible("p.series_id")+`
		UNION ALL SELECT 2, '`+LevelLibrary+`', `+prefsColumns("p")+` FROM library_prefs p
		WHERE p.user_id = ?1 AND p.library_id = ?4 AND p.sub_mode IS NOT NULL`+acc.and("p.library_id")+`
		UNION ALL SELECT 3, '`+LevelGeneral+`', `+prefsColumns("u")+` FROM users u WHERE u.id = ?1
		ORDER BY n`, userID, at.Season, at.Series, at.Library)
	if err != nil {
		return nil, fmt.Errorf("db: read track choices: %w", err)
	}
	defer rows.Close()
	var out []LevelPrefs
	for rows.Next() {
		var n int
		var l LevelPrefs
		var cur storedPrefs
		if err := rows.Scan(append([]any{&n, &l.Level}, cur.dest()...)...); err != nil {
			return nil, fmt.Errorf("db: read track choices: %w", err)
		}
		l.Prefs = cur.prefs()
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("db: read track choices: %w", err)
	}
	if len(out) == 0 || out[len(out)-1].Level != LevelGeneral {
		return nil, ErrNotFound // no such user
	}
	return out, nil
}

// AllPrefs is a user's track defaults, and every library, series and
// season visible under acc that has a choice of its own.
func (d *DB) AllPrefs(ctx context.Context, userID int64, acc Access) (UserPrefs, error) {
	out := UserPrefs{Libraries: []LibraryPrefs{}, Series: []SeriesPrefs{}, Seasons: []SeasonPrefs{}}
	general, err := d.PrefLevels(ctx, userID, PrefsAt{}, acc)
	if err != nil {
		return UserPrefs{}, err
	}
	out.Defaults = general[0].Prefs
	// each reads a query's rows one at a time: the columns before the choice
	// into dest, and the choice, with which it calls keep.
	each := func(query string, dest []any, keep func(Prefs)) {
		if err != nil {
			return
		}
		var rows *sql.Rows
		if rows, err = d.r.QueryContext(ctx, query, userID); err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var cur storedPrefs
			if err = rows.Scan(append(append([]any{}, dest...), cur.dest()...)...); err != nil {
				return
			}
			keep(cur.prefs())
		}
		err = rows.Err()
	}
	var l LibraryPrefs
	each(`SELECT p.library_id, l.name, `+prefsColumns("p")+`
		FROM library_prefs p JOIN libraries l ON l.id = p.library_id`+acc.and("l.id")+`
		WHERE p.user_id = ? AND p.sub_mode IS NOT NULL ORDER BY l.id`,
		[]any{&l.LibraryID, &l.Name}, func(p Prefs) { l.Prefs = p; out.Libraries = append(out.Libraries, l) })
	var s SeriesPrefs
	each(`SELECT p.series_id, i.title, `+prefsColumns("p")+`
		FROM series_prefs p JOIN items i ON i.id = p.series_id AND i.gone_since IS NULL`+acc.and("i.library_id")+`
		WHERE p.user_id = ? AND p.sub_mode IS NOT NULL ORDER BY i.sort_title, i.id`,
		[]any{&s.SeriesID, &s.Title}, func(p Prefs) { s.Prefs = p; out.Series = append(out.Series, s) })
	var n SeasonPrefs
	each(`SELECT p.season_id, r.id, r.title, COALESCE(i.season_number, 0), i.title, `+prefsColumns("p")+`
		FROM season_prefs p JOIN items i ON i.id = p.season_id AND i.gone_since IS NULL`+acc.and("i.library_id")+`
		  JOIN items r ON r.id = i.series_id AND r.gone_since IS NULL`+acc.and("r.library_id")+`
		WHERE p.user_id = ? AND p.sub_mode IS NOT NULL
		ORDER BY r.sort_title, r.id, i.season_number = 0, i.season_number, i.id`,
		[]any{&n.SeasonID, &n.SeriesID, &n.SeriesTitle, &n.Season, &n.Title}, func(p Prefs) { n.Prefs = p; out.Seasons = append(out.Seasons, n) })
	if err != nil {
		return UserPrefs{}, fmt.Errorf("db: read track choices: %w", err)
	}
	return out, nil
}
