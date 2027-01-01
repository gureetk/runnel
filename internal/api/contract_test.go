// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gureetk/runnel/internal/play"
)

// This file holds the server to the first rule of docs/04-api.md, section 1
// (D61): a client takes a value it does not know, in any list that the
// document gives, as "other", ignores a field it does not know, and fails
// neither a page nor a sync on either. The server cannot give a value it
// does not know, so the test does what a newer server would do to the
// answers of this one, and reads them as a client does.

// other is what a client makes of a value that is not in its list.
const other = "other"

// open reads a string out of a list that may grow: a value in known stays
// itself, and any other is other. The way a client's decoder is told to
// read an enum that has a fallback.
func open(b []byte, known []string) (string, error) {
	if string(b) == "null" {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return "", err
	}
	if slices.Contains(known, s) {
		return s, nil
	}
	return other, nil
}

// The lists a client holds, as the document gives them when the client is
// written (sections 2.1, 4.1 and 9, and what the probe names).
var (
	itemTypes    = []string{"movie", "series", "season", "episode", "collection", "video"}
	libraryKinds = []string{"movies", "shows", "mixed", "videos"}
	codecNames   = []string{"h264", "hevc", "av1", "vp9", "mpeg4", "aac", "ac3", "eac3", "flac", "opus", "mp3", "dts", "truehd", "subrip", "ass", "webvtt"}
	hdrKinds     = []string{"hdr10", "hlg", "dv"}
	reviewWhys   = []string{"no_results", "low_score", "too_close", "id_not_found", "unmapped", "unlisted", "not_searched", "unnumbered"}
)

type (
	itemType    string
	libraryKind string
	codecName   string
	hdrKind     string
	reviewWhy   string
	errorCode   string
)

func (t *itemType) UnmarshalJSON(b []byte) (err error) {
	s, err := open(b, itemTypes)
	*t = itemType(s)
	return err
}

func (t *libraryKind) UnmarshalJSON(b []byte) (err error) {
	s, err := open(b, libraryKinds)
	*t = libraryKind(s)
	return err
}

func (t *codecName) UnmarshalJSON(b []byte) (err error) {
	s, err := open(b, codecNames)
	*t = codecName(s)
	return err
}

func (t *hdrKind) UnmarshalJSON(b []byte) (err error) {
	s, err := open(b, hdrKinds)
	*t = hdrKind(s)
	return err
}

func (t *reviewWhy) UnmarshalJSON(b []byte) (err error) {
	s, err := open(b, reviewWhys)
	*t = reviewWhy(s)
	return err
}

// errorCodes is the document's list of codes, section 9, which is what a
// client is written from. A test sets it before it decodes.
var errorCodes []string

func (t *errorCode) UnmarshalJSON(b []byte) (err error) {
	s, err := open(b, errorCodes)
	*t = errorCode(s)
	return err
}

