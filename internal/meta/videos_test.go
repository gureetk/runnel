// SPDX-License-Identifier: GPL-3.0-or-later

package meta

import (
	"context"
	"testing"
)

// TestHomeVideosAskNothing: a home-videos library is never sent to a
// provider, even where a name carries an id, and none of it is on the
// review list (D49; 01 §6, criterion 12).
func TestHomeVideosAskNothing(t *testing.T) {
	ctx := context.Background()
	e := newFetchEnv(t, "videos")
	e.withMatcher()
	e.put("2019/Summer/Lake Day.mp4")
	e.put("2019/Paper Comets (2019) [tmdbid-603].mkv")
	e.put("Extras/trailer.mp4")
	e.scan()
	items, err := e.db.LibraryItems(ctx, e.lib.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.f.Queue(ctx, 0, true); err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if err := e.f.Refresh(ctx, it.ID, e.lib.ID); err != nil {
			t.Fatal(err)
		}
	}
	e.drain()
	if n := e.requests(); n != 0 {
		t.Errorf("%d requests to the provider", n)
	}
	if len(items) != 3 {
		t.Fatalf("%d items: %+v", len(items), items)
	}
	for _, it := range items {
		if m := e.match(it.ID); it.Type != "video" || m.State != "unmatched" || len(m.ExternalIDs) != 0 {
			t.Errorf("%s: %s %+v", it.PathKey, it.Type, m)
		}
	}
	page, err := e.db.Review(ctx, true, true, nil, 10)
	if err != nil || len(page) != 0 {
		t.Errorf("the review list: %+v %v", page, err)
	}
}
