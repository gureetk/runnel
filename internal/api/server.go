// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"net/http"

	"github.com/gureetk/runnel/internal/play"
)

// serverBody is GET /server (docs/04-api.md, section 3.1).
type serverBody struct {
	Product    string        `json:"product"`
	Name       string        `json:"name"`
	Version    string        `json:"version"`
	InstanceID string        `json:"instance_id"`
	Epoch      string        `json:"epoch"`
	SetupDone  bool          `json:"setup_done"`
	API        apiBody       `json:"api"`
	Transcode  transcodeBody `json:"transcode"`
}

type apiBody struct {
	Version   int               `json:"version"`
	Revision  int               `json:"revision"`
	Features  []string          `json:"features"`
	MinClient map[string]string `json:"min_client"`
}

// features names each addition to the API, in the order it was made, and
// holds only what this server has built (docs/04-api.md, section 3.1; D61).
// The first six were its names when version 1 was written. An addition adds
// its name here, in the change that builds it, and to the list of section
// 3.1 there, which a test holds to this one.
var features = []string{
	"changes", "collections", "credits", "list", "pairing", "prepare",
	"min_client",      // X-Runnel-Client, api.min_client, api.revision and client_too_old
	"no_route",        // a call that is not built yet answers 404 with no_route
	"encoder_trips",   // GET /admin/encoders lists the rungs that are skipped (tripped)
	"transcode_ended", // GET /admin/sessions says why a session's transcode ended
	"backup",          // POST /admin/backup and runnel backup
	"held_builds",     // an id in deleted can come back; held in GET /admin/libraries, allow_removes in POST /admin/scan, stray on the review list
	"busy_holders",    // 503 busy says who holds each transcode slot; a stalled stream gives its slot up (evicted)
	"prepare_limit",   // a token starts one transcode warm-up every 3 s (429 too_many); only its own next prepare replaces it
	"progress_seq",    // seq orders a session's progress reports; a stop's stats replace the start's in play_log (D64)
	"extracts",        // GET /files/{id}/attachments/{idx} and /subs/{idx}.ass with files[].fingerprint; a warm-up never carries fonts
	"in_transcode",    // files[].subtitles[].in_transcode and files[].audio[].in_transcode; a transcode maps sound and subtitles by codec, is upright and progressive, and counts from the file's start
	"epoch",           // the feed takes and returns an epoch, with the instance id, and carries a copy on over a clean restart; GET /server and the ETags carry it
	"media_token",     // POST /auth/media-token; ?t= takes a media token and no device's token (D62)
	"token_scope",     // a token is full or playback: scope in sign-ins, device lists and POST /auth/pair/approve, and 403 playback_only
	"sign_out_others", // PUT /auth/me/password takes sign_out_others
	"move_roots",      // PATCH /admin/libraries/{id} takes move_roots: a folder at another path, with nothing deleted
	"track_flags",     // a track choice keeps the audio track's title and channels and the subtitle track's title and forced flag; comment, original and dub on files[].audio and files[].subtitles
	"card_order",      // sort_title on every card, and episode_order on an episode without a number, in lists and the feed
	"state_file",      // file_id in watch state: on cards, in the feed's state, in previous, and taken by Undo
	"card_play",       // play on a card that can be played: the file it starts with, its video's facts, and its versions
	"sync_total",      // total on a page of GET /changes from 0: how many items the copy will hold
	"library_formats", // formats in GET /libraries: the kinds of video each library holds
	"card_season",     // season_id on an episode's card
	"body_limit",      // a request's body has a limit, and a larger one is 413 too_large
	"if_seq",          // seq in the answer of a mark, and if_seq in PUT /items/state: Undo leaves what changed since
	"idempotency",     // the marking calls take an Idempotency-Key, and answer a retry with the first answer
	"auto_slots",      // as many transcodes as the machine keeps up with: slots_auto, reason in 503 busy, in_use.full, a stream's speed and behind (D76)
	"vp9_av1",         // v=vp9 and v=av1 in a transcode and its prepare, listed in transcode.video and depth10; twelve rows in GET /admin/encoders (D77)
	"nightly_copy",    // nightly_copy in GET /admin/stats: the last nightly copy of the database, when it failed (D93)
	"browser_streams", // video.mp4, audio.mp4 and /external/{id}.ass for a page, mp4_codecs, and container and extract in prepare
	"library_access",  // per-person library access on GET/POST/PATCH /admin/users, enforced on every route and /changes (D99)
	"home_pick",       // GET /home/pick: one per-person daily pick of a visible film or series for the top of Home (D103)
	"import_added",    // added, listed and favorites_left_out in the report of the Jellyfin import: the days items were added there, and favourites (D115)
	"play_failures",   // outcome, reason, error and tried in GET /admin/playlog: a start that failed, a 503 busy, a fall down the ladder and a stream that died are rows too (D116)
	"server_log",      // GET /admin/log: the server's last log lines
	"hdr_facts",       // transfer, dv_profile, dv_compat and hdr10plus on files[].video
	"dolby_vision",    // reason "dolby_vision" in 409 unsupported: a Dolby Vision video that cannot be mapped is not re-encoded (D117)
	"folded_titles",   // sort_title and a search leave out the accents of Latin letters, and a search of one or two letters reads original and alternative titles (D119)
	"meta_language",   // metadata_language in GET /admin/settings: the language of titles and details, and the country of age ratings (D120)
	"same_series",     // why.reason "same_series", and why.same_as, on the review list: a series that shares a provider's id with another of its library (D121)
	"prefs_levels",    // a track choice for a season and a default for a library: prefs_fallback in a detail, PUT and DELETE /libraries/{id}/prefs, a season's id in /items/{id}/prefs, season_prefs and library_prefs in /changes (D110)
	"match_now",       // GET /admin/items/{id}/match: the match as it is, with its numbering and offsets; changed in the answer of PUT and DELETE
	"unlisted",        // GET and PUT /admin/items/{id}/unlisted, and the reason unlisted on the review list: the episodes that the provider does not list
}

