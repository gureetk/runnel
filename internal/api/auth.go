// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gureetk/runnel/internal/auth"
	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/model"
)

const (
	// touchEvery is how often a token's last_used_at is written at most
	// (docs/08-decisions.md, P7).
	touchEvery = 10 * time.Minute
	// loginTries wrong sign-ins a minute from one address are allowed
	// (docs/04-api.md, section 3.2).
	loginTries = 5
	// nameTries wrong sign-ins in nameWindow at one name are allowed, from
	// all addresses together (D112). One address makes at most 50 in that
	// time, and two 100, so a name is used up by three addresses or more. Of
	// IPv6 a whole /64 is one address here (addressKey).
	nameTries  = 120
	nameWindow = 10 * time.Minute
)

// caller is who made a request: a signed-in user, or the subcommands with
// the local admin token, which have no user.
type caller struct {
	user    model.User
	tokenID int64       // the token the user signed in with
	scope   model.Scope // what that token may do (D62); the local admin token has none
	access  db.Access   // which libraries the caller may see (D99)
	seq     int64       // the last change to what is theirs alone, for the ETags (D119)
	local   bool
}

// callerWith is the caller that a token, as it was just read, stands for.
func callerWith(t db.TokenUser) caller {
	return caller{user: t.User, tokenID: t.TokenID, scope: t.Scope, access: t.Access, seq: t.Seq}
}

// full reports whether the caller may do everything its person may: a
// full token, or the local admin token. A playback token may not.
func (c caller) full() bool { return c.local || c.scope == model.ScopeFull }

func callerOf(ctx context.Context) caller {
	c, _ := ctx.Value(callerKey).(caller)
	return c
}

func withCaller(r *http.Request, c caller) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), callerKey, c))
}

// bearer is the token in the Authorization header, or "".
func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > len("Bearer ") && strings.EqualFold(h[:len("Bearer ")], "Bearer ") {
		return strings.TrimSpace(h[len("Bearer "):])
	}
	return ""
}

// Who a route takes is said by the one wrapper it is added with
// (docs/04-api.md, sections 1, 3 and 8; D62):
//
//	none      nobody's token: GET /server, sign-in, setup, a pairing's start and poll, images
//	signedIn  a device's token of either scope, in the header
//	media     the same, or a media token as ?t=
//	admin     an admin's full token in the header, or the local admin token
//
// The two pairing calls that the local admin token also makes are added
// with signedInOrLocal (pairing.go), which is admin for that token and
// signedIn for every other.
//
// A device's token is taken from the header only, and a media token from
// the address only. A test walks every route with each kind of token, and
// fails on a route that it has no line for (TestWhatEachTokenMayDo).

// signedIn wraps a route that needs a user's token in the Authorization
// header. The token may be of either scope: what a playback token may not
// do outside administration, the handler refuses (handlePairApprove).
func (s *Server) signedIn(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := s.userOf(w, r, bearer(r))
		if !ok {
			return
		}
		h(w, withCaller(r, callerWith(t)))
	}
}

// media wraps a media route, a GET under /files/{id}/. It takes a device's
// token in the header as signedIn does, or a media token as ?t=, for a
// player that cannot send headers (docs/04-api.md, section 1). A t in the
// address decides alone, and is one media token or is refused: a device's
// token never works there, with a good header or without, nor beside a
// media token as a second t (D62).
func (s *Server) media(h http.HandlerFunc) http.HandlerFunc {
	signedIn := s.signedIn(h)
	return func(w http.ResponseWriter, r *http.Request) {
		given, has := r.URL.Query()["t"]
		if !has {
			signedIn(w, r)
			return
		}
		if len(given) != 1 {
			s.fail(w, r, http.StatusUnauthorized, "unauthorized", "an address takes one media token as t, and nothing else")
			return
		}
		t, ok := s.userOfMediaToken(w, r, given[0])
		if !ok {
			return
		}
		h(w, withCaller(r, callerWith(t)))
	}
}

