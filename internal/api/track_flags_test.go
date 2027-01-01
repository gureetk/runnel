// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/library"
	"github.com/gureetk/runnel/internal/model"
	"github.com/gureetk/runnel/internal/probe"
	"github.com/gureetk/runnel/internal/scan"
	"github.com/gureetk/runnel/internal/tasks"
	tm "github.com/gureetk/runnel/internal/testmedia"
)

// dualAudioShow is a series of two episodes, each a Matroska file that
// has what a dual-audio release has: the original audio and an English
// dub in 5.1 and in stereo, a commentary, and three subtitle tracks that
// are all English, "Full", "Signs & Songs" and a forced one. The tracks
// are generated, with invented titles.
func dualAudioShow(t *testing.T) *browse {
	t.Helper()
	b := newBrowseWith(t,
		"Paper Lantern (2020)/Season 01/Paper Lantern - S01E01.mkv",
		"Paper Lantern (2020)/Season 01/Paper Lantern - S01E02.mkv")
	dir := t.TempDir()
	srt := filepath.Join(dir, "lines.srt")
	os.WriteFile(srt, []byte("1\n00:00:00,200 --> 00:00:00,800\nAn invented line\n"), 0o644)
	for _, name := range []string{"S01E01", "S01E02"} {
		out := filepath.Join(b.shows, "Paper Lantern (2020)", "Season 01", "Paper Lantern - "+name+".mkv")
		tm.Make(t, out, tm.Join(tm.Video("1"), tm.Tone("440", "1"), tm.Tone("550", "1"), tm.Tone("660", "1"), tm.Tone("770", "1"),
			[]string{"-i", srt, "-i", srt, "-i", srt},
			[]string{"-map", "0:v", "-map", "1:a", "-map", "2:a", "-map", "3:a", "-map", "4:a", "-map", "5:s", "-map", "6:s", "-map", "7:s",
				"-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", "-ac:a:0", "2", "-ac:a:1", "6", "-ac:a:2", "2", "-ac:a:3", "2", "-c:s", "srt",
				"-metadata:s:a:0", "language=jpn", "-metadata:s:a:0", "title=Japanese 2.0",
				"-metadata:s:a:1", "language=eng", "-metadata:s:a:1", "title=English 5.1",
				"-metadata:s:a:2", "language=eng", "-metadata:s:a:2", "title=English 2.0",
				"-metadata:s:a:3", "language=eng", "-metadata:s:a:3", "title=Director's Commentary",
				"-metadata:s:s:0", "language=eng", "-metadata:s:s:0", "title=Full",
				"-metadata:s:s:1", "language=eng", "-metadata:s:s:1", "title=Signs & Songs",
				"-metadata:s:s:2", "language=eng", "-metadata:s:s:2", "title=Foreign parts only",
				"-disposition:a:0", "default+original", "-disposition:a:1", "dub", "-disposition:a:2", "dub", "-disposition:a:3", "comment",
				"-disposition:s:0", "default", "-disposition:s:1", "0", "-disposition:s:2", "forced"})...)
	}
	tm.Settle(t, b.shows)
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := scan.New(b.db, logger)
	_, ffprobe := tm.Tools(t)
	q := tasks.New(b.db, tasks.NewGate(), logger)
	q.Register(scan.NewProbes(b.db, probe.New(ffprobe, 2), logger).Kind())
	s.Built = func(ctx context.Context, id int64, scope db.Scope, _ db.Allowed) error {
		_, err := library.BuildIn(ctx, b.db, id, scope, 1)
		return err
	}
	lib, err := b.db.Library(ctx, 2, db.AllAccess())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ScanLibrary(ctx, lib); err != nil {
		t.Fatal(err)
	}
	if err := q.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	return b
}

// trackFacts is what a client has of a track: the facts of the file's
// detail, in the file's order.
type trackFacts struct {
	idx      int
	lang     string
	title    string
	channels int
	deflt    bool
	forced   bool
	comment  bool
}

