// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/gureetk/runnel/internal/auth"
	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/model"
)

type myDeviceBody struct {
	ID         int64       `json:"id"`
	Name       string      `json:"name"`
	Client     string      `json:"client"`
	Scope      model.Scope `json:"scope"`
	SignedInAt int64       `json:"signed_in_at"`
	LastUsedAt *int64      `json:"last_used_at"`
	Current    bool        `json:"current"`
}

func myDeviceJSON(d db.Device, current int64) myDeviceBody {
	return myDeviceBody{ID: d.ID, Name: d.Name, Client: d.Client, Scope: d.Scope, SignedInAt: d.SignedInAt,
		LastUsedAt: int64OrNil(d.LastUsedAt), Current: d.ID == current}
}

// handleMe is GET /auth/me: the user and the device of the token
// (docs/04-api.md, section 3.5).
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r.Context())
	dev, err := s.db.DeviceOf(r.Context(), c.tokenID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	pw, err := s.db.PasswordOf(r.Context(), c.user.ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user": struct {
			userBody
			HasPassword bool `json:"has_password"`
		}{userJSON(c.user), pw != nil},
		"device": myDeviceJSON(dev, c.tokenID),
	})
}

// handleLogout is POST /auth/logout: signs out the token it is called
// with.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r.Context())
	// A token signs itself out, whatever its scope.
	if err := s.db.SignOut(r.Context(), c.user.ID, c.tokenID, model.ScopeFull); err != nil && !errors.Is(err, db.ErrNotFound) {
		s.internal(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleMediaToken is POST /auth/media-token: a media token for the device
// that asks, which an address carries as ?t= (docs/04-api.md, section 3.5;
// D62). Nothing is stored: the token is signed over the device's own
// token, as it is stored, and ends with it.
func (s *Server) handleMediaToken(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r.Context())
	// signedIn found the caller's row by this hash.
	stored := auth.HashToken(bearer(r))
	token := auth.NewMediaToken(s.mediaKey, c.tokenID, stored, s.now().Add(auth.MediaTokenLife))
	writeJSON(w, http.StatusOK, struct {
		MediaToken  string `json:"media_token"`
		ExpiresInMS int64  `json:"expires_in_ms"`
	}{token, auth.MediaTokenLife.Milliseconds()})
}

// handleSetMyPassword is PUT /auth/me/password. A wrong current password
// counts with failed sign-ins. Tokens stay valid, unless sign_out_others
// asks that the person's other devices be signed out, and with them the
// pairings approved as the person that no device has collected (D62).
func (s *Server) handleSetMyPassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Current       string `json:"current"`
		New           string `json:"new"`
		SignOutOthers bool   `json:"sign_out_others"`
	}
	if !s.decode(w, r, &req) {
		return
	}
	c := callerOf(r.Context())
	pw, err := s.db.PasswordOf(r.Context(), c.user.ID)
	switch {
	case err != nil:
		s.internal(w, r, err)
		return
	case pw == nil:
		s.fail(w, r, http.StatusForbidden, "forbidden", "you sign in by pairing only; an admin sets a first password")
		return
	}
	// Counted for the person and not for their name: whoever tries their
	// name without being signed in does not keep them from changing their
	// password (D112).
	giveBack, ok := s.takePasswordTry(w, r, "person "+strconv.FormatInt(c.user.ID, 10))
	if !ok {
		return
	}
	if !auth.CheckPassword(req.Current, *pw) {
		s.fail(w, r, http.StatusUnauthorized, "wrong_login", "the current password is wrong")
		return
	}
	giveBack()
	hashed, err := auth.HashPassword(req.New)
	if errors.Is(err, auth.ErrWeakPassword) {
		s.fail(w, r, http.StatusBadRequest, "weak_password", "a password has at least ten characters")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	// The device that changes the password stays signed in.
	var keepOnly int64
	if req.SignOutOthers {
		keepOnly = c.tokenID
	}
	out, err := s.db.SetPassword(r.Context(), c.user.ID, hashed, keepOnly)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if req.SignOutOthers {
		s.log.Info("a change of password signed the person's other devices out", "user", c.user.ID,
			"devices", out.Devices, "approvals", out.Approvals)
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleMyDevices is GET /auth/me/devices.
func (s *Server) handleMyDevices(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r.Context())
	list, err := s.db.Devices(r.Context(), c.user.ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	out := []myDeviceBody{}
	for _, d := range list {
		out = append(out, myDeviceJSON(d, c.tokenID))
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out})
}

// handleSignOutDevice is DELETE /auth/me/devices/{id}: signs one of the
// user's devices out. A playback token signs out itself and the person's
// other playback devices, and no full one: a token ends no sign-in that
// holds more than it does (docs/04-api.md, sections 3.2 and 3.5; D62).
func (s *Server) handleSignOutDevice(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r.Context())
	id, perr := strconv.ParseInt(r.PathValue("id"), 10, 64)
	err := db.ErrNotFound
	if perr == nil {
		err = s.db.SignOut(r.Context(), c.user.ID, id, c.scope)
	}
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, db.ErrNotFound):
		s.fail(w, r, http.StatusNotFound, "not_found", "no such device of yours")
	case errors.Is(err, db.ErrNeedsFull):
		s.playbackOnly(w, r, "this device is signed in to browse and to watch: signing out a device that may do more needs a sign-in with a password, or a change of password that signs the others out")
	default:
		s.internal(w, r, err)
	}
}