// revision is api.revision: it rises by one with each name in features, so
// that a client built against a number knows a server below it is too old.
func revision() int { return len(features) }

type transcodeBody struct {
	HW      string   `json:"hw"`
	Video   []string `json:"video"`
	Depth10 []string `json:"depth10"`
	// Slots is the most transcodes that run at once: the number set, or
	// play.MaxSlots when SlotsAuto, where the machine decides (D76).
	Slots     int  `json:"slots"`
	SlotsAuto bool `json:"slots_auto"`
}

// handleServer needs no token: it is what a client reads first, to check
// that an address is a Runnel server.
func (s *Server) handleServer(w http.ResponseWriter, r *http.Request) {
	done, err := s.db.SetupDone(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	name, err := s.serverName(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, serverBody{
		Product:    "runnel",
		Name:       name,
		Version:    s.info.Version,
		InstanceID: s.info.InstanceID,
		Epoch:      s.info.Epoch,
		SetupDone:  done,
		API: apiBody{
			Version:   1,
			Revision:  revision(),
			Features:  features,
			MinClient: s.minClientText,
		},
		Transcode: s.transcodeInfo(),
	})
}

// transcodeInfo is what the last check found this server can encode. One
// that can encode nothing has no slots.
func (s *Server) transcodeInfo() transcodeBody {
	res := s.lastEncoders()
	video, depth10 := res.Video()
	b := transcodeBody{HW: res.HW(), Video: video, Depth10: depth10}
	if len(video) > 0 {
		b.Slots, b.SlotsAuto = s.slotLimit()
	}
	return b
}

// slotLimit is the most transcodes that run at once, and whether the
// machine decides how many up to it (D76).
func (s *Server) slotLimit() (int, bool) {
	if s.autoSlots {
		return play.MaxSlots, true
	}
	return s.slots, false
}

// healthPath is outside the API, for a supervisor's health check
// (docs/04-api.md, section 8.7).
const healthPath = "/healthz"

// handleHealth needs no token and reads nothing: it says that the server is
// up and answering.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("ok\n"))
}
