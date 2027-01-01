// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gureetk/runnel/internal/auth"
	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/model"
)

// The limits of pairing (docs/04-api.md, section 3.3; P7).
const (
	pairFor          = 10 * time.Minute // how long a code waits
	pollEvery        = 2 * time.Second  // between polls, as the device is told
	maxOpenPairings  = 20               // pairings that wait at once
	maxOpenFrom      = 5                // of those, started from one address and not approved (D112)
	pairStartsMinute = 10               // pairings one address may start a minute
	pairLookupMinute = 10               // codes one token may look up or approve a minute
)

type deviceBody struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Client string `json:"client"`
}

// pairWaits says which address started each pairing that waits for its
// approval, so that one address cannot take every place there is. It is kept
// in memory only, and holds no more than maxOpenPairings: after a restart
// the pairings from before count with the total alone, for the ten minutes
// they have left.
type pairWaits struct {
	mu sync.Mutex
	by map[string]pairWait // by code
}

type pairWait struct {
	addr string
	ends time.Time
}

// from counts the pairings that wait from addr, and says when the first of
// them runs out. It forgets those that ran out. The caller holds mu.
func (p *pairWaits) from(addr string, now time.Time) (n int, first time.Time) {
	for code, w := range p.by {
		switch {
		case !now.Before(w.ends):
			delete(p.by, code)
		case w.addr == addr:
			if n++; n == 1 || w.ends.Before(first) {
				first = w.ends
			}
		}
	}
	return n, first
}

// done forgets a pairing that waits no longer.
func (p *pairWaits) done(code string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.by, code)
}

// handlePairStart is POST /auth/pair/start: a device that wants in asks
// for a code. No authentication.
func (s *Server) handlePairStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Device deviceBody `json:"device"`
	}
	if !s.decodeUpTo(w, r, &req, bodyLimitSmall) {
		return
	}
	if req.Device.ID == "" || len(req.Device.ID) > 200 || len(req.Device.Name) > 100 || len(req.Device.Client) > 100 {
		s.fail(w, r, http.StatusBadRequest, "bad_request", "device.id is needed, with at most 200 bytes; device.name and device.client have at most 100")
		return
	}
	addr := s.clientAddr(r)
	if _, wait, ok := s.pairStarts.Take(addr); !ok {
		s.tooMany(w, r, wait)
		return
	}
	secret, hash := auth.NewPairingSecret()
	dev := model.Device{ID: req.Device.ID, Name: req.Device.Name, Client: req.Device.Client}
	code, wait, err := s.storePairing(r.Context(), addr, hash, dev)
	switch {
	case errors.Is(err, db.ErrTooMany):
		w.Header().Set("Retry-After", retryAfter(wait))
		s.fail(w, r, http.StatusTooManyRequests, "too_many", "too many devices are waiting to pair; approve one, or try again later")
	case err != nil:
		s.internal(w, r, err)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"code": code, "secret": secret,
			"expires_in_ms": pairFor.Milliseconds(), "poll_every_ms": pollEvery.Milliseconds()})
	}
}

// storePairing gives a device's new pairing a code and stores it. It returns
// db.ErrTooMany, and how long to wait, when as many wait as may, from its
// address or in all.
func (s *Server) storePairing(ctx context.Context, addr string, secretHash []byte, dev model.Device) (string, time.Duration, error) {
	// Held until the pairing is stored, which is one write, so that starts
	// at the same moment are counted one after the other.
	s.pairWaits.mu.Lock()
	defer s.pairWaits.mu.Unlock()
	now := s.now()
	if n, first := s.pairWaits.from(addr, now); n >= maxOpenFrom {
		return "", first.Sub(now), db.ErrTooMany
	}
	ends := now.Add(pairFor)
	for range 5 {
		code := auth.NewPairingCode()
		err := s.db.StartPairing(ctx, code, secretHash, dev, now.UnixMilli(), ends.UnixMilli(), maxOpenPairings)
		if errors.Is(err, db.ErrNameTaken) {
			continue
		}
		if err == nil {
			s.pairWaits.by[code] = pairWait{addr, ends}
		}
		return code, time.Minute, err
	}
	return "", 0, errors.New("no free pairing code in five tries")
}

// pairingAsked reads a code a signed-in person typed, counts the try
// against their token, and finds the pairing. It answers and reports
// false when it cannot go on.
func (s *Server) pairingAsked(w http.ResponseWriter, r *http.Request, typed string) (db.Pairing, bool) {
	c := callerOf(r.Context())
	key := "local"
	if !c.local {
		key = strconv.FormatInt(c.tokenID, 10)
	}
	if _, wait, ok := s.pairLookups.Take(key); !ok {
		s.tooMany(w, r, wait)
		return db.Pairing{}, false
	}
	code, ok := auth.CleanPairingCode(typed)
	if !ok {
		s.fail(w, r, http.StatusNotFound, "not_found", "no device waits with that code")
		return db.Pairing{}, false
	}
	p, err := s.db.PairingOf(r.Context(), code, s.now().UnixMilli())
	switch {
	case errors.Is(err, db.ErrNotFound):
		s.fail(w, r, http.StatusNotFound, "not_found", "no device waits with that code")
	case errors.Is(err, db.ErrExpired):
		s.fail(w, r, http.StatusGone, "expired", "that code ran out or was used")
	case err != nil:
		s.internal(w, r, err)
	default:
		return p, true
	}
	return db.Pairing{}, false
}

