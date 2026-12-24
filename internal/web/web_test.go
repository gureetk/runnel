// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

// built makes a tree as scripts/pack.mjs writes it, from files as they are
// before compression; names that end in .js, .html or .css are stored
// compressed.
func built(t *testing.T, files map[string]string) fstest.MapFS {
	t.Helper()
	fsys := fstest.MapFS{}
	type entry struct {
		Gzip   bool   `json:"gzip"`
		ETag   string `json:"etag"`
		Size   int    `json:"size"`
		Stored int    `json:"stored"`
	}
	ix := struct {
		Files map[string]entry `json:"files"`
	}{Files: map[string]entry{}}
	for name, body := range files {
		sum := sha256.Sum256([]byte(body))
		e := entry{ETag: hex.EncodeToString(sum[:16]), Size: len(body)}
		if strings.HasSuffix(name, ".js") || strings.HasSuffix(name, ".html") || strings.HasSuffix(name, ".css") {
			var b bytes.Buffer
			zw := gzip.NewWriter(&b)
			zw.Write([]byte(body))
			zw.Close()
			e.Gzip, e.Stored = true, b.Len()
			fsys[name+".gz"] = &fstest.MapFile{Data: b.Bytes()}
		} else {
			e.Stored = len(body)
			fsys[name] = &fstest.MapFile{Data: []byte(body)}
		}
		ix.Files[name] = e
	}
	data, _ := json.Marshal(ix)
	fsys["index.json"] = &fstest.MapFile{Data: data}
	return fsys
}

const page = `<!doctype html><html><head><script type="module" src="/assets/app-1a2b.js"></script></head><body></body></html>`

func newHandler(t *testing.T) *Handler {
	t.Helper()
	h, err := New(built(t, map[string]string{
		"index.html":         page,
		"assets/app-1a2b.js": "console.log(1)",
		"favicon.svg":        "<svg/>",
	}))
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func get(h http.Handler, method, target string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func gunzip(t *testing.T, b []byte) string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(zr)
	return string(out)
}

func TestServesTheBuiltFiles(t *testing.T) {
	h := newHandler(t)

	w := get(h, "GET", "/assets/app-1a2b.js", "Accept-Encoding", "gzip, deflate")
	if w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" || gunzip(t, w.Body.Bytes()) != "console.log(1)" {
		t.Fatalf("asset: %d %q %q", w.Code, w.Header().Get("Content-Encoding"), w.Body.String())
	}
	if got := w.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Errorf("an asset's Cache-Control: %q", got)
	}
	if got := w.Header().Get("Content-Type"); got != "text/javascript; charset=utf-8" {
		t.Errorf("Content-Type: %q", got)
	}
	if w.Header().Get("Vary") != "Accept-Encoding" || w.Header().Get("Content-Length") != strconv.Itoa(w.Body.Len()) {
		t.Errorf("Vary %q, Content-Length %q for %d bytes", w.Header().Get("Vary"), w.Header().Get("Content-Length"), w.Body.Len())
	}

	// A client that takes no gzip gets the file as it was built.
	w = get(h, "GET", "/assets/app-1a2b.js")
	if w.Header().Get("Content-Encoding") != "" || w.Body.String() != "console.log(1)" || w.Header().Get("Content-Length") != "14" {
		t.Fatalf("without gzip: %q %q %q", w.Header().Get("Content-Encoding"), w.Body.String(), w.Header().Get("Content-Length"))
	}
	w = get(h, "GET", "/assets/app-1a2b.js", "Accept-Encoding", "gzip;q=0, br")
	if w.Header().Get("Content-Encoding") != "" {
		t.Error("gzip;q=0 was taken as gzip")
	}

	// A file with a fixed name is asked for again, and is not compressed
	// when it was stored as it is.
	w = get(h, "GET", "/favicon.svg", "Accept-Encoding", "gzip")
	if w.Code != 200 || w.Body.String() != "<svg/>" || w.Header().Get("Cache-Control") != "no-cache" || w.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("favicon: %d %q %q", w.Code, w.Body.String(), w.Header().Get("Cache-Control"))
	}

	// HEAD: the same headers, no body.
	w = get(h, "HEAD", "/assets/app-1a2b.js", "Accept-Encoding", "gzip")
	if w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("ETag") == "" {
		t.Fatalf("HEAD: %d, %d bytes", w.Code, w.Body.Len())
	}
}

