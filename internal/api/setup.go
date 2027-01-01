// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gureetk/runnel/internal/auth"
	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/meta"
	"github.com/gureetk/runnel/internal/model"
)

// setupTries wrong setup codes a minute from one address are allowed
// (P7).
const setupTries = 5

// Name is the server's name, as its clients show it.
func (s *Server) Name(ctx context.Context) (string, error) { return s.serverName(ctx) }

// serverName is the name clients show (docs/04-api.md, section 3.1): the
// environment's when it sets one, else the admin's setting, else the
// machine's host name.
func (s *Server) serverName(ctx context.Context) (string, error) {
	if s.info.NameFromEnv {
		return s.info.Name, nil
	}
	v, ok, err := s.db.Setting(ctx, "server_name")
	if err != nil || !ok {
		return s.info.Name, err
	}
	return v, nil
}

// handleSetup is POST /setup: the first run makes the first person, an
// admin, with the setup code (D35; docs/04-api.md, section 3.4).
func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code     string     `json:"code"`
		Name     string     `json:"name"`
		Password string     `json:"password"`
		Device   deviceBody `json:"device"`
	}
	if !s.decodeUpTo(w, r, &req, bodyLimitSmall) {
		return
	}
	done, err := s.db.SetupDone(r.Context())
	switch {
	case err != nil:
		s.internal(w, r, err)
		return
	case done:
		s.fail(w, r, http.StatusConflict, "setup_done", "this server has its first person already")
		return
	case !validName(req.Name):
		s.fail(w, r, http.StatusBadRequest, "bad_request", "a name has 1 to 40 characters, no control characters, and no space at either end")
		return
	case req.Device.ID == "" || len(req.Device.ID) > 200 || len(req.Device.Name) > 100 || len(req.Device.Client) > 100:
		s.fail(w, r, http.StatusBadRequest, "bad_request", "device.id is needed, with at most 200 bytes; device.name and device.client have at most 100")
		return
	}
	// The code comes before the password: nothing is hashed for someone who
	// does not have it. The try is counted before the code is looked at, and
	// given back unless the code is wrong.
	addr := s.clientKey(r)
	try, wait, ok := s.setupCodes.Take(addr)
	if !ok {
		s.tooMany(w, r, wait)
		return
	}
	code, ok := auth.CleanSetupCode(req.Code)
	if ok {
		if ok, err = s.db.SetupCodeIs(r.Context(), code); err != nil {
			s.setupCodes.GiveBack(addr, try)
			s.internal(w, r, err)
			return
		}
	}
	if !ok {
		s.fail(w, r, http.StatusForbidden, "wrong_code", "the setup code is wrong")
		return
	}
	s.setupCodes.GiveBack(addr, try)
	pw, err := auth.HashPassword(req.Password)
	if errors.Is(err, auth.ErrWeakPassword) {
		s.fail(w, r, http.StatusBadRequest, "weak_password", err.Error())
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	token, hash := auth.NewToken()
	dev := model.Device{ID: req.Device.ID, Name: req.Device.Name, Client: req.Device.Client}
	u, err := s.db.Setup(r.Context(), code, req.Name, pw, dev, hash, s.now().UnixMilli())
	switch {
	case errors.Is(err, db.ErrSetupDone):
		s.fail(w, r, http.StatusConflict, "setup_done", "this server has its first person already")
	case errors.Is(err, db.ErrWrongCode):
		s.fail(w, r, http.StatusForbidden, "wrong_code", "the setup code is wrong")
	case err != nil:
		s.internal(w, r, err)
	default:
		s.log.Info("the first person was made with the setup code", "user", u.ID)
		writeJSON(w, http.StatusOK, signedInBody{token, model.ScopeFull, userJSON(u)})
	}
}

// handleSetupCode is GET /admin/setup-code, for runnel setup-code: the
// local admin token only.
func (s *Server) handleSetupCode(w http.ResponseWriter, r *http.Request) {
	if !callerOf(r.Context()).local {
		s.fail(w, r, http.StatusForbidden, "forbidden", "the setup code is for the server's own shell")
		return
	}
	code, err := s.db.SetupCode(r.Context(), auth.NewSetupCode)
	switch {
	case err != nil:
		s.internal(w, r, err)
	case code == "":
		s.fail(w, r, http.StatusConflict, "setup_done", "this server has its first person already: no setup code is needed")
	default:
		writeJSON(w, http.StatusOK, map[string]string{"code": auth.ShowSetupCode(code)})
	}
}

type settingBody struct {
	Value  string `json:"value"`
	Locked bool   `json:"locked"`
}

// settings answers what GET and PATCH /admin/settings return.
func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	name, err := s.serverName(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	key, err := s.keySetting(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	anime, err := s.animeSetting(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"server_name": settingBody{Value: name, Locked: s.info.NameFromEnv},
		"tmdb_key":    key,
		"anime_files": anime,
		// Set by the environment alone (RUNNEL_LANGUAGE).
		"metadata_language": s.language,
	})
}

// handleSettings is GET /admin/settings (docs/04-api.md, section 8.1).
func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) { s.settings(w, r) }