// admin wraps a route of docs/04-api.md, section 8: it takes an admin's
// full token, or the local admin token from the server's own host. A
// playback token is refused whoever its person is (D62).
func (s *Server) admin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := bearer(r)
		if s.adminHash != nil && auth.LooksLikeToken(token) &&
			subtle.ConstantTimeCompare(auth.HashToken(token), s.adminHash) == 1 {
			if !fromThisHost(r) || proxied(r) {
				s.fail(w, r, http.StatusUnauthorized, "unauthorized", "the local admin token is taken only from the server's own host")
				return
			}
			h(w, withCaller(r, caller{access: db.AllAccess(), local: true}))
			return
		}
		t, ok := s.userOf(w, r, token)
		if !ok {
			return
		}
		if !t.User.IsAdmin {
			s.fail(w, r, http.StatusForbidden, "forbidden", "this needs an admin")
			return
		}
		if t.Scope != model.ScopeFull {
			s.playbackOnly(w, r, "this device is signed in to browse and to watch: managing the server needs a sign-in with a password, or a device that was let in to manage it")
			return
		}
		h(w, withCaller(r, callerWith(t)))
	}
}

// playbackOnly answers 403 with the code playback_only: the token is a
// playback token, and the call is one that only a full token makes
// (docs/04-api.md, section 9; D62).
func (s *Server) playbackOnly(w http.ResponseWriter, r *http.Request, message string) {
	s.fail(w, r, http.StatusForbidden, "playback_only", message)
}

// userOf looks up the user of a device's token, or answers 401 and reports
// false. A media token is not one: it has another prefix and another
// length, and is taken by userOfMediaToken alone.
func (s *Server) userOf(w http.ResponseWriter, r *http.Request, token string) (db.TokenUser, bool) {
	if !auth.LooksLikeToken(token) {
		s.fail(w, r, http.StatusUnauthorized, "unauthorized", "a token is needed, in the Authorization header")
		return db.TokenUser{}, false
	}
	t, err := s.db.UserByToken(r.Context(), auth.HashToken(token))
	if errors.Is(err, db.ErrNotFound) {
		s.fail(w, r, http.StatusUnauthorized, "unauthorized", "the token is unknown or signed out")
		return db.TokenUser{}, false
	}
	if err != nil {
		s.internal(w, r, err)
		return db.TokenUser{}, false
	}
	s.touch(t)
	return t, true
}

// userOfMediaToken looks up the user of a media token from an address, or
// answers 401 and reports false (docs/04-api.md, section 3.5; D62). The
// token names its device's token, which must still be signed in, and is
// signed over that token's stored hash: so it ends with its device's
// sign-in, and anything else in ?t=, a device's token among it, is
// refused.
func (s *Server) userOfMediaToken(w http.ResponseWriter, r *http.Request, token string) (db.TokenUser, bool) {
	const refused = "an address takes a media token only, from POST /auth/media-token: this one is none, has ended, or its device is signed out"
	// The device's row is read before the signature is checked, because
	// the signature is over that row's hash. So the time an answer takes
	// can say whether a token's id is in use, and no more: an id is a
	// count of sign-ins, and says nothing of the token.
	m, ok := auth.ParseMediaToken(token)
	if !ok || s.now().UnixMilli() >= m.Ends {
		s.fail(w, r, http.StatusUnauthorized, "unauthorized", refused)
		return db.TokenUser{}, false
	}
	t, hash, err := s.db.UserByTokenID(r.Context(), m.TokenID)
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		s.internal(w, r, err)
		return db.TokenUser{}, false
	}
	if err != nil || !m.Signed(s.mediaKey, hash) {
		s.fail(w, r, http.StatusUnauthorized, "unauthorized", refused)
		return db.TokenUser{}, false
	}
	s.touch(t)
	return t, true
}

// touch writes a token's last_used_at when it is ten minutes old or more,
// outside the request, so that a request never waits for the writer.
func (s *Server) touch(t db.TokenUser) {
	now := s.now().UnixMilli()
	if now-t.LastUsedAt < touchEvery.Milliseconds() {
		return
	}
	s.touchMu.Lock()
	if last, ok := s.touched[t.TokenID]; ok && now-last < touchEvery.Milliseconds() {
		s.touchMu.Unlock()
		return
	}
	if len(s.touched) > 10_000 {
		clear(s.touched)
	}
	s.touched[t.TokenID] = now
	s.touchMu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.db.TouchToken(ctx, t.TokenID, now); err != nil && !errors.Is(err, db.ErrClosed) {
			s.log.Warn("could not record a token's use", "err", err)
		}
	}()
}

