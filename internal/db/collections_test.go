// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"strings"
	"testing"
)

// TestCollectionsKeepToALibrary: a collection is counted in one library,
// so two libraries holding one film each of it show none, and a library
// holding two shows its own; a sync of other collections leaves it, and one
// that changes nothing stamps nothing (docs/03-data-model.md, section 4).
func TestCollectionsKeepToALibrary(t *testing.T) {
	d, _ := openTemp(t)
	ctx := context.Background()
	films := func(name string, folders ...string) int64 {
		t.Helper()
		lib, err := d.CreateLibrary(ctx, name, "movies", "default", []string{"/media/" + name}, 1)
		if err != nil {
			t.Fatal(err)
		}
		var seen []SeenFile
		for i, f := range folders {
			seen = append(seen, SeenFile{RelPath: f + "/" + f + ".mkv", Kind: "video", Size: int64(1000 + i), MtimeNS: 1})
		}
		if err := d.ApplyScan(ctx, lib.Roots[0].ID, ScanChanges{New: seen}, 2, 0); err != nil {
			t.Fatal(err)
		}
		files, _ := d.LibraryFiles(ctx, lib.ID)
		var want []DesiredFilm
		for _, f := range files {
			folder, _, _ := strings.Cut(f.RelPath, "/")
			want = append(want, DesiredFilm{RootID: lib.Roots[0].ID, Key: folder, Title: folder, Files: []DesiredFile{{ID: f.ID}}})
		}
		if _, err := d.BuildItems(ctx, lib.ID, want, nil, strings.ToLower, 3); err != nil {
			t.Fatal(err)
		}
		items, _ := d.LibraryItems(ctx, lib.ID)
		for _, it := range items {
			if err := d.ApplyMetadata(ctx, it.ID, Metadata{Title: it.Title, SortTitle: it.SortTitle,
				IDs: map[string]string{"tmdb_collection": "900"}}, 4); err != nil {
				t.Fatal(err)
			}
		}
		return lib.ID
	}
	a := films("A", "Paper Comets (2019)")
	b := films("B", "Paper Comets 2 (2023)")
	c := films("C", "Paper Comets (2019)", "Paper Comets 2 (2023)")
	// Counting another collection, as after a film's fetch, leaves this
	// one alone.
	if made, err := d.SyncCollections(ctx, c, []string{"901"}, nil, strings.ToLower, 5); err != nil || len(made) != 0 {
		t.Fatalf("made %v, %v", made, err)
	}
	for _, lib := range []int64{a, b, c} {
		if _, err := d.SyncCollections(ctx, lib, nil, nil, strings.ToLower, 5); err != nil {
			t.Fatal(err)
		}
	}
	count := func(lib int64) (n int) {
		items, _ := d.LibraryItems(ctx, lib)
		for _, it := range items {
			if it.Type == "collection" {
				n++
			}
		}
		return n
	}
	if count(a) != 0 || count(b) != 0 || count(c) != 1 {
		t.Errorf("collections: %d %d %d, want 0 0 1", count(a), count(b), count(c))
	}
	seq, _ := d.Seq(ctx)
	made, err := d.SyncCollections(ctx, c, nil, nil, strings.ToLower, 6)
	if err != nil || len(made) != 0 {
		t.Fatalf("made %v, %v", made, err)
	}
	if again, _ := d.Seq(ctx); again != seq {
		t.Errorf("a sync that changes nothing moved the sequence from %d to %d", seq, again)
	}

	// A film that joins or leaves a collection that stays changes its
	// count, so the collection is stamped with the film.
	more := films("D", "Lamp 1 (2001)", "Lamp 2 (2002)", "Lamp 3 (2003)")
	of, _ := d.LibraryItems(ctx, more)
	set := func(i int, collection string) {
		t.Helper()
		ids := map[string]string{"tmdb_collection": collection} // "" takes it away
		if err := d.ApplyMetadata(ctx, of[i].ID, Metadata{Title: of[i].Title, SortTitle: of[i].SortTitle, IDs: ids}, 7); err != nil {
			t.Fatal(err)
		}
	}
	sync := func() ItemSummary {
		t.Helper()
		if _, err := d.SyncCollections(ctx, more, nil, nil, strings.ToLower, 7); err != nil {
			t.Fatal(err)
		}
		all, _ := d.LibraryItems(ctx, more)
		for _, it := range all {
			if it.Type == "collection" {
				return it
			}
		}
		t.Fatal("no collection")
		return ItemSummary{}
	}
	set(2, "")
	two := sync()
	set(2, "900")
	three := sync()
	if three.ID != two.ID || three.UpdatedSeq <= two.UpdatedSeq {
		t.Errorf("a film joined: %+v after %+v, want the collection stamped", three, two)
	}
	set(2, "")
	if again := sync(); again.UpdatedSeq <= three.UpdatedSeq {
		t.Errorf("a film left: %+v after %+v, want the collection stamped", again, three)
	}

	// Its details dropped after 180 days without a fetch (D53), it has no
	// name to fall back to.
	items, _ := d.LibraryItems(ctx, c)
	var coll ItemSummary
	for _, it := range items {
		if it.Type == "collection" {
			coll = it
		}
	}
	if err := d.ApplyMetadata(ctx, coll.ID, Metadata{Title: "The Paper Comets Films", SortTitle: "paper comets films",
		Overview: "Both films."}, 7); err != nil {
		t.Fatal(err)
	}
	if _, err := d.DropStale(ctx, 8); err != nil {
		t.Fatal(err)
	}
	if got, _ := d.Item(ctx, coll.ID, AllAccess()); got.Title != "Collection" || got.Overview != "" {
		t.Errorf("a stale collection: %q %q", got.Title, got.Overview)
	}
}

