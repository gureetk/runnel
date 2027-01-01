// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"

	"github.com/gureetk/runnel/internal/db"
	"github.com/gureetk/runnel/internal/model"
	"github.com/gureetk/runnel/internal/play"
)

type rootStateBody struct {
	ID        int64 `json:"id"`
	Available bool  `json:"available"`
}

type libraryBody struct {
	ID        int64           `json:"id"`
	Name      string          `json:"name"`
	Kind      string          `json:"kind"`
	NewOnHome bool            `json:"new_on_home"`
	Items     int             `json:"items"`
	Unplayed  int             `json:"unplayed"`
	Formats   []formatBody    `json:"formats"`
	Roots     []rootStateBody `json:"roots"`
	Seq       int64           `json:"seq"`
}

// formatBody is a kind of video a library holds (docs/04-api.md, section
// 4.1), named as on the detail's video.
type formatBody struct {
	Codec    *string `json:"codec"`
	BitDepth *int    `json:"bit_depth"`
	Files    int     `json:"files"`
}

// handleLibraries is GET /libraries (docs/04-api.md, section 4.1).
func (s *Server) handleLibraries(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r.Context())
	libs, err := s.db.Libraries(r.Context(), c.access)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	counts, err := s.db.ItemCounts(r.Context(), c.access)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	unplayed, err := s.db.UnplayedByLibrary(r.Context(), c.user.ID, c.access)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	formats, err := s.db.LibraryFormats(r.Context(), c.access)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	out := []libraryBody{}
	for _, l := range libs {
		b := libraryBody{ID: l.ID, Name: l.Name, Kind: l.Kind, NewOnHome: l.NewOnHome, Items: counts[l.ID], Unplayed: unplayed[l.ID],
			Formats: []formatBody{}, Roots: []rootStateBody{}, Seq: l.UpdatedSeq}
		for _, f := range formats[l.ID] {
			fb := formatBody{Codec: strOrNil(f.Codec), Files: f.Files}
			if f.BitDepth != 0 {
				fb.BitDepth = &f.BitDepth
			}
			b.Formats = append(b.Formats, fb)
		}
		for _, root := range l.Roots {
			b.Roots = append(b.Roots, rootStateBody{ID: root.ID, Available: root.Available})
		}
		out = append(out, b)
	}
	writeJSON(w, http.StatusOK, map[string]any{"libraries": out})
}

// cardBody is a card (docs/04-api.md, section 2.1). What metadata brings
// is absent until it has arrived.
type cardBody struct {
	ID            int64                   `json:"id"`
	Type          string                  `json:"type"`
	LibraryID     int64                   `json:"library_id"`
	RootID        *int64                  `json:"root_id,omitempty"`
	Folder        *string                 `json:"folder,omitempty"`
	Title         string                  `json:"title"`
	SortTitle     string                  `json:"sort_title"`
	Overview      string                  `json:"overview,omitempty"`
	Year          *int                    `json:"year,omitempty"`
	Date          string                  `json:"date,omitempty"`
	RuntimeMS     *int64                  `json:"runtime_ms,omitempty"`
	Rating        *float64                `json:"rating,omitempty"`
	ContentRating string                  `json:"content_rating,omitempty"`
	Genres        []string                `json:"genres,omitempty"`
	CollectionID  *int64                  `json:"collection_id,omitempty"`
	Credit        *creditBody             `json:"credit,omitempty"`
	SeriesID      *int64                  `json:"series_id,omitempty"`
	SeasonID      *int64                  `json:"season_id,omitempty"`
	SeriesTitle   string                  `json:"series_title,omitempty"`
	Season        *int                    `json:"season,omitempty"`
	Episode       *episodeNumber          `json:"episode,omitempty"`
	EpisodeOrder  *float64                `json:"episode_order,omitempty"`
	EpisodeEnd    *int                    `json:"episode_end,omitempty"`
	Absolute      *int                    `json:"absolute,omitempty"`
	Available     bool                    `json:"available"`
	Images        map[string]db.CardImage `json:"images,omitempty"`
	State         *stateBody              `json:"state,omitempty"`
	Play          *db.Play                `json:"play,omitempty"`
	Counts        *countsBody             `json:"counts,omitempty"`
	ListedAt      *int64                  `json:"listed_at,omitempty"`
	NewEpisodes   *int                    `json:"new_episodes,omitempty"`
	AddedAt       int64                   `json:"added_at"`
	Seq           int64                   `json:"seq"`
}

