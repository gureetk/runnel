// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/gureetk/runnel/internal/play"
)

// Encoders is what the server found it can encode (docs/05-playback.md,
// section 8).
type Encoders interface {
	// Last is the last check's result: no rows before the first.
	Last() play.Result
	// Check runs the check again, or refuses with play.ErrBusy while a
	// transcode runs.
	Check(ctx context.Context) (play.Result, error)
}

type encoderRow struct {
	V       string  `json:"v"`
	Depth   int     `json:"depth"`
	How     string  `json:"how"`
	Encoder string  `json:"encoder"`
	Works   bool    `json:"works"`
	Error   *string `json:"error"`
}

type sourceKind struct {
	Codec   string `json:"codec"`
	Profile string `json:"profile"`
	Depth   int    `json:"depth"`
}

// trippedRow is a rung of the ladder that transcodes of one kind of source
// and target skip, because it failed lately (docs/05-playback.md, section
// 4.3).
type trippedRow struct {
	Source sourceKind `json:"source"`
	V      string     `json:"v"`
	Depth  int        `json:"depth"`
	// Decode is "hardware" or "software"; the encoder is on the GPU for
	// every rung that can be tripped.
	Decode   string `json:"decode"`
	Encoder  string `json:"encoder"`
	FailedAt int64  `json:"failed_at"`
	Until    int64  `json:"until"`
	Error    string `json:"error"`
}

type encodersBody struct {
	CheckedAt *int64       `json:"checked_at"`
	HW        string       `json:"hw"`
	Encoders  []encoderRow `json:"encoders"`
	Tripped   []trippedRow `json:"tripped"`
}

// encodersJSON is what GET /admin/encoders answers: the check's result,
// and the rungs that transcodes skip now.
func (s *Server) encodersJSON(res play.Result) encodersBody {
	b := encodersBody{HW: res.HW(), Encoders: []encoderRow{}, Tripped: []trippedRow{}}
	if !res.CheckedAt.IsZero() {
		at := res.CheckedAt.UnixMilli()
		b.CheckedAt = &at
	}
	for _, r := range res.Rows {
		row := encoderRow{V: r.V, Depth: r.Depth, How: r.How, Encoder: r.Encoder, Works: r.Works}
		if r.Error != "" {
			e := r.Error
			row.Error = &e
		}
		b.Encoders = append(b.Encoders, row)
	}
	if s.transcodes == nil {
		return b
	}
	for _, f := range s.transcodes.Failures() {
		decode := "software"
		if f.Rung == play.HardwareBoth {
			decode = "hardware"
		}
		b.Tripped = append(b.Tripped, trippedRow{Source: sourceKind{Codec: f.Codec, Profile: f.Profile, Depth: f.Depth},
			V: f.V, Depth: f.VDepth, Decode: decode, Encoder: f.Encoder, FailedAt: f.At.UnixMilli(), Until: f.Until.UnixMilli(),
			Error: f.Error})
	}
	return b
}

// lastEncoders is the last check's result; nothing without Encoders.
func (s *Server) lastEncoders() play.Result {
	if s.encoders == nil {
		return play.Result{}
	}
	return s.encoders.Last()
}

// handleEncoders is GET /admin/encoders (docs/04-api.md, section 8.7).
func (s *Server) handleEncoders(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.encodersJSON(s.lastEncoders()))
}

// handleCheckEncoders is POST /admin/encoders/check: the check again, which
// takes a few seconds, and its result. A check that runs clears every rung
// that failed lately: what it found working is tried again, and what it
// did not is off the ladder anyway (D63).
func (s *Server) handleCheckEncoders(w http.ResponseWriter, r *http.Request) {
	if s.encoders == nil {
		writeJSON(w, http.StatusOK, s.encodersJSON(play.Result{}))
		return
	}
	res, err := s.encoders.Check(r.Context())
	if errors.Is(err, play.ErrBusy) {
		s.fail(w, r, http.StatusServiceUnavailable, "busy", "a transcode is running: check again when it ends")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if s.transcodes != nil {
		if n := len(s.transcodes.Failures()); n > 0 {
			s.log.Info("the encoders' check clears the rungs that failed", "tripped", n)
		}
		s.transcodes.ClearFailures()
	}
	attrs := []any{"hw", res.HW()}
	for _, row := range res.Rows {
		if row.Works {
			attrs = append(attrs, play.RowName(row), "works")
		} else {
			attrs = append(attrs, play.RowName(row), row.Error)
		}
	}
	s.log.Info("encoders checked", attrs...)
	writeJSON(w, http.StatusOK, s.encodersJSON(res))
}