// docErrorCodes reads the codes of section 9 from the document.
func docErrorCodes(t *testing.T) []string {
	t.Helper()
	doc, err := os.ReadFile("../../docs/04-api.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, _ := strings.Cut(string(doc), "\n## 9. Status and error codes")
	section, _, _ = strings.Cut(section, "\n## ")
	var codes []string
	for _, m := range regexp.MustCompile("(?m)^\\| \\d{3} \\| `([a-z_]+)` \\|").FindAllStringSubmatch(section, -1) {
		if !slices.Contains(codes, m[1]) {
			codes = append(codes, m[1])
		}
	}
	if len(codes) < 20 {
		t.Fatalf("section 9 gave %d codes: is the table still read?", len(codes))
	}
	return codes
}

// What a client reads of each answer: the fields it draws from, and nothing
// else. A field it does not read is a field it does not know.

type cvCard struct {
	ID          int64    `json:"id"`
	Type        itemType `json:"type"`
	LibraryID   int64    `json:"library_id"`
	Title       string   `json:"title"`
	SeriesID    *int64   `json:"series_id"`
	SeriesTitle string   `json:"series_title"`
	Season      *int     `json:"season"`
	Available   bool     `json:"available"`
	Play        *struct {
		FileID int64      `json:"file_id"`
		Codec  *codecName `json:"codec"`
		HDR    *hdrKind   `json:"hdr"`
	} `json:"play"`
	Seq int64 `json:"seq"`
}

type cvLibrary struct {
	ID        int64       `json:"id"`
	Name      string      `json:"name"`
	Kind      libraryKind `json:"kind"`
	NewOnHome bool        `json:"new_on_home"`
	Formats   []struct {
		Codec *codecName `json:"codec"`
	} `json:"formats"`
	Seq int64 `json:"seq"`
}

type cvServer struct {
	Product string `json:"product"`
	API     struct {
		Version   int               `json:"version"`
		Revision  int               `json:"revision"`
		Features  []string          `json:"features"`
		MinClient map[string]string `json:"min_client"`
	} `json:"api"`
	Transcode struct {
		Video   []codecName `json:"video"`
		Depth10 []codecName `json:"depth10"`
	} `json:"transcode"`
}

type cvLibraries struct {
	Libraries []cvLibrary `json:"libraries"`
}

type cvPage struct {
	Items []cvCard `json:"items"`
	Next  *string  `json:"next"`
}

type cvDetail struct {
	cvCard
	Files []struct {
		ID    int64 `json:"id"`
		Video *struct {
			Codec codecName `json:"codec"`
			HDR   *hdrKind  `json:"hdr"`
		} `json:"video"`
		Audio []struct {
			Codec *codecName `json:"codec"`
		} `json:"audio"`
		Subtitles []struct {
			Codec *codecName `json:"codec"`
		} `json:"subtitles"`
	} `json:"files"`
}

type cvChanges struct {
	InstanceID string      `json:"instance_id"`
	Epoch      string      `json:"epoch"`
	Since      int64       `json:"since"`
	Upto       int64       `json:"upto"`
	Latest     int64       `json:"latest"`
	Reset      bool        `json:"reset"`
	Items      []cvCard    `json:"items"`
	Deleted    []int64     `json:"deleted"`
	Libraries  []cvLibrary `json:"libraries"`
	LibraryIDs []int64     `json:"library_ids"`
}

type cvHome struct {
	Continue []cvCard `json:"continue"`
	NextUp   []cvCard `json:"next_up"`
	Recent   []cvCard `json:"recent"`
	List     []cvCard `json:"list"`
}

type cvHomePick struct {
	Day   string `json:"day"`
	Count int    `json:"count"`
	Pick  *struct {
		Item           cvCard `json:"item"`
		PlayItem       int64  `json:"play_item"`
		PlayPositionMS int64  `json:"play_position_ms"`
	} `json:"pick"`
}

type cvReview struct {
	Items []struct {
		cvCard
		Why struct {
			Reason reviewWhy `json:"reason"`
		} `json:"why"`
	} `json:"items"`
}

// cvError is how a client reads a failure: the status it got, the code and
// the message, and what a code may bring with it.
type cvError struct {
	Error struct {
		Code    errorCode `json:"code"`
		Message string    `json:"message"`
	} `json:"error"`
	MinClient map[string]string `json:"min_client"`
}

// openFields are the names of the fields whose lists may grow, and
// openLists those of fields that hold such a list.
var (
	openFields = map[string]bool{"type": true, "kind": true, "code": true, "codec": true, "hdr": true, "reason": true}
	openLists  = map[string]bool{"video": true, "depth10": true}
	// dictionaries are fields that hold names for keys, whose values are all
	// of one kind: a new key is a new value of that kind, and not a new
	// field. A newer server adds a key of the same kind, which no test of
	// a fixed answer can say, so nothing is added to them.
	dictionaries = map[string]bool{"min_client": true, "external_ids": true}
)

// isOpenList says whether x is what a field of openLists holds: a list of
// names. A file's video is a list of nothing: it is an object.
func isOpenList(k string, x any) ([]any, bool) {
	l, ok := x.([]any)
	return l, ok && openLists[k]
}

// grow does to an answer what a newer server would: it adds a field that no
// client knows to every object, and gives every field of an open list a
// value that no client knows. With asRead it gives that value as a client
// reads it, other, and adds nothing: the answer as it should be understood.
func grow(v any, asRead bool) any {
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v)+2)
		for k, x := range v {
			if s, ok := x.(string); ok && openFields[k] {
				if asRead {
					out[k] = other
				} else {
					out[k] = "zz_" + s
				}
				continue
			}
			if l, ok := isOpenList(k, x); ok {
				names := make([]any, len(l))
				for i, n := range l {
					names[i] = other
					if !asRead {
						names[i] = "zz_" + n.(string)
					}
				}
				out[k] = names
				continue
			}
			if m, ok := x.(map[string]any); ok && dictionaries[k] {
				out[k] = m
				continue
			}
			out[k] = grow(x, asRead)
		}
		if !asRead {
			out["x_new_flag"] = true
			out["x_new_object"] = map[string]any{"list": []any{1.0, "two", nil}, "type": "new"}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = grow(x, asRead)
		}
		return out
	}
	return v
}