// countsBody is a series' or a season's counts. A series counts its
// episodes and seasons outside the specials. unplayed is the signed-in
// user's.
type countsBody struct {
	Episodes *int `json:"episodes,omitempty"` // series and seasons
	Unplayed *int `json:"unplayed,omitempty"`
	Seasons  *int `json:"seasons,omitempty"`
	Films    *int `json:"films,omitempty"` // collections
}

// unplayedOf is a series' or a season's unplayed count, or nil where no
// user's parts were read.
func (p personal) unplayedOf(id int64) *int {
	if p.unplayed == nil {
		return nil
	}
	n := p.unplayed[id]
	return &n
}

// cardJSON is a card, with the parts of p that belong to the signed-in
// user: a film's or an episode's state, a series' or a season's unplayed
// count, when a film or a series went on My list. A zero p leaves them
// out.
func cardJSON(c db.Card, p personal) cardBody {
	b := cardBody{ID: c.ID, Type: c.Type, LibraryID: c.LibraryID, Title: c.Title, SortTitle: c.SortTitle, Available: c.Available,
		Images: c.Images, Play: c.Play, AddedAt: c.AddedAt, Seq: c.Seq}
	if c.RootID != 0 {
		b.RootID = &c.RootID
	}
	if c.Year != 0 {
		b.Year = &c.Year
	}
	b.Overview, b.Date, b.ContentRating, b.Genres = c.Overview, c.Date, c.ContentRating, c.Genres
	if c.RuntimeMS != 0 {
		b.RuntimeMS = &c.RuntimeMS
	}
	if c.Rating != 0 {
		b.Rating = &c.Rating
	}
	if p.states != nil && (c.Type == "movie" || c.Type == "episode" || c.Type == "video") {
		b.State = p.state(c.ID)
	}
	if at, ok := p.listed[c.ID]; ok && (c.Type == "movie" || c.Type == "series" || c.Type == "video") {
		b.ListedAt = &at
	}
	switch c.Type {
	case "episode":
		b.SeriesID, b.SeriesTitle = &c.SeriesID, c.SeriesTitle
		if c.ParentID != 0 {
			b.SeasonID = &c.ParentID
		}
		b.Season, b.Episode = &c.Season, &episodeNumber{N: c.Episode, None: c.Unnumbered}
		if order, ok := c.EpisodeOrder(); ok {
			b.EpisodeOrder = &order
		}
		if c.EpisodeEnd != 0 {
			b.EpisodeEnd = &c.EpisodeEnd
		}
		if c.Absolute != 0 {
			b.Absolute = &c.Absolute
		}
	case "season":
		b.SeriesID, b.SeriesTitle, b.Season = &c.SeriesID, c.SeriesTitle, &c.Season
		b.Counts = &countsBody{Episodes: &c.Episodes, Unplayed: p.unplayedOf(c.ID)}
	case "series":
		b.Counts = &countsBody{Episodes: &c.Episodes, Unplayed: p.unplayedOf(c.ID), Seasons: &c.Seasons}
	case "collection":
		b.Counts = &countsBody{Films: &c.Episodes}
	case "movie":
		if c.CollectionID != 0 {
			b.CollectionID = &c.CollectionID
		}
	case "video":
		b.Folder = &c.Folder
	}
	return b
}

