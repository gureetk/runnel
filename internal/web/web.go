// SPDX-License-Identifier: GPL-3.0-or-later

// Package web serves the web interface: the files that `npm run build` in
// web/ writes into dist, embedded in the binary. Every address that is not
// one of its files gets its page, so that an address typed or reloaded opens
// the right page; a missing file under assets/ does not
// (docs/02-architecture.md, section 9).
package web

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
)

// ContentPolicy is the content security policy of every response
// (docs/02-architecture.md, section 10). Nothing runs but the page's own
// script files and, for subtitles, its own WebAssembly, nothing styles it but
// its own style files, and the one other host it loads from is TMDB's, for
// the posters of candidates in a match by hand. The player's video element
// plays from a media source of the page's own, a blob: address, and its
// subtitle renderer runs in a worker of the page's own.
const ContentPolicy = "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; " +
	"img-src 'self' " + ImageOrigin + "; font-src 'self'; connect-src 'self'; " +
	"media-src blob:; worker-src 'self'; " +
	"manifest-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// ImageOrigin is TMDB's image host, the one other the page loads from.
const ImageOrigin = "https://image.tmdb.org"

// immutable is how long a file under assets/ may be kept: its name changes
// with its content.
const immutable = "public, max-age=31536000, immutable"

// Handler serves the web interface.
type Handler struct {
	fsys   fs.FS
	files  map[string]file
	policy string
}

type file struct {
	stored string // its name in fsys
	gzip   bool   // stored compressed
	etag   string // quoted
	size   int64  // as served without compression
	length int64  // as stored
}

// index is what scripts/pack.mjs writes into index.json.
type index struct {
	Files map[string]struct {
		Gzip   bool   `json:"gzip"`
		ETag   string `json:"etag"`
		Size   int64  `json:"size"`
		Stored int64  `json:"stored"`
	} `json:"files"`
}

// New reads what fsys holds. Without its index.json, the web interface was
// not built: every address then gets a page that says so.
func New(fsys fs.FS) (*Handler, error) {
	h := &Handler{fsys: fsys, files: map[string]file{}, policy: ContentPolicy}
	data, err := fs.ReadFile(fsys, "index.json")
	if errors.Is(err, fs.ErrNotExist) {
		return h, nil
	}
	if err != nil {
		return nil, fmt.Errorf("web: %w", err)
	}
	var ix index
	if err := json.Unmarshal(data, &ix); err != nil {
		return nil, fmt.Errorf("web: index.json: %w", err)
	}
	for name, f := range ix.Files {
		stored := name
		if f.Gzip {
			stored += ".gz"
		}
		if _, err := fs.Stat(fsys, stored); err != nil {
			return nil, fmt.Errorf("web: index.json names %s: %w", name, err)
		}
		h.files[name] = file{stored: stored, gzip: f.Gzip, etag: `"` + f.ETag + `"`, size: f.Size, length: f.Stored}
	}
	if _, ok := h.files["index.html"]; !ok {
		return nil, errors.New("web: index.json has no index.html")
	}
	return h, nil
}

// SetImageOrigin lets the page load pictures from another host in place of
// TMDB's: a development build's stand-in for it (docs/02-architecture.md,
// section 12).
func (h *Handler) SetImageOrigin(origin string) {
	h.policy = strings.Replace(ContentPolicy, ImageOrigin, origin, 1)
}

// Built says whether the web interface is part of this build.
func (h *Handler) Built() bool { return len(h.files) > 0 }

// Reserved says whether an address is one the web interface never answers:
// the API's, the images' and the health check's, with anything below them.
// It is asked of the address as the files are looked up, so that //api/v1
// does not get the page.
func Reserved(p string) bool {
	p = path.Clean("/" + p)
	for _, r := range []string{"/api", "/img", "/healthz"} {
		if p == r || strings.HasPrefix(p, r+"/") {
			return true
		}
	}
	return false
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	headers(w.Header(), h.policy)
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.Built() {
		notBuilt(w)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	f, ok := h.files[name]
	switch {
	case ok && name != "index.html":
	case name == "assets" || strings.HasPrefix(name, "assets/") || name == "index.json":
		http.Error(w, "not found", http.StatusNotFound)
		return
	default:
		// Every other address is one of the page's own: it gets the page.
		name, f = "index.html", h.files["index.html"]
	}
	h.serve(w, r, name, f)
}

func (h *Handler) serve(w http.ResponseWriter, r *http.Request, name string, f file) {
	hd := w.Header()
	hd.Set("Content-Type", contentType(name))
	// The compressed answer and the plain one are different bytes, so a
	// strong ETag names one of them.
	gzipped := f.gzip && AcceptsGzip(r)
	etag := f.etag
	if gzipped {
		etag = strings.TrimSuffix(etag, `"`) + `-gzip"`
	}
	hd.Set("ETag", etag)
	if strings.HasPrefix(name, "assets/") {
		hd.Set("Cache-Control", immutable)
	} else {
		// The page and the files with fixed names are asked for again
		// each time, and answered 304 while they are the same.
		hd.Set("Cache-Control", "no-cache")
	}
	if f.gzip {
		hd.Add("Vary", "Accept-Encoding")
	}
	if match(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	src, err := h.fsys.Open(f.stored)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	defer src.Close()
	var body io.Reader = src
	length := f.length
	switch {
	case gzipped:
		hd.Set("Content-Encoding", "gzip")
	case f.gzip:
		zr, err := gzip.NewReader(src)
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		defer zr.Close()
		body, length = zr, f.size
	}
	hd.Set("Content-Length", fmt.Sprint(length))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.Copy(w, body)
}

// headers are the security headers of every response
// (docs/02-architecture.md, section 10).
func headers(h http.Header, policy string) {
	h.Set("Content-Security-Policy", policy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
}

func contentType(name string) string {
	switch path.Ext(name) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".json":
		return "application/json"
	case ".webmanifest":
		return "application/manifest+json"
	case ".txt":
		return "text/plain; charset=utf-8"
	case ".woff2":
		return "font/woff2"
	case ".wasm":
		// A browser compiles WebAssembly as it arrives only with this type.
		return "application/wasm"
	case ".png":
		return "image/png"
	case ".ico":
		return "image/x-icon"
	}
	return "application/octet-stream"
}

// AcceptsGzip says whether a request takes gzip: named in Accept-Encoding
// with a weight that is not zero.
func AcceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		coding, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			continue
		}
		weight, ok := strings.CutPrefix(strings.ToLower(strings.ReplaceAll(params, " ", "")), "q=")
		if !ok {
			return true
		}
		q, err := strconv.ParseFloat(weight, 64)
		return err != nil || q > 0
	}
	return false
}

// match says whether If-None-Match names the ETag, or is "*".
func match(header, etag string) bool {
	for _, t := range strings.Split(header, ",") {
		t = strings.TrimPrefix(strings.TrimSpace(t), "W/")
		if t == etag || t == "*" {
			return true
		}
	}
	return false
}

func notBuilt(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Runnel</title></head>
<body><h1>Runnel</h1>
<p>This server was built without its web interface. To build it, run <code>npm ci --ignore-scripts</code> and <code>npm run build</code> in <code>web/</code>, then build the server again.</p>
<p>The API answers at <code>/api/v1</code>.</p>
</body></html>
`)
}