type adminUserBody struct {
	userBody
	HasPassword  bool    `json:"has_password"`
	Devices      int     `json:"devices"`
	LastActiveAt *int64  `json:"last_active_at"`
	Libraries    []int64 `json:"libraries"`
}

func adminUserJSON(u db.UserRow) adminUserBody {
	return adminUserBody{userJSON(u.User), u.HasPassword, u.Devices, int64OrNil(u.LastActiveAt), u.Libraries}
}

// parseLibrariesField parses a JSON "libraries" field: null (isNull=true), or
// an array of positive integer library ids (possibly empty).
func parseLibrariesField(raw json.RawMessage) (libs []int64, isNull bool, ok bool) {
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, true, true
	}
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, false, false
	}
	var vals []int64
	if err := json.Unmarshal(trimmed, &vals); err != nil {
		return nil, false, false
	}
	for _, id := range vals {
		if id <= 0 {
			return nil, false, false
		}
	}
	if vals == nil {
		vals = []int64{}
	}
	return vals, false, true
}

// handleAdminUsers is GET /admin/users (docs/04-api.md, section 8.6).
func (s *Server) handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	list, err := s.db.Users(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	out := []adminUserBody{}
	for _, u := range list {
		out = append(out, adminUserJSON(u))
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": out})
}

// pathID reads the {id} of the path, or answers 404 with what it names.
func (s *Server) pathID(w http.ResponseWriter, r *http.Request, what string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		s.fail(w, r, http.StatusNotFound, "not_found", "no such "+what)
		return 0, false
	}
	return id, true
}

