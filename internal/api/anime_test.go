// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/meta"
)

type fakeAnime struct {
	queued, dropped int
	db              *db.DB
}

func (f *fakeAnime) Files() []meta.AnimeFile { return meta.AnimeFiles }

func (f *fakeAnime) Queue(ctx context.Context) (int, error) {
	f.queued++
	return 2, nil
}

func (f *fakeAnime) Drop(ctx context.Context) error {
	f.dropped++
	return f.db.DropAnime(ctx)
}

// TestAnimeSetting: GET /admin/settings names each of the anime profile's
// files, its source and its licence before an admin agrees to their
// download; PATCH turns it on, which queues the download, and off, which
// drops what was read (docs/04-api.md, section 8.1; D54).
func TestAnimeSetting(t *testing.T) {
	ts := newTestServer(t)
	f := &fakeAnime{db: ts.db}
	ts.Server.anime = f
	ctx := context.Background()
	type body struct {
		AnimeFiles struct {
			Enabled bool `json:"enabled"`
			Files   []struct {
				Name      string  `json:"name"`
				URL       string  `json:"url"`
				Source    string  `json:"source"`
				Licence   *string `json:"licence"`
				EveryDays int     `json:"every_days"`
				Entries   int     `json:"entries"`
				Version   *string `json:"version"`
			} `json:"files"`
		} `json:"anime_files"`
	}
	var b body
	if rec := ts.call(t, "GET", "/api/v1/admin/settings", ts.adminToken, local, nil, &b); rec.Code != 200 {
		t.Fatalf("%d", rec.Code)
	}
	a := b.AnimeFiles
	if a.Enabled || len(a.Files) != 2 || a.Files[0].Name != "anime-offline-database.jsonl" || a.Files[0].Licence == nil ||
		a.Files[0].Source != "https://github.com/manami-project/anime-offline-database" || a.Files[0].EveryDays != 7 ||
		a.Files[1].Licence != nil || a.Files[1].EveryDays != 1 || a.Files[1].URL == "" {
		t.Fatalf("before agreeing: %+v", a)
	}

	b = body{}
	if rec := ts.call(t, "PATCH", "/api/v1/admin/settings", ts.adminToken, local, json.RawMessage(`{"anime_files":true}`), &b); rec.Code != 200 ||
		!b.AnimeFiles.Enabled || f.queued != 1 {
		t.Fatalf("on: %d %+v %d", rec.Code, b.AnimeFiles, f.queued)
	}
	gen, err := ts.db.BeginAnimeImport(ctx, "anime-list-master.xml", "map")
	if err != nil {
		t.Fatal(err)
	}
	ts.db.AddAnimeMaps(ctx, gen, []db.AnimeMap{{AniDB: 1, TMDBTV: 2, TMDBSeason: 1}})
	ts.db.FinishAnimeImport(ctx, "anime-list-master.xml", "map", gen, `"e"`, 1, 1)
	b = body{}
	ts.call(t, "GET", "/api/v1/admin/settings", ts.adminToken, local, nil, &b)
	if fb := b.AnimeFiles.Files[1]; fb.Entries != 1 || fb.Version == nil || *fb.Version != `"e"` {
		t.Errorf("a file read: %+v", fb)
	}

	b = body{}
	if rec := ts.call(t, "PATCH", "/api/v1/admin/settings", ts.adminToken, local, json.RawMessage(`{"anime_files":false}`), &b); rec.Code != 200 ||
		b.AnimeFiles.Enabled || b.AnimeFiles.Files[1].Entries != 0 {
		t.Fatalf("off: %d %+v", rec.Code, b.AnimeFiles)
	}
	if _, maps, _ := ts.db.AnimeRows(ctx); maps != 0 || f.dropped != 1 {
		t.Errorf("rows kept after turning off: %d, dropped %d times", maps, f.dropped)
	}
	for _, bad := range []string{`{"anime_files":"yes"}`, `{"anime_files":null}`, `{"other":1}`, `{"server_name":5}`} {
		if rec := ts.call(t, "PATCH", "/api/v1/admin/settings", ts.adminToken, local, json.RawMessage(bad), nil); rec.Code != 400 {
			t.Errorf("%s: %d", bad, rec.Code)
		}
	}
}