// fromThisHost reports whether a request comes from the machine the server
// runs on: from a loopback address, or from the very address it arrived at.
func fromThisHost(r *http.Request) bool {
	ip := remoteIP(r)
	if !ip.IsValid() {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	la, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	return ok && la.AddrPort().Addr().Unmap() == ip
}

// proxied reports whether a reverse proxy passed the request on: it says
// whom for in Forwarded or X-Forwarded-For. Such a request may come from
// anywhere, whatever address it arrived from, so the local admin token is
// not taken on it (docs/02-architecture.md, section 10). That holds for the
// proxies of RUNNEL_TRUSTED_PROXIES too, which are believed on whom a
// request is counted against (clientAddr), and on nothing else.
func proxied(r *http.Request) bool {
	return r.Header.Get("Forwarded") != "" || r.Header.Get("X-Forwarded-For") != ""
}

// remoteIP is the address a request arrived from, IPv4 as such however the
// socket gave it, and with its zone when it is a link-local one
// (fe80::1%eth0). The zero Addr is none that could be read.
func remoteIP(r *http.Request) netip.Addr {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	return ap.Addr().Unmap()
}

// clientKey is what a request is counted under, where a limit is by address.
func (s *Server) clientKey(r *http.Request) string { return addressKey(s.clientAddr(r)) }

// addressKey is the key that an address is counted under: an IPv4 address by
// itself, and an IPv6 one with every other of its /64, since a machine takes
// as many addresses of its network's as it likes. Link-local addresses are
// all in one /64, whichever network they are on, so there each counts alone,
// with its zone, which says the network (docs/02-architecture.md, section 10;
// D112).
func addressKey(ip netip.Addr) string {
	if !ip.Is6() || ip.IsLinkLocalUnicast() {
		return ip.String()
	}
	p, _ := ip.Prefix(64) // no error: the address is valid and has 128 bits
	return p.String()
}

// clientAddr is the client a request is counted against: the address it
// arrived from, unless that is a proxy the admin named
// (RUNNEL_TRUSTED_PROXIES). X-Forwarded-For is read only then, since any
// other client can write what it likes there, and from its right end, where
// each proxy adds the address it was called from: past the named proxies, to
// the first address that is not one. What stands further left is the
// client's own word, and is not read. A header that does not lead to an
// address that way leaves the proxy's own (D112; docs/02-architecture.md,
// section 10).
func (s *Server) clientAddr(r *http.Request) netip.Addr {
	peer := remoteIP(r)
	if !s.trusts(peer) {
		return peer
	}
	lines := r.Header.Values("X-Forwarded-For")
	for i := len(lines) - 1; i >= 0; i-- {
		rest, more := lines[i], true
		for more {
			last := rest
			if at := strings.LastIndexByte(rest, ','); at >= 0 {
				rest, last = rest[:at], rest[at+1:]
			} else {
				more = false
			}
			ip, err := netip.ParseAddr(strings.Trim(last, " \t"))
			if err != nil {
				return peer
			}
			if ip = ip.Unmap(); !s.trusts(ip) {
				return ip
			}
		}
	}
	return peer
}

// trusts reports whether an address is a proxy the admin named.
func (s *Server) trusts(ip netip.Addr) bool {
	return slices.ContainsFunc(s.proxies, func(p netip.Prefix) bool { return p.Contains(ip) })
}

// takePasswordTry counts a try at a password, before the password is hashed,
// against the address it came from and against whom it is for, or answers 429
// and reports false. giveBack takes it out of both counts again: for a
// password that was right, and for a try that ended before any password was
// looked at, because the server failed or the client went away. A try whose
// password was found wrong stays counted, whoever still waits for the answer.
func (s *Server) takePasswordTry(w http.ResponseWriter, r *http.Request, whom string) (giveBack func(), ok bool) {
	addr := s.clientKey(r)
	from, wait, ok := s.logins.Take(addr)
	if !ok {
		s.tooMany(w, r, wait)
		return nil, false
	}
	at, wait, ok := s.names.Take(whom)
	if !ok {
		s.logins.GiveBack(addr, from)
		s.tooMany(w, r, wait)
		return nil, false
	}
	return func() {
		s.logins.GiveBack(addr, from)
		s.names.GiveBack(whom, at)
	}, true
}

// How large a request's JSON body may be (docs/04-api.md, section 1). A
// call that needs no token takes a few kilobytes, since anyone can send it.
const (
	bodyLimit      = 64 << 10  // every call that takes a body, but the two below
	bodyLimitSmall = 4 << 10   // sign-in, the first run, and starting or polling a pairing
	bodyLimitUndo  = 512 << 10 // putting back up to 2000 states
)

// decode reads a JSON body of at most bodyLimit bytes into v, or answers
// 400, or 413 for a body that is larger, and reports false.
func (s *Server) decode(w http.ResponseWriter, r *http.Request, v any) bool {
	return s.decodeUpTo(w, r, v, bodyLimit)
}

// decodeUpTo reads a JSON body of at most limit bytes into v, or answers
// 400, or 413 with the code too_large for a body that is larger, and
// reports false. A body that says it is too large when it is announced is
// refused without being read.
func (s *Server) decodeUpTo(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	return s.decodeBody(w, r, v, limit, false)
}

// decodeOptional is decode for a call whose body may be left out: a body
// with no bytes in it, however it is framed (a Content-Length of 0, or a
// chunked one that ends at once), leaves v as it is.
func (s *Server) decodeOptional(w http.ResponseWriter, r *http.Request, v any) bool {
	return s.decodeBody(w, r, v, bodyLimit, true)
}

func (s *Server) decodeBody(w http.ResponseWriter, r *http.Request, v any, limit int64, optional bool) bool {
	if r.ContentLength > limit {
		s.tooLarge(w, r, limit)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			s.tooLarge(w, r, limit)
			return false
		}
		if optional && errors.Is(err, io.EOF) {
			return true
		}
		s.fail(w, r, http.StatusBadRequest, "bad_request", "the body is not the JSON this call takes")
		return false
	}
	return true
}