func TestEveryOtherAddressGetsThePage(t *testing.T) {
	h := newHandler(t)
	for _, target := range []string{"/", "/index.html", "/library/2", "/server/review?state=unmatched", "/item/4812", "/a/../b", "/favicon.png"} {
		w := get(h, "GET", target)
		if w.Code != 200 || w.Body.String() != page || w.Header().Get("Content-Type") != "text/html; charset=utf-8" {
			t.Errorf("%s: %d %q", target, w.Code, w.Body.String())
		}
		if w.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: the page's Cache-Control is %q", target, w.Header().Get("Cache-Control"))
		}
	}
	// A file that is not there under assets/ is not the page: a script or
	// a style that is asked for gets no HTML.
	for _, target := range []string{"/assets/app-0000.js", "/assets/", "/index.json"} {
		if w := get(h, "GET", target); w.Code != 404 || strings.Contains(w.Body.String(), "<html") {
			t.Errorf("%s: %d %q", target, w.Code, w.Body.String())
		}
	}
}

func TestNotModified(t *testing.T) {
	h := newHandler(t)
	etag := get(h, "GET", "/").Header().Get("ETag")
	if !regexp.MustCompile(`^"[0-9a-f]{32}"$`).MatchString(etag) {
		t.Fatalf("ETag %q", etag)
	}
	for _, inm := range []string{etag, "W/" + etag, `"x", ` + etag, "*"} {
		if w := get(h, "GET", "/library/2", "If-None-Match", inm); w.Code != 304 || w.Body.Len() != 0 || w.Header().Get("ETag") != etag {
			t.Errorf("If-None-Match %s: %d", inm, w.Code)
		}
	}
	if w := get(h, "GET", "/", "If-None-Match", `"other"`); w.Code != 200 {
		t.Errorf("another ETag: %d", w.Code)
	}
}

// The compressed answer and the plain one are different bytes, and each has
// an ETag of its own to be asked about again.
func TestAnETagForEachEncoding(t *testing.T) {
	h := newHandler(t)
	const asset = "/assets/app-1a2b.js"
	plain := get(h, "GET", asset).Header().Get("ETag")
	zipped := get(h, "GET", asset, "Accept-Encoding", "gzip").Header().Get("ETag")
	if plain == "" || zipped == "" || plain == zipped {
		t.Fatalf("ETags %q and %q", plain, zipped)
	}
	if w := get(h, "GET", asset, "Accept-Encoding", "gzip", "If-None-Match", zipped); w.Code != 304 || w.Header().Get("ETag") != zipped {
		t.Errorf("the compressed one again: %d %q", w.Code, w.Header().Get("ETag"))
	}
	if w := get(h, "GET", asset, "If-None-Match", zipped); w.Code != 200 || w.Body.String() != "console.log(1)" {
		t.Errorf("the plain one, asked with the compressed one's ETag: %d", w.Code)
	}
}

func TestAWeightOfZeroRefusesGzip(t *testing.T) {
	for header, want := range map[string]bool{
		"gzip": true, "GZIP;q=0.5": true, "br, gzip; q=1": true, "gzip;q=0": false, "gzip;Q=0": false, "gzip; q = 0.000": false, "br": false, "": false,
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Accept-Encoding", header)
		if AcceptsGzip(r) != want {
			t.Errorf("Accept-Encoding %q: %v", header, !want)
		}
	}
}

func TestSecurityHeaders(t *testing.T) {
	h := newHandler(t)
	for _, target := range []string{"/", "/assets/app-1a2b.js", "/favicon.svg", "/assets/none.js"} {
		hd := get(h, "GET", target).Header()
		if hd.Get("Content-Security-Policy") != ContentPolicy || hd.Get("X-Content-Type-Options") != "nosniff" ||
			hd.Get("X-Frame-Options") != "DENY" || hd.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s: %v", target, hd)
		}
	}
	for _, want := range []string{"default-src 'none';", "script-src 'self' 'wasm-unsafe-eval';", "style-src 'self';", "img-src 'self' https://image.tmdb.org;", "media-src blob:;", "worker-src 'self';", "frame-ancestors 'none'"} {
		if !strings.Contains(ContentPolicy, want) {
			t.Errorf("the policy has no %q", want)
		}
	}
	// WebAssembly may be compiled; nothing else is evaluated, and nothing
	// inline runs.
	for _, not := range []string{"'unsafe-inline'", "'unsafe-eval'", "data:", "*"} {
		if strings.Contains(ContentPolicy, not) {
			t.Errorf("the policy has %q", not)
		}
	}
}

