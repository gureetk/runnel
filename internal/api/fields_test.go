// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/model"
)

// TestADecimalEpisodeCarriesItsPlace: an episode without a number whose
// name gives 08.5 carries episode_order 8.5 on its card, in its season's
// list and in the change feed, and every card carries its sort_title, so a
// copy kept on a device sorts as the server does (docs/04-api.md,
// section 2.1).
func TestADecimalEpisodeCarriesItsPlace(t *testing.T) {
	b := newBrowseWith(t,
		"Copper Tower (2007)/Season 01/Copper Tower - S01E08.mkv",
		"Copper Tower (2007)/Season 01/[Grp]Copper Tower_-_08.5_(1080p).mkv",
		"Copper Tower (2007)/Season 01/Copper Tower - S01E09.mkv",
		"Copper Tower (2007)/Season 01/Copper Tower - Behind the Lighthouse.mkv")
	var d detailBody
	b.call(t, "GET", "/api/v1/items/"+idStr(b.series(t).ID), b.token, "", nil, &d)
	var raw struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	rec := b.call(t, "GET", "/api/v1/items?parent="+idStr((*d.Seasons)[0].ID), b.token, "", nil, nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range raw.Items {
		got = append(got, string(c["episode"])+"/"+string(c["episode_order"])+"/"+string(c["sort_title"]))
	}
	want := `8//"episode 8" | null/8.5/"copper tower - 08.5" | 9//"episode 9" | null//"copper tower - behind the lighthouse"`
	if s := strings.Join(got, " | "); s != want {
		t.Fatalf("season 1, as episode/episode_order/sort_title:\n%s\nwant\n%s", s, want)
	}

	// The feed sends the same cards, sort_title on every one.
	c := newCopy()
	b.sync(t, b.token, 2000, c)
	decimal := 0
	for id, item := range c.items {
		var card map[string]json.RawMessage
		if err := json.Unmarshal(item, &card); err != nil {
			t.Fatal(err)
		}
		if s := string(card["sort_title"]); len(s) < 3 {
			t.Errorf("item %d in the feed has no sort_title: %s", id, item)
		}
		if o, ok := card["episode_order"]; ok {
			decimal++
			if string(o) != "8.5" || string(card["episode"]) != "null" || string(card["title"]) != `"Copper Tower - 08.5"` {
				t.Errorf("the decimal episode in the feed: %s", item)
			}
		}
	}
	if decimal != 1 {
		t.Fatalf("%d cards in the feed with an episode_order, want 1", decimal)
	}
}

// fieldsFixture is a film in three versions and a home video, with ada
// signed in. Their files are rows, and their probes are written as ffprobe
// would give them: nothing here reads a file.
type fieldsFixture struct {
	*browse
	films, videos   model.Library
	film, clip      int64
	main, uhd, cut  int64 // the film's files: its main version, 2160p, and Directors Cut
	clipFile, other int64 // the home video's file, and a film's that is not the first's
}

func video(codec, profile string, depth int, hdr string) model.Stream {
	return model.Stream{Index: 0, Kind: "video", Codec: codec, Profile: profile, Width: 1920, Height: 1080, BitDepth: depth, HDR: hdr,
		PixFmt: "yuv420p", FPSNum: 24, FPSDen: 1}
}

func newFieldsFixture(t *testing.T) *fieldsFixture {
	t.Helper()
	ts := newTestServer(t)
	f := &fieldsFixture{browse: &browse{testServer: ts}}
	ctx := context.Background()
	var err error
	if f.films, err = ts.db.CreateLibrary(ctx, "Films", "movies", "default", []string{"/movies"}, 1); err != nil {
		t.Fatal(err)
	}
	if f.videos, err = ts.db.CreateLibrary(ctx, "Home videos", "videos", "default", []string{"/videos"}, 1); err != nil {
		t.Fatal(err)
	}
	const (
		cut   = "Amber Atlas (1969)/Amber Atlas (1969) - Directors Cut.mkv"
		uhd   = "Amber Atlas (1969)/Amber Atlas (1969) - 2160p.mkv"
		main  = "Amber Atlas (1969)/Amber Atlas (1969).mkv"
		other = "Paper Comets (2019)/Paper Comets (2019).mkv"
		clip  = "2019/Summer/Lake Day.mp4"
	)
	// The main version's video is its second stream, after its audio.
	audio := model.Stream{Index: 0, Kind: "audio", Codec: "aac", Lang: "eng", Channels: 2}
	mainVideo := video("h264", "High", 8, "")
	mainVideo.Index = 1
	probes := map[string][]model.Stream{
		main:  {audio, mainVideo},
		uhd:   {video("hevc", "Main 10", 10, "hdr10")},
		cut:   {video("h264", "High", 8, "")},
		other: {video("h264", "High", 8, "")},
		clip:  {video("hevc", "Main", 8, "")},
	}
	for lib, rels := range map[*model.Library][]string{&f.films: {cut, uhd, main, other}, &f.videos: {clip}} {
		var seen []db.SeenFile
		for _, rel := range rels {
			seen = append(seen, db.SeenFile{RelPath: rel, Kind: "video", Size: 1000, MtimeNS: 1})
		}
		f.applyAndBuild(t, *lib, db.ScanChanges{New: seen}, 0)
		known, err := ts.db.KnownFiles(ctx, lib.Roots[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, rel := range rels {
			k := known[rel]
			if _, err := ts.db.SaveProbe(ctx, db.ProbeTarget{FileID: k.ID, Size: k.Size, MtimeNS: k.MtimeNS},
				model.Probe{Container: "matroska", DurationMS: 6_000_000, Streams: probes[rel]}, "", 1, 1); err != nil {
				t.Fatal(err)
			}
		}
		for rel, id := range map[string]*int64{main: &f.main, uhd: &f.uhd, cut: &f.cut, other: &f.other, clip: &f.clipFile} {
			if k, ok := known[rel]; ok {
				*id = k.ID
			}
		}
	}
	f.token = ts.signIn(t, "ada", true, "tv")
	for _, c := range f.cards(t, f.films.ID) {
		if c.Title == "Amber Atlas" {
			f.film = c.ID
		}
	}
	f.clip = f.cards(t, f.videos.ID)[0].ID
	return f
}

func (f *fieldsFixture) cards(t *testing.T, library int64) []cardBody {
	t.Helper()
	var page itemsPage
	if rec := f.call(t, "GET", "/api/v1/items?library="+idStr(library), f.token, "", nil, &page); rec.Code != 200 {
		t.Fatalf("library %d: %d", library, rec.Code)
	}
	return page.Items
}

func (f *fieldsFixture) card(t *testing.T, library, id int64) cardBody {
	t.Helper()
	for _, c := range f.cards(t, library) {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("no card %d in library %d", id, library)
	return cardBody{}
}

// playOf reads a card's play as one line, to compare.
func playOf(c cardBody) string {
	if c.Play == nil {
		return "none"
	}
	b, _ := json.Marshal(c.Play)
	return string(b)
}

func fileOf(c cardBody) int64 {
	if c.State == nil || c.State.FileID == nil {
		return 0
	}
	return *c.State.FileID
}

// TestAFilmsVersions: a film's card plays its main version, the first of
// the detail's files, and says how many versions it has; a state saved
// from another version reads back that file, everywhere a state is shown,
// through a mark and its Undo; the files a library holds are counted by
// format (docs/04-api.md, sections 2.1, 2.2, 4.1, 5 and 7.7).
func TestAFilmsVersions(t *testing.T) {
	f := newFieldsFixture(t)
	ctx := context.Background()
	film := f.card(t, f.films.ID, f.film)
	if want := `{"file_id":` + idStr(f.main) + `,"codec":"h264","profile":"High","bit_depth":8,"hdr":null,"versions":3}`; playOf(film) != want {
		t.Fatalf("the film plays %s, want %s", playOf(film), want)
	}
	if fileOf(film) != 0 || film.State == nil {
		t.Fatalf("a film never played has a file: %+v", film.State)
	}
	d := f.detail(t, f.token, f.film)
	var order []int64
	for _, file := range *d.Files {
		order = append(order, file.ID)
	}
	if len(order) != 3 || order[0] != f.main || order[1] != f.uhd || order[2] != f.cut || playOf(d.cardBody) != playOf(film) {
		t.Fatalf("the detail's files %v, want %d %d %d; its play %s", order, f.main, f.uhd, f.cut, playOf(d.cardBody))
	}
	clip := f.card(t, f.videos.ID, f.clip)
	if want := `{"file_id":` + idStr(f.clipFile) + `,"codec":"hevc","profile":"Main","bit_depth":8,"hdr":null,"versions":1}`; playOf(clip) != want {
		t.Fatalf("the home video plays %s, want %s", playOf(clip), want)
	}

	// The formats each library holds, the most files first.
	var libs struct {
		Libraries []map[string]json.RawMessage `json:"libraries"`
	}
	f.call(t, "GET", "/api/v1/libraries", f.token, "", nil, &libs)
	if got := string(libs.Libraries[0]["formats"]); got != `[{"codec":"h264","bit_depth":8,"files":3},{"codec":"hevc","bit_depth":10,"files":1}]` {
		t.Fatalf("the films' formats: %s", got)
	}
	if got := string(libs.Libraries[1]["formats"]); got != `[{"codec":"hevc","bit_depth":8,"files":1}]` {
		t.Fatalf("the home videos' formats: %s", got)
	}

	// Watched on the 2160p version: the state is in that file.
	report := map[string]any{"session": "s1", "seq": 1, "item_id": f.film, "file_id": f.uhd, "state": "playing", "mode": "direct",
		"position_ms": 1_200_000}
	if code := f.call(t, "POST", "/api/v1/progress", f.token, "", report, nil).Code; code != 204 {
		t.Fatalf("progress: %d", code)
	}
	film = f.card(t, f.films.ID, f.film)
	if fileOf(film) != f.uhd || film.State.PositionMS != 1_200_000 || film.Play.FileID != f.main {
		t.Fatalf("after a playback of 2160p: state %+v, play %s", film.State, playOf(film))
	}
	if s := f.state(t, f.token, f.film); s.FileID == nil || *s.FileID != f.uhd {
		t.Fatalf("the detail's state: %+v", s)
	}
	var home struct {
		Continue []cardBody `json:"continue"`
	}
	f.call(t, "GET", "/api/v1/home", f.token, "", nil, &home)
	if len(home.Continue) != 1 || fileOf(home.Continue[0]) != f.uhd || playOf(home.Continue[0]) != playOf(film) {
		t.Fatalf("Continue watching: %+v", home.Continue)
	}
	c := newCopy()
	f.sync(t, f.token, 2000, c)
	if s := string(c.state[f.film]); !strings.Contains(s, `"file_id":`+idStr(f.uhd)+`,`) {
		t.Fatalf("the feed's state: %s", s)
	}

	// A mark keeps the file, and says what it was in previous.
	var prev struct {
		Previous []map[string]any `json:"previous"`
	}
	f.call(t, "PUT", "/api/v1/items/"+idStr(f.film)+"/played?return=previous", f.token, "", nil, &prev)
	if len(prev.Previous) != 1 || prev.Previous[0]["file_id"] != float64(f.uhd) || prev.Previous[0]["position_ms"] != float64(1_200_000) {
		t.Fatalf("previous: %+v", prev.Previous)
	}
	if s := f.state(t, f.token, f.film); !s.Played || s.FileID == nil || *s.FileID != f.uhd {
		t.Fatalf("after the mark: %+v", s)
	}
	// Undo puts the position back in its file.
	undo := func(fileID any) stateBody {
		t.Helper()
		entry := map[string]any{}
		for k, v := range prev.Previous[0] {
			entry[k] = v
		}
		entry["file_id"] = fileID
		if code := f.call(t, "PUT", "/api/v1/items/state", f.token, "", map[string]any{"states": []any{entry}}, nil).Code; code != 204 {
			t.Fatalf("undo with file %v: %d", fileID, code)
		}
		return f.state(t, f.token, f.film)
	}
	if s := undo(prev.Previous[0]["file_id"]); s.Played || s.PositionMS != 1_200_000 || s.FileID == nil || *s.FileID != f.uhd {
		t.Fatalf("after the undo: %+v", s)
	}
	// Undo writes a file of the item, and keeps the file the state has for
	// null, for one that is not the item's, and for none.
	if s := undo(f.cut); s.FileID == nil || *s.FileID != f.cut {
		t.Fatalf("undo with the Directors Cut: %+v", s)
	}
	for _, other := range []any{nil, f.other, f.clipFile, 999_999} {
		if s := undo(other); s.FileID == nil || *s.FileID != f.cut {
			t.Fatalf("undo with %v: %+v, want the file kept", other, s)
		}
	}
	if code := f.call(t, "PUT", "/api/v1/items/state", f.token, "",
		map[string]any{"states": []any{map[string]any{"item_id": f.film, "position_ms": 0, "played": false, "play_count": 0,
			"last_played_at": nil, "file_id": -1}}}, nil).Code; code != 400 {
		t.Fatalf("undo with a file below 0: %d", code)
	}

	// The main version goes missing: the card plays the first version whose
	// files are all there, and is sent again. The feed counts versions
	// that are missing too, as the detail lists them.
	f.applyAndBuild(t, f.films, db.ScanChanges{Missing: []int64{f.main}}, 0)
	f.sync(t, f.token, 2000, c)
	var sent cardBody
	if err := json.Unmarshal(c.items[f.film], &sent); err != nil {
		t.Fatal(err)
	}
	if want := `{"file_id":` + idStr(f.uhd) + `,"codec":"hevc","profile":"Main 10","bit_depth":10,"hdr":"hdr10","versions":3}`; playOf(sent) != want {
		t.Fatalf("with the main version missing, the feed's film plays %s, want %s", playOf(sent), want)
	}
	f.call(t, "GET", "/api/v1/libraries", f.token, "", nil, &libs)
	if got := string(libs.Libraries[0]["formats"]); got != `[{"codec":"h264","bit_depth":8,"files":2},{"codec":"hevc","bit_depth":10,"files":1}]` {
		t.Fatalf("the films' formats with a file missing: %s", got)
	}

	// The file the state names is deleted, 30 days after it went missing:
	// the state names no file, and is sent again to say so.
	f.applyAndBuild(t, f.films, db.ScanChanges{Missing: []int64{f.cut}}, 0)
	f.sync(t, f.token, 2000, c)
	before := c.latest
	f.advance(time.Second)
	f.applyAndBuild(t, f.films, db.ScanChanges{}, f.now().UnixMilli())
	var page changesPage
	f.call(t, "GET", "/api/v1/changes?since="+idStr(before)+"&epoch="+c.epoch, f.token, "", nil, &page)
	found := false
	for _, raw := range page.State {
		if decodeRow(t, raw).ItemID == f.film {
			found = strings.Contains(string(raw), `"file_id":null`)
		}
	}
	if !found {
		t.Fatalf("the feed after the file went: %+v", page.State)
	}
	if s := f.state(t, f.token, f.film); s.FileID != nil || s.PositionMS != 1_200_000 {
		t.Fatalf("the state after its file went: %+v", s)
	}
	if n, err := f.db.Seq(ctx); err != nil || n <= before {
		t.Fatalf("the sequence %d, from %d: %v", n, before, err)
	}
}

// TestHomesCardsCarryPlay: every card of a film or an episode on Home, in
// each of its rows, carries what Play starts with, which is the first of
// its detail's files; a film whose only file could not be read has none,
// and neither has a series (docs/04-api.md, sections 2.1 and 4.2).
func TestHomesCardsCarryPlay(t *testing.T) {
	b := newBrowse(t)
	// The fixture's files were found now, by the real clock: the test
	// clock starts there too, so that they are recently added.
	b.clockMu.Lock()
	b.clock = time.Now()
	b.clockMu.Unlock()
	comets, eps := b.film(t, "Paper Comets"), b.episodes(t)
	// Continue watching, Next up and My list each get a card.
	report := map[string]any{"session": "s1", "seq": 1, "item_id": comets.ID, "file_id": (*b.detail(t, b.token, comets.ID).Files)[0].ID,
		"state": "playing", "mode": "direct", "position_ms": 40_000}
	if code := b.call(t, "POST", "/api/v1/progress", b.token, "", report, nil).Code; code != 204 {
		t.Fatalf("progress: %d", code)
	}
	b.call(t, "PUT", "/api/v1/items/"+idStr(eps[0].ID)+"/played", b.token, "", nil, nil)
	b.call(t, "PUT", "/api/v1/items/"+idStr(b.film(t, "The Salt Road").ID)+"/list", b.token, "", nil, nil)

	var home map[string][]cardBody
	b.call(t, "GET", "/api/v1/home", b.token, "", nil, &home)
	seen := map[string]int{}
	for row, cards := range home {
		for _, c := range cards {
			switch {
			case c.Type == "series":
				if c.Play != nil {
					t.Errorf("%s: a series with play %s", row, playOf(c))
				}
			case c.Title == "Broken Lantern":
				seen["unreadable"]++
				if c.Play != nil {
					t.Errorf("%s: a film whose file could not be read plays %s", row, playOf(c))
				}
			default:
				files := b.detail(t, b.token, c.ID).Files
				if c.Play == nil || files == nil || c.Play.FileID != (*files)[0].ID || c.Play.Codec == nil || *c.Play.Codec != "h264" ||
					c.Play.BitDepth == nil || *c.Play.BitDepth != 8 || c.Play.Versions != 1 {
					t.Errorf("%s: %s %q plays %s", row, c.Type, c.Title, playOf(c))
				}
				seen[row]++
			}
		}
	}
	for _, row := range []string{"continue", "next_up", "recent", "list", "unreadable"} {
		if seen[row] == 0 {
			t.Errorf("no card that plays in %s: %+v", row, home[row])
		}
	}
}