// tooLarge answers 413 for a body over limit bytes.
func (s *Server) tooLarge(w http.ResponseWriter, r *http.Request, limit int64) {
	s.fail(w, r, http.StatusRequestEntityTooLarge, "too_large", "the body is larger than "+strconv.FormatInt(limit, 10)+" bytes")
}

// tooMany answers 429 with the seconds to wait (docs/04-api.md, section 1).
func (s *Server) tooMany(w http.ResponseWriter, r *http.Request, wait time.Duration) {
	w.Header().Set("Retry-After", retryAfter(wait))
	s.fail(w, r, http.StatusTooManyRequests, "too_many", "too many wrong tries; wait and try again")
}

// retryAfter is a wait as Retry-After gives it: whole seconds, at least one.
func retryAfter(wait time.Duration) string {
	return strconv.Itoa(max(1, int(math.Ceil(wait.Seconds()))))
}

type userBody struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	IsAdmin bool   `json:"is_admin"`
}

func userJSON(u model.User) userBody { return userBody{ID: u.ID, Name: u.Name, IsAdmin: u.IsAdmin} }

// signedInBody is what a sign-in answers, by password, by the first run's
// setup or by pairing: the device's token, what it may do, and its person
// (docs/04-api.md, section 3.2).
type signedInBody struct {
	Token string      `json:"token"`
	Scope model.Scope `json:"scope"`
	User  userBody    `json:"user"`
}

type loginRequest struct {
	Name     string `json:"name"`
	Password string `json:"password"`
	Device   struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Client string `json:"client"`
	} `json:"device"`
}

