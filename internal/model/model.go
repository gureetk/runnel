// SPDX-License-Identifier: GPL-3.0-or-later

// Package model holds the plain structs that more than one package uses.
// Times are Unix milliseconds (docs/02-architecture.md, section 4).
package model

// User is a person who can sign in.
type User struct {
	ID      int64
	Name    string
	IsAdmin bool
}

// Scope is what a token may do (docs/04-api.md, section 3.2; D62).
type Scope string

const (
	// ScopeFull is everything its person may do: an admin's full token
	// takes the calls of administration.
	ScopeFull Scope = "full"
	// ScopePlayback is everything a person does to browse and to watch,
	// and no call of administration, whoever the person is.
	ScopePlayback Scope = "playback"
)

// ScopeOf reads a scope as it is stored. Only "full" is full: every other
// value, one this server does not know among them, can do no more than
// ScopePlayback.
func ScopeOf(stored string) Scope {
	if stored == string(ScopeFull) {
		return ScopeFull
	}
	return ScopePlayback
}

// Device is what a client says about itself when it signs in
// (docs/04-api.md, section 3.2).
type Device struct {
	ID     string // made once by the client and kept
	Name   string // such as "Living room TV"; may be empty
	Client string // such as "runnel-androidtv/1.0.0"; may be empty
}

// Password is a password as it is stored: PBKDF2 with SHA-256.
type Password struct {
	Hash []byte
	Salt []byte
	Iter int
}

// Probe is what ffprobe found in a file, mapped to the columns the
// database keeps (docs/06-library-and-metadata.md, section 3). A zero
// number or an empty string is unknown.
type Probe struct {
	Container        string // "matroska", "webm", "mp4", "mov", "avi", "mpegts", "asf", "mpeg", …
	DurationMS       int64
	BitRate          int64
	AttachmentsBytes int64
	// CreatedAt is when the video was recorded, as its container's
	// creation_time tag says, in ms since 1970 UTC; 0 when it gives none.
	CreatedAt int64
	// StartMS is the container's start time: the earliest timestamp of
	// any stream, which a transport stream or a camera's file may start
	// well past 0, and which may be below 0. 0 when it is 0 or unknown.
	StartMS  int64
	Streams  []Stream
	Chapters []Chapter
}

// Stream is one stream of a file. Which fields mean something depends on
// its Kind.
type Stream struct {
	Index           int    // ffprobe's stream index
	Kind            string // "video", "audio", "subtitle" or "attachment"
	Codec           string
	Profile         string
	Lang            string // as the file tags it
	Title           string
	Default         bool
	Forced          bool
	HearingImpaired bool
	Comment         bool // a commentary
	Original        bool // in the work's original language
	Dub             bool // dubbed: not in the work's original language

	// Video.
	Width, Height  int // as coded, before Rotation
	PixFmt         string
	BitDepth       int
	Level          *int // nil when unknown; 0 is a level
	FPSNum, FPSDen int
	HDR            string // "hdr10", "hlg", "dv" or ""
	// Rotation is how far the picture is turned clockwise to be shown
	// upright, in whole degrees from 0 to 359: 90, 180 or 270 as phones
	// write it.
	Rotation int
	// FieldOrder is "tt", "bb", "tb" or "bt" for interlaced video, as
	// ffprobe names it, and "" for progressive video or when unknown.
	FieldOrder string
	// Transfer is "pq" or "hlg" for the transfer function of high dynamic
	// range, and "" otherwise. For Dolby Vision it is the base layer's.
	Transfer    string
	DolbyVision *DolbyVision // nil without a Dolby Vision record
	HDR10Plus   bool         // HDR10+ metadata on the first frame

	// Audio.
	Channels      int
	ChannelLayout string
	SampleRate    int
	BitRate       int64

	// Attachment.
	Filename string
	MIME     string
	Size     int64
}

// DolbyVision is a video stream's Dolby Vision configuration record.
type DolbyVision struct {
	Profile int // such as 5, 7 or 8
	// Compat is the record's dv_bl_signal_compatibility_id: what a player
	// without Dolby Vision sees in the base layer. 0 is none, as in
	// profile 5; 1 is HDR10, 2 SDR, 4 HLG, as ffmpeg's own Dolby Vision
	// encoder sets it.
	Compat int
}

// Unmapped reports a Dolby Vision video whose base layer is no picture
// without Dolby Vision: its colours are in a system of Dolby's own
// (IPTPQc2), and only the metadata beside it makes a picture of them. That
// is profile 5, and a profile from 10 on, as AV1's, that says it is
// compatible with none. A record of an older profile can lack the field,
// which then reads as 0 too, and its base layer is a picture all the same
// (docs/05-playback.md, section 4.1; D117).
func (d *DolbyVision) Unmapped() bool {
	return d != nil && (d.Profile == 5 || d.Profile >= 10 && d.Compat == 0)
}

// Chapter is one chapter of a file.
type Chapter struct {
	Index   int
	StartMS int64
	EndMS   *int64 // nil when unknown
	Title   string
}

// Library is a named set of roots holding one kind of media.
type Library struct {
	ID         int64
	Name       string
	Kind       string // "movies", "shows", "mixed" or "videos"
	Profile    string // "default" or "anime"
	NewOnHome  bool   // its new items are on Home's Recently added for every library (D56)
	Roots      []Root
	UpdatedSeq int64
}

// Root is a folder that a library scans.
type Root struct {
	ID        int64
	LibraryID int64
	Path      string // absolute, no trailing slash
	Available bool
}

// ScanResult is what one scan of a root found, as the root records it.
type ScanResult struct {
	At      int64
	MS      int64
	Added   int // new files
	Changed int // files whose size or time changed, and files that moved
	Removed int // files newly marked missing
	Error   string
}