// TestStandInImages: a development build's stand-in for TMDB takes the
// place of TMDB's image host in the policy, and nothing else changes.
func TestStandInImages(t *testing.T) {
	h := newHandler(t)
	h.SetImageOrigin("http://127.0.0.1:18900")
	got := get(h, "GET", "/").Header().Get("Content-Security-Policy")
	want := strings.Replace(ContentPolicy, "img-src 'self' https://image.tmdb.org;", "img-src 'self' http://127.0.0.1:18900;", 1)
	if got != want || got == ContentPolicy {
		t.Errorf("policy %q", got)
	}
	if get(newHandler(t), "GET", "/").Header().Get("Content-Security-Policy") != ContentPolicy {
		t.Error("another handler's policy changed")
	}
}

func TestOnlyGetAndHead(t *testing.T) {
	h := newHandler(t)
	for _, m := range []string{"POST", "PUT", "DELETE"} {
		if w := get(h, m, "/"); w.Code != 405 || w.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s: %d", m, w.Code)
		}
	}
}

func TestNotBuilt(t *testing.T) {
	h, err := New(fstest.MapFS{"README.md": &fstest.MapFile{Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	if h.Built() {
		t.Fatal("a tree without index.json is built")
	}
	w := get(h, "GET", "/library/1")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "built without its web interface") || !strings.Contains(w.Body.String(), "npm run build") {
		t.Fatalf("%d %q", w.Code, w.Body.String())
	}
	if w.Header().Get("Content-Security-Policy") == "" {
		t.Error("no security headers")
	}
}

func TestABrokenIndexIsAnError(t *testing.T) {
	fsys := built(t, map[string]string{"index.html": page})
	delete(fsys, "index.html.gz")
	if _, err := New(fsys); err == nil {
		t.Error("an index.json that names a missing file was taken")
	}
	if _, err := New(fstest.MapFS{"index.json": &fstest.MapFile{Data: []byte(`{"files":{}}`)}}); err == nil {
		t.Error("an index.json without index.html was taken")
	}
}

func TestReserved(t *testing.T) {
	for p, want := range map[string]bool{
		"/api": true, "/api/v1/server": true, "/api/v2/x": true, "/img": true, "/img/abc/300": true,
		"/healthz": true, "/healthz/x": true, "/": false, "/apix": false, "/images": false, "/library/1": false,
		"//api/v1/server": true, "/library/../api": true, "/./img/abc": true,
	} {
		if Reserved(p) != want {
			t.Errorf("Reserved(%q) = %v", p, !want)
		}
	}
}

// TestTheEmbeddedBuild checks the web interface this binary carries, where
// it was built (CI builds it first): the page, and every file it names.
func TestTheEmbeddedBuild(t *testing.T) {
	h, err := New(Files())
	if err != nil {
		t.Fatal(err)
	}
	if !h.Built() {
		t.Skip("the web interface is not built in this tree")
	}
	w := get(h, "GET", "/", "Accept-Encoding", "gzip")
	html := gunzip(t, w.Body.Bytes())
	refs := regexp.MustCompile(`(?:src|href)="(/[^"]+)"`).FindAllStringSubmatch(html, -1)
	if len(refs) < 3 {
		t.Fatalf("the page names %d files: %s", len(refs), html)
	}
	for _, m := range refs {
		if w := get(h, "GET", m[1]); w.Code != 200 || w.Body.Len() == 0 {
			t.Errorf("%s: %d", m[1], w.Code)
		}
	}
	if _, err := fs.Stat(Files(), "README.md"); err != nil {
		t.Error(err)
	}
}