// handleChangeUser is PATCH /admin/users/{id}: a new name, a new password
// or none, admin or not, and library access, all of it or none
// (docs/04-api.md, section 8.6). It returns the person as GET /admin/users
// lists them.
func (s *Server) handleChangeUser(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r, "user")
	if !ok {
		return
	}
	var req map[string]json.RawMessage
	if !s.decode(w, r, &req) {
		return
	}
	var c db.UserChange
	for k, raw := range req {
		switch k {
		case "name":
			if json.Unmarshal(raw, &c.Name) != nil || c.Name == nil || !validName(*c.Name) {
				s.fail(w, r, http.StatusBadRequest, "bad_request", "a name has 1 to 40 characters, no control characters, and no space at either end")
				return
			}
		case "password":
			var pw *string
			if json.Unmarshal(raw, &pw) != nil {
				s.fail(w, r, http.StatusBadRequest, "bad_request", "password is a string, or null for none")
				return
			}
			if pw == nil {
				c.NoPassword = true
				continue
			}
			hashed, err := auth.HashPassword(*pw)
			if errors.Is(err, auth.ErrWeakPassword) {
				s.fail(w, r, http.StatusBadRequest, "weak_password", "a password has at least ten characters")
				return
			}
			if err != nil {
				s.internal(w, r, err)
				return
			}
			c.Password = &hashed
		case "is_admin":
			if json.Unmarshal(raw, &c.IsAdmin) != nil || c.IsAdmin == nil {
				s.fail(w, r, http.StatusBadRequest, "bad_request", "is_admin is true or false")
				return
			}
		case "libraries":
			libs, isNull, ok := parseLibrariesField(raw)
			if !ok {
				s.fail(w, r, http.StatusBadRequest, "bad_request", "libraries is null for all libraries, or a list of library ids")
				return
			}
			c.SetLibraries = true
			if !isNull {
				c.Libraries = libs
			}
		default:
			s.fail(w, r, http.StatusBadRequest, "bad_request", "a person's changes are name, password, is_admin and libraries")
			return
		}
	}
	switch err := s.db.ChangeUser(r.Context(), id, c); {
	case errors.Is(err, db.ErrNotFound):
		s.fail(w, r, http.StatusNotFound, "not_found", "no such user")
		return
	case errors.Is(err, db.ErrNameTaken):
		s.fail(w, r, http.StatusConflict, "conflict", "a user with that name exists")
		return
	case errors.Is(err, db.ErrLastAdmin):
		s.fail(w, r, http.StatusConflict, "last_admin", "the server would have no admin")
		return
	case errors.Is(err, db.ErrNoLibrary):
		s.fail(w, r, http.StatusBadRequest, "bad_request", "no such library")
		return
	case err != nil:
		s.internal(w, r, err)
		return
	}
	s.stopDisallowedStreams(r.Context(), id)
	list, err := s.db.Users(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	for _, u := range list {
		if u.ID == id {
			writeJSON(w, http.StatusOK, adminUserJSON(u))
			return
		}
	}
	s.fail(w, r, http.StatusNotFound, "not_found", "no such user")
}

// handleDeleteUser is DELETE /admin/users/{id}: the person goes with
// their progress, their list and their sign-ins.
func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r, "user")
	if !ok {
		return
	}
	switch err := s.db.DeleteUser(r.Context(), id); {
	case errors.Is(err, db.ErrNotFound):
		s.fail(w, r, http.StatusNotFound, "not_found", "no such user")
	case errors.Is(err, db.ErrLastAdmin):
		s.fail(w, r, http.StatusConflict, "last_admin", "the server would have no admin")
	case err != nil:
		s.internal(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleAdminTokens is GET /admin/tokens: every signed-in device, one
// entry for each person on a device, shaped as GET /auth/me/devices
// shapes them, with the person.
func (s *Server) handleAdminTokens(w http.ResponseWriter, r *http.Request) {
	list, err := s.db.AllDevices(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	type ref struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	type row struct {
		myDeviceBody
		User ref `json:"user"`
	}
	current := callerOf(r.Context()).tokenID
	out := []row{}
	for _, d := range list {
		out = append(out, row{myDeviceJSON(d.Device, current), ref{d.UserID, d.UserName}})
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out})
}

// handleRevokeToken is DELETE /admin/tokens/{id}: signs a device out.
func (s *Server) handleRevokeToken(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r, "device")
	if !ok {
		return
	}
	switch err := s.db.RevokeToken(r.Context(), id); {
	case errors.Is(err, db.ErrNotFound):
		s.fail(w, r, http.StatusNotFound, "not_found", "no such device")
	case err != nil:
		s.internal(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