// handleLogin is POST /auth/login (docs/04-api.md, section 3.2).
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if !s.decodeUpTo(w, r, &req, bodyLimitSmall) {
		return
	}
	if req.Name == "" || req.Password == "" || req.Device.ID == "" {
		s.fail(w, r, http.StatusBadRequest, "bad_request", "name, password and device.id are needed")
		return
	}
	if len(req.Device.ID) > 200 || len(req.Device.Name) > 100 || len(req.Device.Client) > 100 {
		s.fail(w, r, http.StatusBadRequest, "bad_request", "device.id has at most 200 bytes, device.name and device.client 100")
		return
	}

	// By the name as it was given, before anyone is looked for: a name that
	// nobody has is limited as any other, and a 429 says nothing of it.
	giveBack, ok := s.takePasswordTry(w, r, auth.NameKey(req.Name))
	if !ok {
		return
	}
	u, pw, err := s.db.UserForLogin(r.Context(), req.Name)
	switch {
	case errors.Is(err, db.ErrNotFound) || (err == nil && pw == nil):
		// No such user, or one who signs in by pairing only.
		auth.WasteTime(req.Password)
		s.fail(w, r, http.StatusUnauthorized, "wrong_login", "the name or the password is wrong")
		return
	case err != nil:
		giveBack()
		s.internal(w, r, err)
		return
	}
	if !auth.CheckPassword(req.Password, *pw) {
		s.fail(w, r, http.StatusUnauthorized, "wrong_login", "the name or the password is wrong")
		return
	}
	giveBack()

	// A sign-in with the password gives a full token (D62).
	token, hash := auth.NewToken()
	dev := model.Device{ID: req.Device.ID, Name: req.Device.Name, Client: req.Device.Client}
	if err := s.db.ReplaceToken(r.Context(), u.ID, dev, hash, model.ScopeFull, s.now().UnixMilli()); err != nil {
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, signedInBody{token, model.ScopeFull, userJSON(u)})
}

type createUserRequest struct {
	Name      string          `json:"name"`
	Password  *string         `json:"password"`
	IsAdmin   bool            `json:"is_admin"`
	Libraries json.RawMessage `json:"libraries"`
}

// validName is a user name of 1 to 40 characters, with no control
// characters and no space at either end.
func validName(name string) bool {
	n := len([]rune(name))
	if n < 1 || n > 40 || strings.TrimSpace(name) != name {
		return false
	}
	for _, c := range name {
		if unicode.IsControl(c) {
			return false
		}
	}
	return true
}

// handleCreateUser is POST /admin/users (docs/04-api.md, section 8.6).
func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var req createUserRequest
	if !s.decode(w, r, &req) {
		return
	}
	if !validName(req.Name) {
		s.fail(w, r, http.StatusBadRequest, "bad_request", "a name has 1 to 40 characters, no control characters, and no space at either end")
		return
	}
	var libs []int64
	if len(req.Libraries) > 0 {
		parsed, isNull, ok := parseLibrariesField(req.Libraries)
		if !ok {
			s.fail(w, r, http.StatusBadRequest, "bad_request", "libraries is null for all libraries, or a list of library ids")
			return
		}
		if !isNull {
			libs = parsed
		}
	}
	var pw *model.Password
	if req.Password != nil {
		p, err := auth.HashPassword(*req.Password)
		if errors.Is(err, auth.ErrWeakPassword) {
			s.fail(w, r, http.StatusBadRequest, "weak_password", err.Error())
			return
		}
		if err != nil {
			s.internal(w, r, err)
			return
		}
		pw = &p
	}
	u, err := s.db.CreateUserWithLibraries(r.Context(), req.Name, pw, req.IsAdmin, libs, s.now().UnixMilli())
	switch {
	case errors.Is(err, db.ErrNameTaken):
		s.fail(w, r, http.StatusConflict, "conflict", "a user with that name exists")
		return
	case errors.Is(err, db.ErrNoLibrary):
		s.fail(w, r, http.StatusBadRequest, "bad_request", "no such library")
		return
	case err != nil:
		s.internal(w, r, err)
		return
	}
	var outLibs []int64
	if libs != nil {
		outLibs = db.OnlyLibraries(libs).Libraries()
		if outLibs == nil {
			outLibs = []int64{}
		}
	}
	writeJSON(w, http.StatusCreated, struct {
		userBody
		Libraries []int64 `json:"libraries"`
	}{userJSON(u), outLibs})
}