func audioFacts(f fileBody) []trackFacts {
	var out []trackFacts
	for _, a := range f.Audio {
		out = append(out, trackFacts{idx: *a.Idx, lang: textOf(a.Lang), title: textOf(a.Title), channels: *a.Channels,
			deflt: a.Default, forced: a.Forced, comment: a.Comment})
	}
	return out
}

func subtitleFacts(f fileBody) []trackFacts {
	var out []trackFacts
	for _, s := range f.Subtitles {
		out = append(out, trackFacts{idx: *s.Idx, lang: textOf(s.Lang), title: textOf(s.Title), deflt: s.Default, forced: s.Forced, comment: s.Comment})
	}
	return out
}

// textOf is a text that may be null, with null as "".
func textOf(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// choiceFacts is a track choice for one kind of track, as a client reads
// it from prefs: the language, the title, the channels (audio) and the
// forced flag (subtitles). Empty, 0 and nil are null.
type choiceFacts struct {
	lang     string
	title    string
	channels int
	forced   *bool
	forcedOn bool // sub_mode is "forced"
	subtitle bool
}

// startOn is the rule of docs/10-clients.md, section 3, item 5, as a
// client applies it: which track the next episode starts on, or nil when
// the choice names none in this file and the file's default plays. It
// lives here and not in the server, which states facts and leaves the
// choice to the client; the test holds that the server sends what the
// rule reads.
func startOn(tracks []trackFacts, c choiceFacts) *trackFacts {
	var left []trackFacts
	// A choice with no language that records what a track looked like was
	// made of a track that names none.
	recorded := c.title != "" || (!c.subtitle && c.channels != 0) || (c.subtitle && c.forced != nil)
	unnamed := func(lang string) bool { return lang == "" || lang == "und" }
	for _, tr := range tracks {
		named := !unnamed(c.lang) && tr.lang == c.lang
		none := unnamed(c.lang) && (c.lang == "und" || recorded) && unnamed(tr.lang)
		if (named || none) && !tr.comment {
			left = append(left, tr)
		}
	}
	if len(left) == 0 {
		return nil
	}
	if c.title != "" {
		var same []trackFacts
		for _, tr := range left {
			if strings.EqualFold(strings.TrimSpace(tr.title), strings.TrimSpace(c.title)) {
				same = append(same, tr)
			}
		}
		if len(same) == 0 {
			// The most words in common, and none shared drops nothing.
			best := 0
			for _, tr := range left {
				best = max(best, commonWords(tr.title, c.title))
			}
			if best > 0 {
				for _, tr := range left {
					if commonWords(tr.title, c.title) == best {
						same = append(same, tr)
					}
				}
			}
		}
		if len(same) > 0 {
			left = same
		}
	}
	keep := func(want func(trackFacts) bool) {
		var kept []trackFacts
		for _, tr := range left {
			if want(tr) {
				kept = append(kept, tr)
			}
		}
		if len(kept) > 0 {
			left = kept
		}
	}
	switch {
	case !c.subtitle && c.channels != 0:
		keep(func(tr trackFacts) bool { return tr.channels == c.channels })
	case c.subtitle && c.forced != nil:
		keep(func(tr trackFacts) bool { return tr.forced == *c.forced })
	case c.subtitle:
		keep(func(tr trackFacts) bool { return tr.forced == c.forcedOn })
	}
	return &left[0]
}

// commonWords counts the words, runs of letters and digits, that two
// titles share, ignoring case.
func commonWords(a, b string) int {
	words := func(s string) []string {
		return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	}
	n, other := 0, words(b)
	for _, w := range words(a) {
		if slices.Contains(other, w) {
			n++
		}
	}
	return n
}

// TestNextEpisodeStartsOnTheChosenTrack: a series whose files have two
// English subtitle tracks, a dub in two layouts and a commentary. The
// person picks the second subtitle track and the stereo dub in the first
// episode; the call is made from what the file's detail said of those
// tracks. The next episode's detail then names them, and the rule of
// docs/10-clients.md applied to its tracks starts on them, where the
// languages alone would have started on "Full" and on the 5.1 dub.
func TestNextEpisodeStartsOnTheChosenTrack(t *testing.T) {
	b := dualAudioShow(t)
	series := b.series(t)
	var page itemsPage
	b.call(t, "GET", "/api/v1/items?series="+idStr(series.ID)+"&type=episode", b.token, "", nil, &page)
	if len(page.Items) != 2 {
		t.Fatalf("episodes %+v", page.Items)
	}
	first := b.detail(t, b.token, page.Items[0].ID)
	if first.Next == nil || first.Next.ID != page.Items[1].ID || first.Files == nil || len(*first.Files) != 1 {
		t.Fatalf("the first episode: next %+v, files %+v", first.Next, first.Files)
	}
	file := (*first.Files)[0]

	// The file's detail sends the flags of each track.
	type flags struct{ comment, original, dub bool }
	var audio []flags
	for _, a := range file.Audio {
		audio = append(audio, flags{a.Comment, a.Original, a.Dub})
	}
	if want := []flags{{false, true, false}, {false, false, true}, {false, false, true}, {true, false, false}}; !slices.Equal(audio, want) {
		t.Fatalf("audio flags %+v, want %+v", audio, want)
	}
	tracks := audioFacts(file)
	if len(tracks) != 4 || tracks[1].title != "English 5.1" || tracks[1].channels != 6 || tracks[2].channels != 2 || !tracks[3].comment {
		t.Fatalf("audio %+v", tracks)
	}
	subs := subtitleFacts(file)
	if len(subs) != 3 || subs[0].title != "Full" || subs[1].title != "Signs & Songs" || subs[1].lang != "eng" || subs[1].forced ||
		!subs[2].forced || !subs[0].deflt {
		t.Fatalf("subtitles %+v", subs)
	}

	// Before any choice the next episode's tracks come from the defaults.
	if p := b.detail(t, b.token, first.Next.ID).Prefs; p == nil || p.SubTitle != nil || p.SubForced != nil || p.AudioChannels != nil {
		t.Fatalf("before a choice: %+v", p)
	}

	// The person picks the second English subtitle track and the stereo
	// dub, which is the second of the English audio tracks too, and the
	// player sends what it knew of both.
	pickedAudio, pickedSub := file.Audio[2], file.Subtitles[1]
	body := map[string]any{"audio_lang": pickedAudio.Lang, "audio_title": pickedAudio.Title, "audio_channels": pickedAudio.Channels,
		"sub_lang": pickedSub.Lang, "sub_title": pickedSub.Title, "sub_forced": pickedSub.Forced, "sub_mode": "on"}
	var feedBefore struct{ Latest int64 }
	b.call(t, "GET", "/api/v1/changes?since=0", b.token, "", nil, &feedBefore)
	if rec := b.call(t, "PUT", "/api/v1/items/"+idStr(series.ID)+"/prefs", b.token, "", body, nil); rec.Code != 204 {
		t.Fatalf("the choice: %d %s", rec.Code, rec.Body.String())
	}

	// The next episode arrives with them.
	next := b.detail(t, b.token, first.Next.ID)
	p := next.Prefs
	if p == nil || textOf(p.AudioLang) != "eng" || textOf(p.AudioTitle) != "English 2.0" || p.AudioChannels == nil || *p.AudioChannels != 2 ||
		textOf(p.SubLang) != "eng" || textOf(p.SubTitle) != "Signs & Songs" || p.SubForced == nil || *p.SubForced || textOf(p.SubMode) != "on" {
		t.Fatalf("the next episode's prefs: %s", mustJSON(p))
	}
	if next.Files == nil || len(*next.Files) != 1 {
		t.Fatalf("the next episode's files %+v", next.Files)
	}
	nextFile := (*next.Files)[0]
	nextAudio, nextSubs := audioFacts(nextFile), subtitleFacts(nextFile)

	// Applied to its tracks, the rule starts on the ones chosen.
	audioChoice := choiceFacts{lang: textOf(p.AudioLang), title: textOf(p.AudioTitle), channels: *p.AudioChannels}
	subChoice := choiceFacts{lang: textOf(p.SubLang), title: textOf(p.SubTitle), forced: p.SubForced, subtitle: true}
	if got := startOn(nextAudio, audioChoice); got == nil || got.title != "English 2.0" || got.idx != nextAudio[2].idx {
		t.Fatalf("the audio starts on %+v", got)
	}
	if got := startOn(nextSubs, subChoice); got == nil || got.title != "Signs & Songs" || got.idx != nextSubs[1].idx {
		t.Fatalf("the subtitles start on %+v", got)
	}
	// By language alone, as before, it was the first of the language: the wrong one.
	if got := startOn(nextSubs, choiceFacts{lang: "eng", subtitle: true}); got == nil || got.title != "Full" {
		t.Fatalf("by language alone the subtitles start on %+v", got)
	}
	if got := startOn(nextAudio, choiceFacts{lang: "eng"}); got == nil || got.title != "English 5.1" {
		t.Fatalf("by language alone the audio starts on %+v", got)
	}

	// The feed carries the choice with its tracks, at one sequence value.
	var feed struct {
		Prefs []changedPrefsBody `json:"prefs"`
	}
	b.call(t, "GET", "/api/v1/changes?since=0", b.token, "", nil, &feed)
	if len(feed.Prefs) != 1 || feed.Prefs[0].SeriesID != series.ID || !sameJSON(feed.Prefs[0].prefsBody, *p) || feed.Prefs[0].Seq <= feedBefore.Latest {
		t.Fatalf("the feed's prefs: %s", mustJSON(feed.Prefs))
	}
	var all struct {
		Series []seriesPrefsBody `json:"series"`
	}
	b.call(t, "GET", "/api/v1/auth/me/prefs", b.token, "", nil, &all)
	if len(all.Series) != 1 || !sameJSON(all.Series[0].prefsBody, *p) {
		t.Fatalf("the settings page's list: %s", mustJSON(all.Series))
	}

	// A choice of languages, as a client that does not send the rest makes
	// it, replaces the whole choice: the titles do not outlive it.
	langs := map[string]any{"audio_lang": "jpn", "sub_lang": "eng", "sub_mode": "on"}
	if rec := b.call(t, "PUT", "/api/v1/items/"+idStr(series.ID)+"/prefs", b.token, "", langs, nil); rec.Code != 204 {
		t.Fatalf("languages: %d", rec.Code)
	}
	lp := b.detail(t, b.token, first.Next.ID).Prefs
	if lp == nil || textOf(lp.AudioLang) != "jpn" || lp.AudioTitle != nil || lp.AudioChannels != nil || lp.SubTitle != nil || lp.SubForced != nil {
		t.Fatalf("languages alone: %s", mustJSON(lp))
	}

	// A reset sends the series' row with every choice null, and the series follows the defaults.
	b.call(t, "PUT", "/api/v1/items/"+idStr(series.ID)+"/prefs", b.token, "", body, nil)
	if rec := b.call(t, "DELETE", "/api/v1/items/"+idStr(series.ID)+"/prefs", b.token, "", nil, nil); rec.Code != 204 {
		t.Fatalf("reset: %d", rec.Code)
	}
	b.call(t, "GET", "/api/v1/changes?since=0", b.token, "", nil, &feed)
	if len(feed.Prefs) != 1 || mustJSONString(feed.Prefs[0].prefsBody) != `{"audio_lang":null,"audio_title":null,"audio_channels":null,"sub_lang":null,"sub_title":null,"sub_forced":null,"sub_mode":null}` {
		t.Fatalf("a reset in the feed: %s", mustJSON(feed.Prefs))
	}
	if rp := b.detail(t, b.token, first.Next.ID).Prefs; rp == nil || rp.SubTitle != nil || rp.AudioTitle != nil || textOf(rp.SubMode) != "auto" {
		t.Fatalf("after a reset: %s", mustJSON(rp))
	}
}

func mustJSONString(v any) string { return string(mustJSON(v)) }

// TestTheRuleFindsTheTrackAChoiceNames holds the rule of
// docs/10-clients.md, section 3, item 5, as startOn applies it, to tracks
// of every shape it meets: it is what the document says, and the first
// app that plays holds itself to its own tests.
func TestTheRuleFindsTheTrackAChoiceNames(t *testing.T) {
	yes, no := true, false
	subs := []trackFacts{
		{idx: 3, lang: "eng", title: "Full", deflt: true},
		{idx: 4, lang: "eng", title: "Signs & Songs"},
		{idx: 5, lang: "eng", title: "Foreign parts only", forced: true},
		{idx: 6, lang: "fre", title: "Complets"},
		{idx: 7, lang: "eng", title: "Commentary", comment: true},
	}
	audio := []trackFacts{
		{idx: 1, lang: "jpn", title: "Japanese 2.0", channels: 2, deflt: true},
		{idx: 2, lang: "eng", title: "English 2.0", channels: 2},
		{idx: 8, lang: "eng", channels: 6},
		{idx: 9, lang: "eng", title: "Commentary", channels: 2, comment: true},
	}
	for _, c := range []struct {
		name   string
		tracks []trackFacts
		choice choiceFacts
		want   int // idx; 0: the file's default plays
	}{
		{"a language alone, a subtitle: the first that is not forced", subs, choiceFacts{lang: "eng", subtitle: true}, 3},
		{"a language alone with forced subtitles asked for: the forced one", subs, choiceFacts{lang: "eng", subtitle: true, forcedOn: true}, 5},
		{"the title", subs, choiceFacts{lang: "eng", title: "Signs & Songs", forced: &no, subtitle: true}, 4},
		{"the title, in other letters and with spaces around it", subs, choiceFacts{lang: "eng", title: "  signs & SONGS ", subtitle: true}, 4},
		{"the title nearest: more words in common", subs, choiceFacts{lang: "eng", title: "Signs and Songs (2)", subtitle: true}, 4},
		{"a title no track shares drops nothing", subs, choiceFacts{lang: "eng", title: "Dialogue", subtitle: true}, 3},
		{"the forced flag", subs, choiceFacts{lang: "eng", forced: &yes, subtitle: true}, 5},
		{"the title wins over the forced flag it was recorded with", subs, choiceFacts{lang: "eng", title: "Full", forced: &yes, subtitle: true}, 3},
		{"another language", subs, choiceFacts{lang: "fre", subtitle: true}, 6},
		{"no track in the language: the file's default plays", subs, choiceFacts{lang: "ger", subtitle: true}, 0},
		{"no language: the file's default plays", subs, choiceFacts{subtitle: true}, 0},
		{"a commentary is never picked, though its title is the choice's", subs, choiceFacts{lang: "eng", title: "Commentary", subtitle: true}, 3},
		{"audio by channels", audio, choiceFacts{lang: "eng", channels: 6}, 8},
		{"audio by title, over channels", audio, choiceFacts{lang: "eng", title: "English 2.0", channels: 6}, 2},
		{"audio by channels where the titles say nothing", audio, choiceFacts{lang: "eng", title: "Dub", channels: 2}, 2},
		{"audio by language alone: the first that is not a commentary", audio, choiceFacts{lang: "eng"}, 2},
	} {
		got := startOn(c.tracks, c.choice)
		switch {
		case c.want == 0 && got != nil, c.want != 0 && (got == nil || got.idx != c.want):
			t.Errorf("%s: starts on %+v, want idx %d", c.name, got, c.want)
		}
	}
}

// TestAPlaybackTokenSetsItsOwnTrackChoices: a track choice is a person's
// own setting, which a playback token makes as a full one does
// (docs/04-api.md, sections 3.2 and 7.8; D62), and the four fields have
// their limits.
func TestAPlaybackTokenSetsItsOwnTrackChoices(t *testing.T) {
	b := newBrowse(t)
	series := b.series(t)
	noor := b.testServer.person(t, "noor", false)
	tv := b.testServer.token(t, noor, "living room", model.ScopePlayback)

	choice := map[string]any{"audio_lang": "jpn", "audio_title": "FLAC 2.0", "audio_channels": 2, "sub_lang": "eng",
		"sub_title": "Signs & Songs", "sub_forced": false, "sub_mode": "on"}
	if rec := b.call(t, "PUT", "/api/v1/items/"+idStr(series.ID)+"/prefs", tv, "", choice, nil); rec.Code != 204 {
		t.Fatalf("a series' choice from a playback token: %d %s", rec.Code, rec.Body.String())
	}
	if rec := b.call(t, "PUT", "/api/v1/auth/me/prefs", tv, "", choice, nil); rec.Code != 204 {
		t.Fatalf("defaults from a playback token: %d %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Defaults prefsBody         `json:"defaults"`
		Series   []seriesPrefsBody `json:"series"`
	}
	b.call(t, "GET", "/api/v1/auth/me/prefs", tv, "", nil, &got)
	var wanted prefsBody
	if err := json.Unmarshal(mustJSON(choice), &wanted); err != nil {
		t.Fatal(err)
	}
	want := mustJSONString(wanted)
	if mustJSONString(got.Defaults) != want || len(got.Series) != 1 || mustJSONString(got.Series[0].prefsBody) != want {
		t.Fatalf("what the token reads back:\n got %s\nwant %s", mustJSON(got), want)
	}
	// It is the person's own, not anyone else's.
	var ada struct {
		Defaults prefsBody `json:"defaults"`
	}
	b.call(t, "GET", "/api/v1/auth/me/prefs", b.token, "", nil, &ada)
	if ada.Defaults.SubTitle != nil || ada.Defaults.AudioChannels != nil {
		t.Fatalf("another person's defaults: %s", mustJSON(ada.Defaults))
	}

	// The limits.
	with := func(k string, v any) map[string]any {
		m := map[string]any{"sub_mode": "on"}
		m[k] = v
		return m
	}
	for _, c := range []struct {
		name string
		body map[string]any
		want int
	}{
		{"a null for each", map[string]any{"sub_mode": "on", "audio_title": nil, "audio_channels": nil, "sub_title": nil, "sub_forced": nil}, 204},
		{"a title of 200 bytes", with("sub_title", strings.Repeat("é", 100)), 204},
		{"a title of 201 bytes", with("sub_title", strings.Repeat("x", 201)), 400},
		{"an empty audio title", with("audio_title", ""), 400},
		{"channels 255", with("audio_channels", 255), 204},
		{"channels 256", with("audio_channels", 256), 400},
		{"channels 0", with("audio_channels", 0), 400},
		{"channels -2", with("audio_channels", -2), 400},
		{"channels 1.5", with("audio_channels", 1.5), 400},
		{"channels as text", with("audio_channels", "2"), 400},
		{"a flag as text", with("sub_forced", "yes"), 400},
		{"a title that is a number", with("audio_title", 5), 400},
	} {
		for _, target := range []string{"/api/v1/items/" + idStr(series.ID) + "/prefs", "/api/v1/auth/me/prefs"} {
			if rec := b.call(t, "PUT", target, tv, "", c.body, nil); rec.Code != c.want {
				t.Errorf("%s, PUT %s: %d %s, want %d", c.name, target, rec.Code, strings.TrimSpace(rec.Body.String()), c.want)
			}
		}
	}
}

// TestTheFeatureNamesTheTrackChoices: the server says that it keeps the
// tracks of a choice, by the name of docs/04-api.md, section 3.1.
func TestTheFeatureNamesTheTrackChoices(t *testing.T) {
	ts := newTestServer(t)
	var got struct {
		API struct {
			Features []string `json:"features"`
		} `json:"api"`
	}
	ts.do(t, "GET", "/api/v1/server", nil, &got)
	if !slices.Contains(got.API.Features, "track_flags") {
		t.Fatalf("features %v", got.API.Features)
	}
}

// TestTrackChoiceCases holds the rule, as startOn writes it, to the cases
// that every app is held to.
func TestTrackChoiceCases(t *testing.T) {
	raw, err := os.ReadFile("testdata/track_choice.json")
	if err != nil {
		t.Fatal(err)
	}
	type facts struct {
		Lang       string `json:"lang"`
		Title      string `json:"title"`
		Channels   int    `json:"channels"`
		Forced     *bool  `json:"forced"`
		ForcedOnly bool   `json:"forced_only"`
		Comment    bool   `json:"comment"`
		Default    bool   `json:"default"`
	}
	type levelCase struct {
		Name      string       `json:"name"`
		Audio     []facts      `json:"audio"`
		Subtitles []facts      `json:"subtitles"`
		Levels    []caseChoice `json:"levels"`
		Audible   *int         `json:"want_audio"`
		Subtitle  *int         `json:"want_subtitle"`
	}
	var file struct {
		About  string      `json:"about"`
		Levels []levelCase `json:"levels"`
		Cases  []struct {
			Name   string  `json:"name"`
			Kind   string  `json:"kind"`
			Tracks []facts `json:"tracks"`
			Choice facts   `json:"choice"`
			Want   *int    `json:"want"`
		} `json:"cases"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		t.Fatal(err)
	}
	if len(file.Cases) == 0 || len(file.Levels) == 0 {
		t.Fatal("no cases")
	}
	tracksOf := func(in []facts) []trackFacts {
		var tracks []trackFacts
		for i, tr := range in {
			tracks = append(tracks, trackFacts{idx: i, lang: tr.Lang, title: tr.Title, channels: tr.Channels,
				deflt: tr.Default, forced: tr.Forced != nil && *tr.Forced, comment: tr.Comment})
		}
		return tracks
	}
	for _, c := range file.Cases {
		got := startOn(tracksOf(c.Tracks), choiceFacts{lang: c.Choice.Lang, title: c.Choice.Title, channels: c.Choice.Channels,
			forced: c.Choice.Forced, forcedOn: c.Choice.ForcedOnly, subtitle: c.Kind == "subtitle"})
		switch {
		case c.Want == nil && got != nil:
			t.Errorf("%s: track %d, want none", c.Name, got.idx)
		case c.Want != nil && (got == nil || got.idx != *c.Want):
			t.Errorf("%s: %+v, want track %d", c.Name, got, *c.Want)
		}
	}
	at := func(tr *trackFacts) string {
		if tr == nil {
			return "none"
		}
		return strconv.Itoa(tr.idx)
	}
	want := func(i *int) string {
		if i == nil {
			return "none"
		}
		return strconv.Itoa(*i)
	}
	// Every level of the document is in a case as the one that is asked first.
	first := map[string]bool{}
	for _, c := range file.Levels {
		audio, subtitle := startOnLevels(tracksOf(c.Audio), tracksOf(c.Subtitles), c.Levels)
		if at(audio) != want(c.Audible) || at(subtitle) != want(c.Subtitle) {
			t.Errorf("%s: audio %s and subtitles %s, want %s and %s", c.Name, at(audio), at(subtitle), want(c.Audible), want(c.Subtitle))
		}
		first[c.Levels[0].Level] = true
	}
	for _, l := range []string{db.LevelSeason, db.LevelSeries, db.LevelLibrary, db.LevelGeneral} {
		if !first[l] {
			t.Errorf("no case starts at the level %q", l)
		}
	}
}

// caseChoice is a level's choice, as prefs and prefs_fallback give it.
type caseChoice struct {
	Level         string `json:"level"`
	AudioLang     string `json:"audio_lang"`
	AudioTitle    string `json:"audio_title"`
	AudioChannels int    `json:"audio_channels"`
	SubLang       string `json:"sub_lang"`
	SubTitle      string `json:"sub_title"`
	SubForced     *bool  `json:"sub_forced"`
	SubMode       string `json:"sub_mode"`
}

// startOnLevels is the second part of the rule, which choice is used, as
// the document gives its steps: the audio and the subtitle track that a
// playback starts on, nil for none. It is written from the document, apart
// from the web player's, so that the cases are held by two readings of it.
func startOnLevels(audio, subtitles []trackFacts, levels []caseChoice) (*trackFacts, *trackFacts) {
	pick := func(tracks []trackFacts, fits ...func(trackFacts) bool) *trackFacts {
		for _, fit := range fits {
			for i := range tracks {
				if fit(tracks[i]) {
					return &tracks[i]
				}
			}
		}
		return nil
	}
	isDefault := func(tr trackFacts) bool { return tr.deflt && !tr.comment }
	usual := pick(audio, isDefault, func(tr trackFacts) bool { return !tr.comment }, func(trackFacts) bool { return true })
	plays := usual
	for _, l := range levels {
		if tr := startOn(audio, choiceFacts{lang: l.AudioLang, title: l.AudioTitle, channels: l.AudioChannels}); tr != nil {
			plays = tr
			break
		}
	}

	same := func(a, b string) bool { return strings.TrimPrefix(a, "und") == strings.TrimPrefix(b, "und") }
	// inTheirs is step 5: whether the audio that plays is in the language
	// of the first level from this one down that names an audio track, or
	// else of the first of all that does.
	inTheirs := func(from int) bool {
		if plays == nil {
			return true
		}
		for _, l := range slices.Concat(levels[from:], levels[:from]) {
			if l.AudioLang == "" && l.AudioTitle == "" && l.AudioChannels == 0 {
				continue
			}
			if !same(l.AudioLang, "") {
				return same(plays.lang, "") || plays.lang == l.AudioLang
			}
			break
		}
		return plays.idx == usual.idx
	}
	forcedIn := func(l caseChoice, lang string) *trackFacts {
		var forced []trackFacts
		for _, tr := range subtitles {
			if tr.forced {
				forced = append(forced, tr)
			}
		}
		if lang == "" {
			lang = "und"
		}
		return startOn(forced, choiceFacts{lang: lang, title: l.SubTitle, forcedOn: true, subtitle: true})
	}
	var decides *caseChoice
	for i, l := range levels {
		skipped := l.SubLang == "" && l.SubTitle == "" && l.SubForced == nil
		switch {
		case l.SubMode == "forced" && l.SubLang == "":
			spoken := ""
			if plays != nil && !same(plays.lang, "") {
				spoken = plays.lang
			}
			tr := forcedIn(l, spoken)
			if tr == nil && spoken == "" {
				tr = pick(subtitles, func(tr trackFacts) bool { return tr.forced && isDefault(tr) })
			}
			return plays, tr
		case l.SubMode == "forced":
			if pick(subtitles, func(tr trackFacts) bool { return !tr.comment && same(tr.lang, l.SubLang) }) != nil {
				return plays, forcedIn(l, l.SubLang)
			}
		case l.SubMode != "on" && l.SubMode != "auto":
			return plays, nil
		case skipped:
			continue
		case l.SubMode == "auto" && inTheirs(i):
			return plays, nil
		default:
			if tr := startOn(subtitles, choiceFacts{lang: l.SubLang, title: l.SubTitle, forced: l.SubForced, subtitle: true}); tr != nil {
				return plays, tr
			}
		}
		if decides == nil {
			decides = &levels[i]
		}
	}
	last := levels[len(levels)-1]
	if decides == nil && last.SubMode == "auto" && inTheirs(0) || decides != nil && decides.SubMode == "forced" {
		return plays, nil
	}
	return plays, pick(subtitles, isDefault, func(tr trackFacts) bool { return !tr.forced && !tr.comment })
}