// TestACollectionNeverFetchedExpires: the name a collection was made with
// is the provider's too, and goes after the same 180 days when the
// collection's own details never came (D53). It goes once: the collection
// stays, with its films, and is not stamped again each night.
func TestACollectionNeverFetchedExpires(t *testing.T) {
	d, _ := openTemp(t)
	ctx := context.Background()
	lib, err := d.CreateLibrary(ctx, "Films", "movies", "default", []string{"/media/films"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	films := []string{"Paper Comets (2019)", "Paper Comets 2 (2023)"}
	var seen []SeenFile
	for i, f := range films {
		seen = append(seen, SeenFile{RelPath: f + "/" + f + ".mkv", Kind: "video", Size: int64(1000 + i), MtimeNS: 1})
	}
	if err := d.ApplyScan(ctx, lib.Roots[0].ID, ScanChanges{New: seen}, 2, 0); err != nil {
		t.Fatal(err)
	}
	files, _ := d.LibraryFiles(ctx, lib.ID)
	var want []DesiredFilm
	for _, f := range files {
		folder, _, _ := strings.Cut(f.RelPath, "/")
		want = append(want, DesiredFilm{RootID: lib.Roots[0].ID, Key: folder, Title: folder, Files: []DesiredFile{{ID: f.ID}}})
	}
	if _, err := d.BuildItems(ctx, lib.ID, want, nil, strings.ToLower, 3); err != nil {
		t.Fatal(err)
	}
	items, _ := d.LibraryItems(ctx, lib.ID)
	for _, it := range items {
		// Fetched late, so that only the collection is old.
		if err := d.ApplyMetadata(ctx, it.ID, Metadata{Title: it.Title, SortTitle: it.SortTitle,
			IDs: map[string]string{"tmdb_collection": "900"}}, 50); err != nil {
			t.Fatal(err)
		}
	}
	made, err := d.SyncCollections(ctx, lib.ID, nil, map[string]string{"900": "Paper Comets Collection"}, strings.ToLower, 10)
	if err != nil || len(made) != 1 {
		t.Fatalf("made %v, %v", made, err)
	}
	drop := func(before int64, want int, title string) {
		t.Helper()
		if n, err := d.DropStale(ctx, before); err != nil || n != want {
			t.Fatalf("before %d: dropped %d, %v, want %d", before, n, err, want)
		}
		if got, err := d.Item(ctx, made[0], AllAccess()); err != nil || got.Title != title {
			t.Errorf("before %d: %q, %v, want %q", before, got.Title, err, title)
		}
	}
	drop(10, 0, "Paper Comets Collection")
	drop(11, 1, "Collection")
	if found, _ := d.Search(ctx, "Paper Comets Collection", []string{"collection"}, 5, AllAccess()); len(found) != 0 {
		t.Errorf("the name is still searched: %+v", found)
	}
	// The nights after: nothing is dropped, made or stamped again.
	seq, _ := d.Seq(ctx)
	drop(12, 0, "Collection")
	if again, err := d.SyncCollections(ctx, lib.ID, nil, nil, strings.ToLower, 13); err != nil || len(again) != 0 {
		t.Errorf("made again: %v, %v", again, err)
	}
	if now, _ := d.Seq(ctx); now != seq {
		t.Errorf("the sequence went from %d to %d", seq, now)
	}
	// It still asks for its details, and has its name once they come.
	if n, err := d.QueueFetches(ctx, lib.ID, 1000, 1000, false, 60); err != nil || n != 1 {
		t.Errorf("queued %d fetches, %v, want the collection's", n, err)
	}
	if err := d.ApplyMetadata(ctx, made[0], Metadata{Title: "The Paper Comets Films", SortTitle: "paper comets films"}, 60); err != nil {
		t.Fatal(err)
	}
	drop(40, 0, "The Paper Comets Films")
}
