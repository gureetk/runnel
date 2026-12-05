// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/db"
)

// TestProgressForAnItemThatWent: POST /progress for an item that a build
// made go while it was played answers 204 for the file it played, and
// the position is there when the item is back. With any other file it is
// 404, as every other call that names the item is (docs/04-api.md,
// section 7.6).
func TestProgressForAnItemThatWent(t *testing.T) {
	ts := newTestServer(t)
	b := &browse{testServer: ts}
	ctx := context.Background()
	lib, err := ts.db.CreateLibrary(ctx, "Films", "movies", "default", []string{"/went"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	// Two films in a category, and a third beside it.
	var seen []db.SeenFile
	for i := 1; i <= 3; i++ {
		folder := "films/"
		if i == 3 {
			folder = ""
		}
		seen = append(seen, db.SeenFile{RelPath: fmt.Sprintf("%sFilm %02d (%d)/Film %02d (%d).mkv", folder, i, 1980+i, i, 1980+i),
			Kind: "video", Size: int64(1000 + i), MtimeNS: 1})
	}
	b.applyAndBuild(t, lib, db.ScanChanges{New: seen}, 0)
	items, err := ts.db.LibraryItems(ctx, lib.ID)
	if err != nil || len(items) != 3 {
		t.Fatalf("%d items (%v)", len(items), err)
	}
	second, third := items[1], items[2]
	ts.addUser(t, "ada", "correct horse", true)
	var a loginAnswer
	ts.call(t, "POST", "/api/v1/auth/login", "", "", login("ada", "correct horse", "d"), &a)
	report := func(item, file, position int64) int {
		t.Helper()
		b.advance(11 * time.Second)
		return ts.call(t, "POST", "/api/v1/progress", a.Token, "", map[string]any{"session": "s1", "item_id": item, "file_id": file,
			"position_ms": position, "state": "paused", "mode": "direct"}, nil).Code
	}
	if code := report(second.ID, second.FileIDs[0], 600_000); code != 204 {
		t.Fatalf("the first report: %d", code)
	}

	// A video put into the category makes it one film: the second goes,
	// and its file stays. One title of two is what no build holds.
	b.advance(time.Second)
	b.applyAndBuild(t, lib, db.ScanChanges{New: []db.SeenFile{{RelPath: "films/Stray.mkv", Kind: "video", Size: 1, MtimeNS: 1}}}, 0)
	if rec := ts.call(t, "GET", "/api/v1/items/"+idStr(second.ID), a.Token, "", nil, nil); rec.Code != 404 {
		t.Fatalf("the film that went, by id: %d, want 404", rec.Code)
	}
	if code := report(second.ID, second.FileIDs[0], 900_000); code != 204 {
		t.Errorf("a report for the film that went, with its file: %d, want 204", code)
	}
	if code := report(second.ID, third.FileIDs[0], 950_000); code != 404 {
		t.Errorf("a report for the film that went, with another file: %d, want 404", code)
	}
	// Nothing of it is in the feed while it is gone.
	var page changesPage
	ts.call(t, "GET", "/api/v1/changes?since=0", a.Token, "", nil, &page)
	for _, st := range page.State {
		if strings.Contains(string(st), fmt.Sprintf(`"item_id":%d,`, second.ID)) {
			t.Errorf("the feed holds the watch state of the film that went: %s", st)
		}
	}

	// The video taken out, the film is back with its last position.
	known, err := ts.db.KnownFiles(ctx, lib.Roots[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	b.advance(time.Second)
	b.applyAndBuild(t, lib, db.ScanChanges{Missing: []int64{known["films/Stray.mkv"].ID}}, 0)
	var card struct {
		State struct {
			PositionMS int64 `json:"position_ms"`
		} `json:"state"`
	}
	if rec := ts.call(t, "GET", "/api/v1/items/"+idStr(second.ID), a.Token, "", nil, &card); rec.Code != 200 || card.State.PositionMS != 900_000 {
		t.Errorf("the film when it is back: %d, position %d; want 200 and the position of its last report", rec.Code, card.State.PositionMS)
	}
}
