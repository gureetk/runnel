// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/gureetk/runnel/internal/update"
)

// providerStandIn is the address of a stand-in for TMDB, such as
// http://127.0.0.1:18900, in a development build only. It is set when the
// binary is linked, and in no other way:
//
//	go build -tags sqlite_fts5 -ldflags "-X main.providerStandIn=http://127.0.0.1:18900" ./cmd/runnel
//
// A release never sets it, and nothing a person can reach while the server
// runs changes it (docs/02-architecture.md, section 12).
var providerStandIn string

// releasesStandIn is the address of a stand-in for GitHub's API, which the
// check for a newer release asks in its place, in a development build
// only. It is set when the binary is linked, as providerStandIn is:
//
//	go build -tags sqlite_fts5 -ldflags "-X main.releasesStandIn=http://127.0.0.1:18901" ./cmd/runnel
//
// A release never sets it (docs/02-architecture.md, section 12.1).
var releasesStandIn string

// updateFirst is how long after the start the check for a newer release
// first runs; tests shorten it.
var updateFirst = update.First

// standIn is where a development build finds the stand-in's API, its
// images, and the host the web interface may load pictures from.
type standIn struct {
	api, images, origin string
}

// parseStandIn reads providerStandIn: an http or https address of a host,
// with no path, query or user. The stand-in answers the API under /3 and
// its pictures under /t/p/, where TMDB has them.
func parseStandIn(s string) (standIn, error) {
	u, err := url.Parse(s)
	switch {
	case err != nil:
		return standIn{}, err
	case u.Scheme != "http" && u.Scheme != "https", u.Host == "", u.Hostname() == "":
		return standIn{}, errors.New("a stand-in is an http or https address of a host")
	case u.User != nil, u.RawQuery != "", u.Fragment != "", u.Path != "" && u.Path != "/", u.Opaque != "":
		return standIn{}, errors.New("a stand-in is an address with no path, query or user")
	}
	host, port := u.Hostname(), u.Port()
	if n, err := strconv.Atoi(port); port != "" && (err != nil || n < 1 || n > 65535) ||
		strings.Contains(host, ":") && !strings.HasPrefix(u.Host, "[") {
		return standIn{}, errors.New("a stand-in has a host and at most one port")
	}
	origin := u.Scheme + "://" + u.Host
	return standIn{api: origin + "/3", images: origin + "/t/p/", origin: origin}, nil
}