// handlePairLookup is GET /auth/pair/{code}: what a code would let in.
func (s *Server) handlePairLookup(w http.ResponseWriter, r *http.Request) {
	p, ok := s.pairingAsked(w, r, r.PathValue("code"))
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"code": p.Code,
		"device":        map[string]string{"name": p.Device.Name, "client": p.Device.Client},
		"expires_in_ms": max(0, p.ExpiresAt-s.now().UnixMilli())})
}

// handlePairApprove is POST /auth/pair/approve: signs the waiting device
// in as the approving user, or, for an admin or the local admin token, as
// the user named by user_id. The device's token is a playback token,
// unless scope asks for a full one (D62).
//
// No token gives out more than it holds. A playback token lets a device in
// as its own person, for playback: it cannot ask for a full token, and it
// cannot sign a device in as someone else, which is an admin's to do.
func (s *Server) handlePairApprove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code   string  `json:"code"`
		UserID *int64  `json:"user_id"`
		Scope  *string `json:"scope"`
	}
	if !s.decode(w, r, &req) {
		return
	}
	scope := model.ScopePlayback
	if req.Scope != nil {
		switch model.Scope(*req.Scope) {
		case model.ScopeFull, model.ScopePlayback:
			scope = model.Scope(*req.Scope)
		default:
			s.fail(w, r, http.StatusBadRequest, "bad_request", "scope is full or playback")
			return
		}
	}
	c := callerOf(r.Context())
	user := c.user.ID
	other := req.UserID != nil && *req.UserID != c.user.ID
	switch {
	case c.local && req.UserID == nil:
		s.fail(w, r, http.StatusBadRequest, "bad_request", "with the local admin token, user_id is needed")
		return
	case other && !c.local && !c.user.IsAdmin:
		s.fail(w, r, http.StatusForbidden, "forbidden", "only an admin signs a device in as someone else")
		return
	case !c.full() && (other || scope == model.ScopeFull):
		s.playbackOnly(w, r, "this device is signed in to browse and to watch: it lets another device in as its own person, to browse and to watch, and no more")
		return
	case req.UserID != nil:
		user = *req.UserID
	}
	if _, err := s.db.PasswordOf(r.Context(), user); errors.Is(err, db.ErrNotFound) {
		s.fail(w, r, http.StatusBadRequest, "bad_request", "no such user")
		return
	} else if err != nil {
		s.internal(w, r, err)
		return
	}
	p, ok := s.pairingAsked(w, r, req.Code)
	if !ok {
		return
	}
	err := s.db.ApprovePairing(r.Context(), p.Code, user, scope, s.now().UnixMilli())
	switch {
	case err == nil:
		s.pairWaits.done(p.Code)
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, db.ErrNotFound):
		s.fail(w, r, http.StatusNotFound, "not_found", "no device waits with that code")
	case errors.Is(err, db.ErrExpired):
		s.fail(w, r, http.StatusGone, "expired", "that code ran out or was used")
	case errors.Is(err, db.ErrApproved):
		s.fail(w, r, http.StatusConflict, "conflict", "that code is approved already")
	default:
		s.internal(w, r, err)
	}
}

// handlePairPoll is POST /auth/pair/poll: the waiting device asks, with
// its secret, whether it is in. No authentication.
func (s *Server) handlePairPoll(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code   string `json:"code"`
		Secret string `json:"secret"`
	}
	if !s.decodeUpTo(w, r, &req, bodyLimitSmall) {
		return
	}
	code, ok := auth.CleanPairingCode(req.Code)
	if !ok || req.Secret == "" {
		s.fail(w, r, http.StatusNotFound, "not_found", "no device waits with that code and secret")
		return
	}
	token, hash := auth.NewToken()
	u, scope, approved, err := s.db.ClaimPairing(r.Context(), code, auth.HashSecret(req.Secret), hash, s.now().UnixMilli())
	switch {
	case errors.Is(err, db.ErrNotFound):
		s.fail(w, r, http.StatusNotFound, "not_found", "no device waits with that code and secret")
	case errors.Is(err, db.ErrExpired):
		s.fail(w, r, http.StatusGone, "expired", "the code ran out or was used; start again")
	case err != nil:
		s.internal(w, r, err)
	case !approved:
		writeJSON(w, http.StatusAccepted, map[string]any{"waiting": true})
	default:
		writeJSON(w, http.StatusOK, signedInBody{token, scope, userJSON(u)})
	}
}

// handleAdminPairings is GET /admin/pairings: the devices that wait, without
// their codes. A code is read on the device's own screen by whoever approves
// it, and a list that gave it would let in a device that nobody has in front
// of them (D112; docs/04-api.md, section 8.6).
func (s *Server) handleAdminPairings(w http.ResponseWriter, r *http.Request) {
	now := s.now().UnixMilli()
	list, err := s.db.OpenPairings(r.Context(), now)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	out := []map[string]any{}
	for _, p := range list {
		out = append(out, map[string]any{"device": map[string]string{"name": p.Device.Name, "client": p.Device.Client},
			"created_at": p.CreatedAt, "expires_in_ms": max(0, p.ExpiresAt-now)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"pairings": out})
}

// signedInOrLocal wraps a route that takes any user's token, of either
// scope, or the local admin token from the server's own host, as approving
// a pairing does.
func (s *Server) signedInOrLocal(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.isLocalToken(bearer(r)) {
			s.admin(h)(w, r)
			return
		}
		s.signedIn(h)(w, r)
	}
}

// isLocalToken reports whether a token is the local admin token.
func (s *Server) isLocalToken(token string) bool {
	return s.adminHash != nil && auth.LooksLikeToken(token) &&
		subtle.ConstantTimeCompare(auth.HashToken(token), s.adminHash) == 1
}
