// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"maps"
	"net/http"
	"strings"
)

// clientHeader is the header every official client sends with each request,
// naming itself and its version (docs/04-api.md, section 1; D61).
const clientHeader = "X-Runnel-Client"

// minClients is the oldest version of each official client that this
// server still serves, by the name the client signs in with
// (docs/04-api.md, section 3.2). A name at 0.0.0 has no minimum yet.
//
// /api/v1 only grows, and raising a minimum is no way around that: it stops
// every copy of that app until someone updates it. It is for a change that
// growing cannot make, such as a fix to what a token may do (D62), and it
// is made in the release that needs it.
var minClients = map[string]string{
	"runnel-web":       "0.0.0",
	"runnel-androidtv": "0.0.0",
	"runnel-android":   "0.0.0",
	"runnel-ios":       "0.0.0",
	"runnel-desktop":   "0.0.0",
}

// version is a client's version as MAJOR.MINOR.PATCH.
type version [3]int

func (v version) less(o version) bool {
	for i := range v {
		if v[i] != o[i] {
			return v[i] < o[i]
		}
	}
	return false
}

// parseVersion reads "1.2.3", with a "v" before it as a release's tag has
// one. What follows a "-" or a "+" is left out: a release candidate of a
// version counts as that version, so that the one that carries a fix is
// not refused for being a candidate. Anything else is not a version.
func parseVersion(s string) (v version, ok bool) {
	s = strings.TrimPrefix(s, "v")
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	for i := range v {
		n, digits := 0, 0
		for digits < len(s) && s[digits] >= '0' && s[digits] <= '9' {
			if digits == 9 {
				return version{}, false // no version has ten digits
			}
			n = n*10 + int(s[digits]-'0')
			digits++
		}
		if digits == 0 {
			return version{}, false
		}
		v[i], s = n, s[digits:]
		if i < len(v)-1 {
			if s == "" || s[0] != '.' {
				return version{}, false
			}
			s = s[1:]
		}
	}
	return v, s == ""
}

// parseClient reads the header's value: the app and its version as
// "runnel-androidtv/1.0.0", then, optionally, a space and the platform in
// brackets, "(android-tv)". The platform is for a log and for a bug
// report, and nothing is decided by it. A value that does not read this way
// is not an error: the request is served as if it had no header.
func parseClient(h string) (app string, v version, ok bool) {
	if h == "" || len(h) > 200 {
		return "", version{}, false
	}
	first, _, _ := strings.Cut(h, " ")
	app, ver, found := strings.Cut(first, "/")
	if !found || app == "" {
		return "", version{}, false
	}
	v, ok = parseVersion(ver)
	return app, v, ok
}

// clientMin is a minimum, as it is read and as it is sent.
type clientMin struct {
	text string
	v    version
}

// setMinClient sets the oldest versions served. A version that does not
// read is a mistake in the code, which a test finds.
func (s *Server) setMinClient(m map[string]string) {
	s.minClient = make(map[string]clientMin, len(m))
	s.minClientText = maps.Clone(m)
	for app, text := range m {
		v, ok := parseVersion(text)
		if !ok {
			panic("api: the minimum of " + app + " is not a version: " + text)
		}
		s.minClient[app] = clientMin{text: text, v: v}
	}
}

// tooOld is the version this server needs of the client that sent the
// request, when it names an official client below it. A request without the
// header, one with a header that does not read, a client that is not an
// official one, and one at or above its minimum are all served.
func (s *Server) tooOld(r *http.Request) (app, need string, old bool) {
	h := r.Header.Get(clientHeader)
	if h == "" {
		return "", "", false
	}
	app, v, ok := parseClient(h)
	if !ok {
		return "", "", false
	}
	m, known := s.minClient[app]
	if !known || !v.less(m.v) {
		return "", "", false
	}
	return app, m.text, true
}