func encodeCursor(v any) string {
	b, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeCursor(s string, v any) bool {
	b, err := base64.RawURLEncoding.DecodeString(s)
	return err == nil && json.Unmarshal(b, v) == nil
}

type titleCursor struct {
	T string `json:"t"`
	I int64  `json:"i"`
}

type episodeCursor struct {
	Z bool    `json:"z"`
	S int     `json:"s"`
	P float64 `json:"p"`
	A int     `json:"a"`
	T string  `json:"t"`
	I int64   `json:"i"`
}

type seasonCursor struct {
	Z bool  `json:"z"`
	S int   `json:"s"`
	I int64 `json:"i"`
}

type numberCursor struct {
	P float64 `json:"p"`
	A int     `json:"a"`
	T string  `json:"t"`
	I int64   `json:"i"`
}

// itemsParams are the parameters of GET /items (docs/04-api.md,
// section 4.3).
var itemsParams = map[string]bool{"library": true, "type": true, "series": true, "parent": true, "ids": true, "genre": true,
	"list": true, "collection": true, "person": true, "played": true, "sort": true, "order": true, "limit": true,
	"cursor": true, "offset": true, "folder": true}

// handleItems is GET /items: the episodes of a series in season and
// episode order, specials last; the children of an item, the seasons of a
// series or the episodes of a season, in their order; some items by id;
// or a list of films and series, a library's, a genre's or the signed-in
// user's, in one of its sorts.
func (s *Server) handleItems(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	for k := range q {
		if !itemsParams[k] {
			s.fail(w, r, http.StatusBadRequest, "bad_request", "GET /items does not take the parameter "+strconv.Quote(k))
			return
		}
	}
	limit := 100
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			s.fail(w, r, http.StatusBadRequest, "bad_request", "limit is 1 to 1000")
			return
		}
		limit = n
	}
	// parent and series take type, limit and cursor and nothing else
	// (docs/04-api.md, section 4.3), and one of them, with an id.
	if q.Has("parent") || q.Has("series") {
		for _, k := range slices.Sorted(maps.Keys(q)) {
			switch k {
			case "parent", "series", "type", "limit", "cursor":
			default:
				s.fail(w, r, http.StatusBadRequest, "bad_request", k+" does not go with parent or series")
				return
			}
		}
		if q.Has("parent") && q.Has("series") {
			s.fail(w, r, http.StatusBadRequest, "bad_request", "parent does not go with series")
			return
		}
		for _, k := range []string{"parent", "series"} {
			if q.Has(k) && q.Get(k) == "" {
				s.fail(w, r, http.StatusBadRequest, "bad_request", k+" is an item's id")
				return
			}
		}
	}
	if !s.etag(w, r, "") {
		return
	}
	switch {
	case q.Has("ids"):
		s.itemsByID(w, r)
		return
	case !q.Has("parent") && !q.Has("series"):
		s.list(w, r, limit)
		return
	}
	first := q.Get("cursor") == ""

	acc := callerOf(r.Context()).access
	var cards []db.Card
	var total int
	var next func(db.Card) string
	var err error
	if v := q.Get("parent"); v != "" {
		id, perr := strconv.ParseInt(v, 10, 64)
		parent, gerr := s.db.Item(r.Context(), id, acc)
		switch {
		case perr != nil || errors.Is(gerr, db.ErrNotFound) || (gerr == nil && parent.Type != "series" && parent.Type != "season"):
			s.fail(w, r, http.StatusNotFound, "not_found", "no such series or season")
			return
		case gerr != nil:
			s.internal(w, r, gerr)
			return
		}
		child := map[string]string{"series": "season", "season": "episode"}[parent.Type]
		// A season opened: its episodes' thumbs come first among the
		// images still to fetch (docs/06-library-and-metadata.md, section 8).
		if h, ok := s.images.(interface{ Hurry(context.Context, int64) }); ok && first && child == "episode" {
			h.Hurry(r.Context(), id)
		}
		if t := q.Get("type"); t != "" && t != child {
			s.fail(w, r, http.StatusBadRequest, "bad_request", "the children of a "+parent.Type+" are of type "+strconv.Quote(child))
			return
		}
		if first {
			total, err = s.db.CountChildren(r.Context(), id, child, acc)
		}
		if child == "season" {
			var c seasonCursor
			if !first && !decodeCursor(q.Get("cursor"), &c) {
				s.fail(w, r, http.StatusBadRequest, "bad_request", "the cursor is not one this server gave")
				return
			}
			if first {
				c = seasonCursor{S: math.MinInt32}
			}
			if err == nil {
				cards, err = s.db.SeasonsOf(r.Context(), id, db.SeasonKey{Specials: c.Z, Season: c.S, ID: c.I}, limit+1, acc)
			}
			next = func(c db.Card) string { return encodeCursor(seasonCursor{Z: c.Season == 0, S: c.Season, I: c.ID}) }
		} else {
			var c numberCursor
			if !first && !decodeCursor(q.Get("cursor"), &c) {
				s.fail(w, r, http.StatusBadRequest, "bad_request", "the cursor is not one this server gave")
				return
			}
			if first {
				c = numberCursor{P: math.Inf(-1)}
			}
			if err == nil {
				cards, err = s.db.EpisodesOfSeason(r.Context(), id, db.NumberKey{Place: c.P, Absolute: c.A, Sort: c.T, ID: c.I}, limit+1, acc)
			}
			next = func(c db.Card) string {
				return encodeCursor(numberCursor{P: c.Place, A: c.Absolute, T: c.SortTitle, I: c.ID})
			}
		}
	} else if v := q.Get("series"); v != "" {
		id, perr := strconv.ParseInt(v, 10, 64)
		series, gerr := s.db.Item(r.Context(), id, acc)
		switch {
		case perr != nil || errors.Is(gerr, db.ErrNotFound) || (gerr == nil && series.Type != "series"):
			s.fail(w, r, http.StatusNotFound, "not_found", "no such series")
			return
		case gerr != nil:
			s.internal(w, r, gerr)
			return
		}
		if t := q.Get("type"); t != "" && t != "episode" {
			s.fail(w, r, http.StatusBadRequest, "bad_request", `with series, type is "episode"`)
			return
		}
		var c episodeCursor
		if !first && !decodeCursor(q.Get("cursor"), &c) {
			s.fail(w, r, http.StatusBadRequest, "bad_request", "the cursor is not one this server gave")
			return
		}
		if first {
			c = episodeCursor{S: math.MinInt32, P: math.Inf(-1)}
			total, err = s.db.CountEpisodes(r.Context(), id, acc)
		}
		if err == nil {
			cards, err = s.db.EpisodesOfSeries(r.Context(), id, db.EpisodeKey{Specials: c.Z, Season: c.S, Place: c.P, Absolute: c.A, Sort: c.T, ID: c.I}, limit+1, acc)
		}
		next = func(c db.Card) string {
			return encodeCursor(episodeCursor{Z: c.Season == 0, S: c.Season, P: c.Place, A: c.Absolute, T: c.SortTitle, I: c.ID})
		}
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.page(w, r, cards, limit, next, first, total)
}