// count is how many fields of an open list the tree holds, and how many of
// them are other.
func count(v any) (open, others int) {
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			if s, ok := x.(string); ok && openFields[k] {
				open++
				if s == other {
					others++
				}
				continue
			}
			if l, ok := isOpenList(k, x); ok {
				for _, n := range l {
					open++
					if n == other {
						others++
					}
				}
				continue
			}
			o, n := count(x)
			open, others = open+o, others+n
		}
	case []any:
		for _, x := range v {
			o, n := count(x)
			open, others = open+o, others+n
		}
	}
	return open, others
}

// asTree is what a decoded answer says, as a tree.
func asTree(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var tree any
	if err := json.Unmarshal(b, &tree); err != nil {
		t.Fatal(err)
	}
	return tree
}

// answer is one answer of the server, and how a client decodes it.
type answer struct {
	what   string
	status int
	body   []byte
	into   func() any
}

// TestAClientTakesWhatItDoesNotKnow is the contract of D61. Each answer of
// a server with a library in it is read by a client-shaped decoder three
// ways. As it is: every value is in the lists of the document, so that a
// client written from it meets no "other" in what this server says. With
// a field no client knows added to every object, and a value no client
// knows in every open list: the decoder does not fail, and what it reads
// is what it read before, with "other" where the values were. And a sync
// that carries one item of a type it does not know goes on to the end.
func TestAClientTakesWhatItDoesNotKnow(t *testing.T) {
	errorCodes = docErrorCodes(t)
	b := newBrowse(t)
	get := func(target string, token string) (int, []byte) {
		t.Helper()
		req := httptest.NewRequest("GET", target, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		b.Handler().ServeHTTP(rec, req)
		return rec.Code, rec.Body.Bytes()
	}
	var page itemsPage
	b.call(t, "GET", "/api/v1/items?library=2", b.token, "", nil, &page)
	series := page.Items[0].ID
	var eps itemsPage
	b.call(t, "GET", "/api/v1/items?series="+strconv.FormatInt(series, 10)+"&type=episode", b.token, "", nil, &eps)
	film := b.film(t, "Paper Comets").ID

	b.encoders = &fakeEncoders{res: play.Result{CheckedAt: time.Now(), Rows: []play.Row{
		{V: "hevc", Depth: 10, How: "hardware", Works: true}, {V: "h264", Depth: 8, How: "hardware", Works: true}}}}
	b.slots = 1

	var answers []answer
	var feedBody []byte
	add := func(what, target, token string, into func() any) {
		t.Helper()
		status, body := get(target, token)
		if status != 200 {
			t.Fatalf("%s: %d %s", what, status, body)
		}
		answers = append(answers, answer{what, status, body, into})
		if what == "the feed from the start" {
			feedBody = body
		}
	}
	add("the server", "/api/v1/server", "", func() any { return new(cvServer) })
	add("the libraries", "/api/v1/libraries", b.token, func() any { return new(cvLibraries) })
	add("a library of films", "/api/v1/items?library=1", b.token, func() any { return new(cvPage) })
	add("a library of shows", "/api/v1/items?library=2", b.token, func() any { return new(cvPage) })
	add("the episodes of a series", "/api/v1/items?series="+strconv.FormatInt(series, 10)+"&type=episode", b.token, func() any { return new(cvPage) })
	add("a film", "/api/v1/items/"+strconv.FormatInt(film, 10), b.token, func() any { return new(cvDetail) })
	add("an episode", "/api/v1/items/"+strconv.FormatInt(eps.Items[0].ID, 10), b.token, func() any { return new(cvDetail) })
	add("a series", "/api/v1/items/"+strconv.FormatInt(series, 10), b.token, func() any { return new(cvDetail) })
	add("the feed from the start", "/api/v1/changes?since=0", b.token, func() any { return new(cvChanges) })
	add("Home", "/api/v1/home", b.token, func() any { return new(cvHome) })
	add("Home pick", "/api/v1/home/pick", b.token, func() any { return new(cvHomePick) })
	add("the review list", "/api/v1/admin/review", b.token, func() any { return new(cvReview) })

	// Failures, each with the status a client sees: a code of section 9,
	// one that a later change gave, and one of the codes this change gave.
	b.setMinClient(map[string]string{"runnel-androidtv": "1.2.0"})
	for _, c := range []struct {
		what, method, target, header, token string
		status                              int
		code                                string
	}{
		{"a thing that is not there", "GET", "/api/v1/items/99999", "", b.token, 404, "not_found"},
		{"a call not built yet", "GET", "/api/v1/files/1/sidecar.mkv", "", b.token, 404, "no_route"},
		{"a missing parameter", "GET", "/api/v1/items", "", b.token, 400, "bad_request"},
		{"no token", "GET", "/api/v1/libraries", "", "", 401, "unauthorized"},
		{"a client that is too old", "GET", "/api/v1/home", "runnel-androidtv/1.0.0 (android-tv)", b.token, 400, "client_too_old"},
	} {
		req := httptest.NewRequest(c.method, c.target, nil)
		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		if c.header != "" {
			req.Header.Set(clientHeader, c.header)
		}
		rec := httptest.NewRecorder()
		b.Handler().ServeHTTP(rec, req)
		if rec.Code != c.status {
			t.Fatalf("%s: %d %s", c.what, rec.Code, rec.Body)
		}
		answers = append(answers, answer{c.what, rec.Code, rec.Body.Bytes(), func() any { return new(cvError) }})
	}

	var opened, replaced int // fields of open lists seen, and given a value that no client knows
	for _, a := range answers {
		// As it is.
		before := a.into()
		if err := json.Unmarshal(a.body, before); err != nil {
			t.Errorf("%s: %v", a.what, err)
			continue
		}
		beforeTree := asTree(t, before)
		if o, others := count(beforeTree); others != 0 {
			t.Errorf("%s: %d of %d values are not in the document's lists: %s", a.what, others, o, a.body)
		}

		// As a newer server would give it.
		var raw any
		if err := json.Unmarshal(a.body, &raw); err != nil {
			t.Fatalf("%s: %v", a.what, err)
		}
		grown, err := json.Marshal(grow(raw, false))
		if err != nil {
			t.Fatal(err)
		}
		after := a.into()
		if err := json.Unmarshal(grown, after); err != nil {
			t.Errorf("%s: a client fails on what a newer server adds: %v\n%s", a.what, err, grown)
			continue
		}
		afterTree := asTree(t, after)
		if want := grow(beforeTree, true); !reflect.DeepEqual(afterTree, want) {
			t.Errorf("%s: with a newer server's additions a client reads\n%v\nwant\n%v", a.what, afterTree, want)
		}
		o, others := count(afterTree)
		if o != others {
			t.Errorf("%s: %d of %d values of open lists are not other", a.what, o-others, o)
		}
		opened += o
		replaced += others
	}
	t.Logf("%d fields of open lists, %d of them given a value no client knows", opened, replaced)
	// The answers hold what the contract is about, so that it is not held
	// by answers with nothing in them.
	if opened < 30 {
		t.Errorf("only %d fields of open lists in all: are the answers empty?", opened)
	}

	// A sync that meets an item of a type it does not know takes it as
	// other and goes on: every row is applied, and the sync reaches its end.
	var feed cvChanges
	if err := json.Unmarshal(feedBody, &feed); err != nil || len(feed.Items) < 5 {
		t.Fatalf("the feed: %v %+v", err, feed)
	}
	// What a copy is kept under comes with its pages (D60).
	if feed.InstanceID != b.info.InstanceID || feed.Epoch != b.info.Epoch || feed.Epoch == "" {
		t.Errorf("the feed is of instance %q and epoch %q, the server of %q and %q", feed.InstanceID, feed.Epoch, b.info.InstanceID, b.info.Epoch)
	}
	var tree map[string]any
	_ = json.Unmarshal(feedBody, &tree)
	items := tree["items"].([]any)
	items[0].(map[string]any)["type"] = "hologram"
	items[2].(map[string]any)["type"] = "reel"
	tree["x_new_row"] = []any{map[string]any{"item_id": 1}}
	body, _ := json.Marshal(tree)
	var grown cvChanges
	if err := json.Unmarshal(body, &grown); err != nil {
		t.Fatalf("the feed with two items of types no client knows: %v", err)
	}
	local := map[int64]cvCard{} // a client's copy
	for _, c := range grown.Items {
		local[c.ID] = c
	}
	if len(local) != len(feed.Items) || grown.Upto != feed.Upto || grown.Latest != feed.Latest || grown.Upto != grown.Latest {
		t.Fatalf("the copy holds %d of %d items, upto %d of %d", len(local), len(feed.Items), grown.Upto, feed.Upto)
	}
	for i, c := range feed.Items {
		got := local[c.ID]
		switch i {
		case 0, 2:
			if got.Type != other || got.Title != c.Title || got.Seq != c.Seq {
				t.Errorf("an item of a type no client knows is %+v, was %+v", got, c)
			}
		default:
			if !reflect.DeepEqual(got, c) {
				t.Errorf("an item next to those is %+v, was %+v", got, c)
			}
		}
	}

	// A client written before D61 does not know the two codes that came
	// with it, and reads the answers as any failure: status, other, and the
	// message to show.
	var old []string
	for _, c := range errorCodes {
		if c != "client_too_old" && c != "no_route" {
			old = append(old, c)
		}
	}
	errorCodes = old
	t.Cleanup(func() { errorCodes = nil })
	for _, a := range answers[len(answers)-5:] {
		var e cvError
		if err := json.Unmarshal(a.body, &e); err != nil {
			t.Fatalf("%s: %v", a.what, err)
		}
		isNew := a.what == "a call not built yet" || a.what == "a client that is too old"
		if (e.Error.Code == other) != isNew || e.Error.Message == "" {
			t.Errorf("%s: a client from before reads %q, %q", a.what, e.Error.Code, e.Error.Message)
		}
	}
}

// TestEveryCodeIsInTheDocument: the codes that the handlers send are the
// codes of section 9, which a client is written from.
func TestEveryCodeIsInTheDocument(t *testing.T) {
	documented := docErrorCodes(t)
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	// fail(w, r, status, "code", ...), and Error.Code = "code".
	sent := regexp.MustCompile(`fail\([^"\n]*"([a-z_]+)"|Error\.Code(?:, [\w.]+)? = "([a-z_]+)"`)
	found := map[string]bool{}
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") {
			continue
		}
		src, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range sent.FindAllStringSubmatch(string(src), -1) {
			found[m[1]+m[2]] = true
		}
	}
	if len(found) < 15 {
		t.Fatalf("only %d codes found in the source: is it still read?", len(found))
	}
	for code := range found {
		if !slices.Contains(documented, code) {
			t.Errorf("a handler sends %q, which section 9 of docs/04-api.md does not list", code)
		}
	}
}