// handlePatchSettings is PATCH /admin/settings: the server's name, or
// with null the host name again; the metadata key, checked with the
// provider before it is kept, or with null none. Everything asked is
// checked before anything is written.
func (s *Server) handlePatchSettings(w http.ResponseWriter, r *http.Request) {
	var raw map[string]json.RawMessage
	if !s.decode(w, r, &raw) {
		return
	}
	req := map[string]*string{}
	var anime *bool
	for k, v := range raw {
		switch k {
		case "server_name", "tmdb_key":
			var sv *string
			if json.Unmarshal(v, &sv) != nil {
				s.fail(w, r, http.StatusBadRequest, "bad_request", k+" is a string, or null")
				return
			}
			req[k] = sv
		case "anime_files":
			if json.Unmarshal(v, &anime) != nil || anime == nil {
				s.fail(w, r, http.StatusBadRequest, "bad_request", "anime_files is true or false")
				return
			}
		default:
			s.fail(w, r, http.StatusBadRequest, "bad_request", "the settings are server_name, tmdb_key and anime_files")
			return
		}
	}
	name, setName := req["server_name"]
	if setName {
		if s.info.NameFromEnv {
			s.fail(w, r, http.StatusConflict, "locked", "RUNNEL_NAME sets the server's name")
			return
		}
		if name != nil && !validName(*name) {
			s.fail(w, r, http.StatusBadRequest, "bad_request", "a server name has 1 to 40 characters, no control characters, and no space at either end")
			return
		}
	}
	key, setKey := req["tmdb_key"]
	if setKey {
		if s.envKey != "" {
			s.fail(w, r, http.StatusConflict, "locked", "RUNNEL_TMDB_KEY sets the metadata key")
			return
		}
		if key != nil && !s.checkKey(w, r, *key) {
			return
		}
	}
	if setName {
		if err := s.db.SetSetting(r.Context(), "server_name", name); err != nil {
			s.internal(w, r, err)
			return
		}
	}
	if setName && s.named != nil {
		now, err := s.serverName(r.Context())
		if err != nil {
			s.internal(w, r, err)
			return
		}
		s.named(now)
	}
	if setKey {
		if err := s.db.SetMetadataKey(r.Context(), key, s.now().UnixMilli()); err != nil {
			s.internal(w, r, err)
			return
		}
		if s.metadata != nil {
			s.metadata.Forget()
		}
		if key != nil {
			s.log.Info("the metadata key was changed")
			if s.fetches != nil {
				s.fetches.KeySet(context.WithoutCancel(r.Context()))
			}
		} else {
			s.log.Info("the metadata key was removed")
		}
	}
	if anime != nil && !s.setAnime(w, r, *anime) {
		return
	}
	s.settings(w, r)
}

// AnimeFiles downloads the anime profile's files, once an admin agrees
// (D54).
type AnimeFiles interface {
	Files() []meta.AnimeFile
	Queue(ctx context.Context) (int, error)
	// Drop removes what was read from them, when an admin withdraws.
	Drop(ctx context.Context) error
}

type animeFileBody struct {
	meta.AnimeFile
	Licence   *string `json:"licence"`
	EveryDays int     `json:"every_days"`
	Version   *string `json:"version"`
	Entries   int     `json:"entries"`
	FetchedAt *int64  `json:"fetched_at"`
	Error     *string `json:"error"`
}

type animeBody struct {
	Enabled bool            `json:"enabled"`
	Files   []animeFileBody `json:"files"`
}

// animeSetting is whether an admin agreed to the anime files' download,
// and what each file is, where it comes from, its licence, and what the
// server holds of it (docs/04-api.md, section 8.1).
func (s *Server) animeSetting(ctx context.Context) (animeBody, error) {
	b := animeBody{Files: []animeFileBody{}}
	v, _, err := s.db.Setting(ctx, meta.AnimeSetting)
	if err != nil {
		return b, err
	}
	b.Enabled = v == "on"
	have, err := s.db.AnimeSources(ctx)
	if err != nil {
		return b, err
	}
	for _, f := range meta.AnimeFiles {
		fb := animeFileBody{AnimeFile: f, EveryDays: int(f.Every / (24 * time.Hour))}
		if f.Licence != "" {
			fb.Licence = &fb.AnimeFile.Licence
		}
		if h, ok := have[f.Name]; ok {
			if v := strings.TrimPrefix(h.Version, "tag:"); v != "" {
				fb.Version = &v
			}
			fb.Entries = h.Entries
			if h.FetchedAt > 0 {
				fb.FetchedAt = &h.FetchedAt
			}
			if h.Error != "" {
				fb.Error = &h.Error
			}
		}
		b.Files = append(b.Files, fb)
	}
	return b, nil
}

// setAnime records an admin's agreement to the anime files' download, and
// queues it; or its withdrawal, which drops what was read from them.
func (s *Server) setAnime(w http.ResponseWriter, r *http.Request, on bool) bool {
	ctx := r.Context()
	if on {
		v := "on"
		if err := s.db.SetSetting(ctx, meta.AnimeSetting, &v); err != nil {
			s.internal(w, r, err)
			return false
		}
		s.log.Info("an admin agreed to the anime files' download")
		if s.anime != nil {
			if _, err := s.anime.Queue(context.WithoutCancel(ctx)); err != nil {
				s.internal(w, r, err)
				return false
			}
		}
		return true
	}
	if err := s.db.SetSetting(ctx, meta.AnimeSetting, nil); err != nil {
		s.internal(w, r, err)
		return false
	}
	if _, err := s.db.CancelWork(ctx, "anime", 0); err != nil {
		s.internal(w, r, err)
		return false
	}
	drop := s.db.DropAnime
	if s.anime != nil {
		drop = s.anime.Drop
	}
	if err := drop(ctx); err != nil {
		s.internal(w, r, err)
		return false
	}
	s.log.Info("the anime files' download was turned off, and what was read from them dropped")
	return true
}