// page answers a page of cards: at most limit of them, the next cursor
// when there are more, and the total on a first page.
func (s *Server) page(w http.ResponseWriter, r *http.Request, cards []db.Card, limit int, next func(db.Card) string, withTotal bool, total int, more ...func(*cardBody)) {
	body := struct {
		Items []cardBody `json:"items"`
		Next  *string    `json:"next"`
		Total *int       `json:"total,omitempty"`
	}{Items: []cardBody{}}
	if len(cards) > limit {
		n := next(cards[limit-1])
		body.Next = &n
		cards = cards[:limit]
	}
	mine, err := s.personalOf(r.Context(), cards)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	for _, c := range cards {
		cb := cardJSON(c, mine)
		for _, f := range more {
			f(&cb)
		}
		body.Items = append(body.Items, cb)
	}
	if withTotal {
		body.Total = &total
	}
	writeJSON(w, http.StatusOK, body)
}

type videoBody struct {
	Idx      int     `json:"idx"`
	Codec    string  `json:"codec"`
	Profile  *string `json:"profile"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	BitDepth int     `json:"bit_depth"`
	PixFmt   string  `json:"pix_fmt"`
	FPS      float64 `json:"fps"`
	HDR      *string `json:"hdr"`
	hdrBody
	// MP4Codecs is the stream's name as a browser asks about it, null when
	// a page cannot be given the stream as it is (section 2.2).
	MP4Codecs *string `json:"mp4_codecs"`
}

// hdrBody is what hdr sums up in one word (docs/04-api.md, section 2.2).
type hdrBody struct {
	Transfer  *string `json:"transfer"`
	DVProfile *int    `json:"dv_profile"`
	DVCompat  *int    `json:"dv_compat"` // 0 is none, and null no Dolby Vision
	HDR10Plus bool    `json:"hdr10plus"`
}

func hdrJSON(s model.Stream) hdrBody {
	b := hdrBody{Transfer: strOrNil(s.Transfer), HDR10Plus: s.HDR10Plus}
	if dv := s.DolbyVision; dv != nil {
		b.DVProfile, b.DVCompat = &dv.Profile, &dv.Compat
	}
	return b
}

// audioBody and subtitleBody are a file's tracks: its own streams, by
// idx, and the files beside it, by external_id, with idx null. Such a file
// is not probed: its codec is what its extension says, or null, and its
// channels are not known. Comment, original and dub are the flags that a
// file's own track carries (docs/04-api.md, section 2.2): false is not
// flagged, which says nothing of the opposite, and a file beside the video
// has none.
type audioBody struct {
	Idx        *int    `json:"idx"`
	Codec      *string `json:"codec"`
	Channels   *int    `json:"channels"`
	Layout     *string `json:"layout"`
	Lang       *string `json:"lang"`
	Title      *string `json:"title"`
	Default    bool    `json:"default"`
	Forced     bool    `json:"forced"`
	Comment    bool    `json:"comment"`
	Original   bool    `json:"original"`
	Dub        bool    `json:"dub"`
	ExternalID *int64  `json:"external_id"`
	// InTranscode is whether a transcode's stream carries the track: not a
	// file beside the video, nor one whose codec cannot be written to it
	// (docs/04-api.md, section 2.2).
	InTranscode bool `json:"in_transcode"`
	// MP4Codecs is as videoBody's: null for a file beside the video.
	MP4Codecs *string `json:"mp4_codecs"`
}

type subtitleBody struct {
	Idx             *int    `json:"idx"`
	Codec           *string `json:"codec"`
	Lang            *string `json:"lang"`
	Title           *string `json:"title"`
	Default         bool    `json:"default"`
	Forced          bool    `json:"forced"`
	HearingImpaired bool    `json:"hearing_impaired"`
	Comment         bool    `json:"comment"`
	Original        bool    `json:"original"`
	Dub             bool    `json:"dub"`
	ExternalID      *int64  `json:"external_id"`
	// InTranscode is whether a transcode's stream carries the track: not a
	// file beside the video, nor one whose codec Matroska cannot hold
	// (docs/04-api.md, section 2.2).
	InTranscode bool `json:"in_transcode"`
}

type chapterBody struct {
	StartMS int64   `json:"start_ms"`
	Title   *string `json:"title"`
}

type attachmentBody struct {
	Idx      int     `json:"idx"`
	Filename *string `json:"filename"`
	MIME     *string `json:"mime"`
	Size     int64   `json:"size"`
}

type fileBody struct {
	ID               int64            `json:"id"`
	Label            *string          `json:"label"`
	Part             int              `json:"part"`
	Available        bool             `json:"available"`
	Container        string           `json:"container"`
	Size             int64            `json:"size"`
	Fingerprint      *string          `json:"fingerprint"`
	DurationMS       *int64           `json:"duration_ms"`
	BitRate          *int64           `json:"bit_rate"`
	AttachmentsBytes int64            `json:"attachments_bytes"`
	Video            *videoBody       `json:"video"`
	Audio            []audioBody      `json:"audio"`
	Subtitles        []subtitleBody   `json:"subtitles"`
	Chapters         []chapterBody    `json:"chapters"`
	Attachments      []attachmentBody `json:"attachments"`
}

func strOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func int64OrNil(n int64) *int64 {
	if n == 0 {
		return nil
	}
	return &n
}

func fileJSON(f db.FileDetail) fileBody {
	b := fileBody{ID: f.ID, Label: strOrNil(f.Label), Part: f.Part, Available: f.Available, Container: f.Container,
		Size: f.Size, Fingerprint: strOrNil(f.Fingerprint), DurationMS: int64OrNil(f.DurationMS), BitRate: int64OrNil(f.BitRate), AttachmentsBytes: f.AttachmentsBytes,
		Audio: []audioBody{}, Subtitles: []subtitleBody{}, Chapters: []chapterBody{}, Attachments: []attachmentBody{}}
	for _, s := range f.Streams {
		switch s.Kind {
		case "video":
			if b.Video != nil {
				continue // the first video stream is the one shown
			}
			v := videoBody{Idx: s.Index, Codec: s.Codec, Profile: strOrNil(s.Profile), Width: s.Width, Height: s.Height,
				BitDepth: s.BitDepth, PixFmt: s.PixFmt, HDR: strOrNil(s.HDR), hdrBody: hdrJSON(s), MP4Codecs: strOrNil(play.MP4Codecs(s))}
			if s.FPSDen > 0 {
				v.FPS = math.Round(float64(s.FPSNum)/float64(s.FPSDen)*1000) / 1000
			}
			b.Video = &v
		case "audio":
			b.Audio = append(b.Audio, audioBody{Idx: &s.Index, Codec: &s.Codec, Channels: &s.Channels, Layout: strOrNil(s.ChannelLayout),
				Lang: strOrNil(s.Lang), Title: strOrNil(s.Title), Default: s.Default, Forced: s.Forced,
				Comment: s.Comment, Original: s.Original, Dub: s.Dub, InTranscode: play.AudioInTranscode(s.Codec, f.Container),
				MP4Codecs: strOrNil(play.MP4Codecs(s))})
		case "subtitle":
			b.Subtitles = append(b.Subtitles, subtitleBody{Idx: &s.Index, Codec: &s.Codec, Lang: strOrNil(s.Lang), Title: strOrNil(s.Title),
				Default: s.Default, Forced: s.Forced, HearingImpaired: s.HearingImpaired,
				Comment: s.Comment, Original: s.Original, Dub: s.Dub, InTranscode: play.InTranscode(s.Codec)})
		case "attachment":
			b.Attachments = append(b.Attachments, attachmentBody{Idx: s.Index, Filename: strOrNil(s.Filename), MIME: strOrNil(s.MIME), Size: s.Size})
		}
	}
	for _, c := range f.Chapters {
		b.Chapters = append(b.Chapters, chapterBody{StartMS: c.StartMS, Title: strOrNil(c.Title)})
	}
	for _, t := range f.Tracks {
		id := t.ID
		if t.Kind == "audio" {
			b.Audio = append(b.Audio, audioBody{Codec: strOrNil(t.Codec), Lang: strOrNil(t.Lang), Title: strOrNil(t.Title),
				Default: t.Default, Forced: t.Forced, ExternalID: &id})
		} else {
			b.Subtitles = append(b.Subtitles, subtitleBody{Codec: strOrNil(t.Codec), Lang: strOrNil(t.Lang), Title: strOrNil(t.Title),
				Default: t.Default, Forced: t.Forced, HearingImpaired: t.HearingImpaired, ExternalID: &id})
		}
	}
	return b
}

// handleItem is GET /items/{id}: the detail of docs/04-api.md, sections
// 2.2 and 4.4. A film or an episode has its files, versions and parts with
// their streams and chapters, which is what a player needs; an episode its
// neighbours; a series its numbering and its seasons.
func (s *Server) handleItem(w http.ResponseWriter, r *http.Request) {
	if !s.etag(w, r, "") {
		return
	}
	caller := callerOf(r.Context())
	acc := caller.access
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	c, gerr := s.db.Item(r.Context(), id, acc)
	switch {
	case err != nil || errors.Is(gerr, db.ErrNotFound):
		s.fail(w, r, http.StatusNotFound, "not_found", "no such item")
		return
	case gerr != nil:
		s.internal(w, r, gerr)
		return
	}
	if c.Type == "collection" {
		s.collectionDetail(w, r, c)
		return
	}
	m, err := s.db.MatchOf(r.Context(), id, acc)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	user := caller.user.ID
	var seasons []db.Card
	if c.Type == "series" {
		if seasons, err = s.db.SeasonsOf(r.Context(), id, db.SeasonKey{Season: math.MinInt32}, 1000, acc); err != nil {
			s.internal(w, r, err)
			return
		}
	}
	mine, err := s.personalOf(r.Context(), append([]db.Card{c}, seasons...))
	if err != nil {
		s.internal(w, r, err)
		return
	}
	var original *string
	if c.OriginalTitle != "" {
		original = &c.OriginalTitle
	}
	body := detailBody{cardBody: cardJSON(c, mine), OriginalTitle: original, ExternalIDs: m.ExternalIDs,
		Match: matchBody{State: m.State}}
	if m.Confidence != 0 {
		body.Match.Confidence = &m.Confidence
	}
	if c.Type == "movie" || c.Type == "episode" || c.Type == "series" || c.Type == "video" {
		at := db.PrefsAt{Season: c.ParentID, Series: c.SeriesID, Library: c.LibraryID}
		if c.Type == "series" {
			at.Series = c.ID
		}
		levels, err := s.db.PrefLevels(r.Context(), user, at, acc)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		pb := prefsJSON(levels[0].Prefs)
		body.Prefs = &pb
		rest := []levelPrefsBody{}
		for _, l := range levels[1:] {
			rest = append(rest, levelPrefsBody{Level: l.Level, prefsBody: prefsJSON(l.Prefs)})
		}
		body.PrefsFallback = &rest
	}
	if c.CollectionID != 0 {
		coll, err := s.db.Item(r.Context(), c.CollectionID, acc)
		if err != nil && !errors.Is(err, db.ErrNotFound) {
			s.internal(w, r, err)
			return
		}
		if err == nil {
			body.Collection = &collectionRef{ID: coll.ID, Title: coll.Title}
		}
	}
	if c.Type == "movie" || c.Type == "series" {
		credits, err := s.db.Credits(r.Context(), id, acc)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		body.Credits = creditsJSON(credits, c.Type == "series")
	}
	switch c.Type {
	case "movie", "episode", "video":
		files, err := s.db.ItemFiles(r.Context(), id, acc)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		list := []fileBody{}
		for _, f := range files {
			list = append(list, fileJSON(f))
		}
		body.Files = &list
		if c.Type == "episode" {
			prev, next, err := s.db.Neighbours(r.Context(), c, acc)
			if err != nil {
				s.internal(w, r, err)
				return
			}
			if prev.ID != 0 {
				body.Prev = &neighbourBody{ID: prev.ID}
			}
			if next.ID != 0 {
				body.Next = &neighbourBody{ID: next.ID, Title: next.Title, Season: &next.Season,
					Episode: &episodeNumber{N: next.Episode, None: next.Unnumbered}}
			}
		}
	case "series":
		body.Numbering = m.Numbering
		list := []seasonBody{}
		for _, se := range seasons {
			list = append(list, seasonBody{ID: se.ID, Season: se.Season, Title: se.Title,
				Counts: countsBody{Episodes: &se.Episodes, Unplayed: mine.unplayedOf(se.ID)}})
		}
		body.Seasons = &list
		at, ok, err := s.db.ResumeOf(r.Context(), user, id, acc)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		if ok {
			body.Resume = &resumeBody{ID: at.ID, Season: at.Season, Episode: episodeNumber{N: at.Episode, None: at.Unnumbered},
				PositionMS: at.PositionMS}
		}
	}
	writeJSON(w, http.StatusOK, body)
}

// detailBody is an item's detail (docs/04-api.md, section 2.2): the card,
// with the original title; for a film, an episode or a series the
// track choice to start with, and those of the levels behind it; for a film or an episode its files; for an
// episode its neighbours; for a series its numbering, its seasons and
// where its Play button starts.
type detailBody struct {
	cardBody
	OriginalTitle *string           `json:"original_title"`
	ExternalIDs   map[string]string `json:"external_ids"`
	Match         matchBody         `json:"match"`
	Prefs         *prefsBody        `json:"prefs,omitempty"`
	PrefsFallback *[]levelPrefsBody `json:"prefs_fallback,omitempty"`
	Numbering     string            `json:"numbering,omitempty"`
	Seasons       *[]seasonBody     `json:"seasons,omitempty"`
	Resume        *resumeBody       `json:"resume,omitempty"`
	Files         *[]fileBody       `json:"files,omitempty"`
	Prev          *neighbourBody    `json:"prev,omitempty"`
	Next          *neighbourBody    `json:"next,omitempty"`
	Collection    *collectionRef    `json:"collection,omitempty"`
	Credits       *creditsBody      `json:"credits,omitempty"`
}

// creditsBody is a film's or a series' cast and crew (docs/04-api.md,
// section 2.4).
type creditsBody struct {
	Cast []castBody `json:"cast"`
	Crew []crewBody `json:"crew"`
}

type castBody struct {
	PersonID int64         `json:"person_id"`
	Name     string        `json:"name"`
	Role     string        `json:"role"`
	Episodes *int          `json:"episodes"`
	Image    *db.CardImage `json:"image,omitempty"`
}

type crewBody struct {
	PersonID   int64         `json:"person_id"`
	Name       string        `json:"name"`
	Role       string        `json:"role"`
	Department string        `json:"department"`
	Image      *db.CardImage `json:"image,omitempty"`
}

// creditsJSON shapes an item's credits; a series' cast carry how many
// episodes they are in.
func creditsJSON(list []db.Credit, series bool) *creditsBody {
	b := &creditsBody{Cast: []castBody{}, Crew: []crewBody{}}
	for _, c := range list {
		if c.Kind == "cast" {
			cb := castBody{PersonID: c.PersonID, Name: c.Name, Role: c.Role, Image: db.PhotoImage(c.PhotoKey, c.PhotoColor)}
			if series && c.Episodes > 0 {
				cb.Episodes = &c.Episodes
			}
			b.Cast = append(b.Cast, cb)
			continue
		}
		b.Crew = append(b.Crew, crewBody{PersonID: c.PersonID, Name: c.Name, Role: c.Role, Department: c.Department,
			Image: db.PhotoImage(c.PhotoKey, c.PhotoColor)})
	}
	return b
}

// collectionRef is a film's collection, on its detail.
type collectionRef struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

// collectionBody is a collection's detail (docs/04-api.md, section 2.3):
// the card, its films in release order, and what its main button starts.
type collectionBody struct {
	cardBody
	Items  []cardBody        `json:"items"`
	Resume *collectionResume `json:"resume"`
}

type collectionResume struct {
	ID         int64 `json:"id"`
	PositionMS int64 `json:"position_ms"`
}

// collectionDetail answers a collection's detail: its films are those of
// its library that point at it, by release date, then title; resume is
// the first of them that is not played.
func (s *Server) collectionDetail(w http.ResponseWriter, r *http.Request, c db.Card) {
	caller := callerOf(r.Context())
	lq := db.ListQuery{UserID: caller.user.ID, Collection: c.ID, Types: []string{"movie"}, Played: -1, Sort: "date"}
	films, _, err := s.db.ListItems(r.Context(), lq, nil, 0, 1000, caller.access)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	mine, err := s.personalOf(r.Context(), append([]db.Card{c}, films...))
	if err != nil {
		s.internal(w, r, err)
		return
	}
	body := collectionBody{cardBody: cardJSON(c, mine), Items: []cardBody{}}
	for _, f := range films {
		fb := cardJSON(f, mine)
		body.Items = append(body.Items, fb)
		if body.Resume == nil && fb.State != nil && !fb.State.Played {
			body.Resume = &collectionResume{ID: f.ID, PositionMS: fb.State.PositionMS}
		}
	}
	writeJSON(w, http.StatusOK, body)
}

type matchBody struct {
	State      string   `json:"state"`
	Confidence *float64 `json:"confidence"`
}

type seasonBody struct {
	ID     int64      `json:"id"`
	Season int        `json:"season"`
	Title  string     `json:"title"`
	Counts countsBody `json:"counts"`
}

type resumeBody struct {
	ID         int64         `json:"id"`
	Season     int           `json:"season"`
	Episode    episodeNumber `json:"episode"`
	PositionMS int64         `json:"position_ms"`
}

type neighbourBody struct {
	ID      int64          `json:"id"`
	Title   string         `json:"title,omitempty"`
	Season  *int           `json:"season,omitempty"`
	Episode *episodeNumber `json:"episode,omitempty"`
}

// episodeNumber is an episode's number as JSON: the number, or null for an
// episode without a number (D51).
type episodeNumber struct {
	N    int
	None bool
}

func (e episodeNumber) MarshalJSON() ([]byte, error) {
	if e.None {
		return []byte("null"), nil
	}
	return strconv.AppendInt(nil, int64(e.N), 10), nil
}

func (e *episodeNumber) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*e = episodeNumber{None: true}
		return nil
	}
	n, err := strconv.Atoi(string(b))
	*e = episodeNumber{N: n}
	return err
}
