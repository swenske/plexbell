// Package watch detects new items on Plex servers and turns them into announcements.
package watch

import (
	"context"
	"log/slog"
	"sort"
	"time"

	"gitlab.sw-servers.net/swenske/plexbell/internal/model"
	"gitlab.sw-servers.net/swenske/plexbell/internal/plex"
)

// API is the part of the Plex client plexbell uses (faked in tests).
type API interface {
	Identity(ctx context.Context) (plex.Identity, error)
	Sections(ctx context.Context) ([]plex.Section, error)
	Added(ctx context.Context, sectionKey string, typ int, since time.Time) ([]plex.Metadata, error)
	Latest(ctx context.Context, sectionKey string, typ, n int) ([]plex.Metadata, error)
	Metadata(ctx context.Context, ratingKey string) (*plex.Metadata, error)
	Children(ctx context.Context, ratingKey string) ([]plex.Metadata, error)
	Leaves(ctx context.Context, ratingKey string) ([]plex.Metadata, error)
	Photo(ctx context.Context, path string, width, height int) ([]byte, string, error)
	Events(ctx context.Context, onConnect func(), fn func(plex.Event)) error
}

// newShowSlack: a show whose own addedAt is this close to its first new episode was created by
// this scan, so the announcement is "new show" rather than "new season".
const newShowSlack = 10 * time.Minute

// TypesFor returns the item types listed for a library type (nil: library not watched).
func TypesFor(sectionType string) []int {
	switch sectionType {
	case "movie":
		return []int{plex.TypeMovie}
	case "show":
		return []int{plex.TypeEpisode}
	case "artist":
		return []int{plex.TypeAlbum}
	}
	return nil
}

// ToItem converts API metadata.
func ToItem(srv model.Server, library string, m plex.Metadata) model.Item {
	it := model.Item{
		Server:    srv,
		Library:   library,
		RatingKey: string(m.RatingKey),
		Type:      m.Type,
		Title:     m.Title,
		Year:      m.Year,
		Summary:   m.Summary,
		Thumb:     m.Thumb,
		Genres:    m.Genres(),
		Duration:  time.Duration(m.Duration) * time.Millisecond,
		Rating:    m.AudienceRating,
		Content:   m.ContentRating,
		Studio:    m.Studio,
		Quality:   quality(m.Media),
		GUID:      m.GUID,
		GUIDs:     m.GUIDList(),
		Slug:      m.Slug,
		AddedAt:   time.Unix(m.AddedAt, 0),
	}
	if it.Rating == 0 {
		it.Rating = m.Rating
	}
	if it.Library == "" {
		it.Library = m.LibraryTitle
	}
	switch m.Type {
	case "episode":
		it.Show = m.GrandparentTitle
		it.ShowKey = string(m.GrandparentRatingKey)
		it.ShowThumb = m.GrandparentThumb
		it.ShowSlug = m.GrandparentSlug
		it.Season = m.ParentIndex
		it.SeasonKey = string(m.ParentRatingKey)
		it.SeasonThumb = m.ParentThumb
		it.Episode = m.Index
	case "album":
		it.Artist = m.ParentTitle
		it.Tracks = m.LeafCount
	}
	return it
}

// ToShow converts the metadata of a show.
func ToShow(m *plex.Metadata) *model.Show {
	if m == nil {
		return nil
	}
	s := &model.Show{
		RatingKey: string(m.RatingKey),
		Title:     m.Title,
		Year:      m.Year,
		Summary:   m.Summary,
		Thumb:     m.Thumb,
		Genres:    m.Genres(),
		Content:   m.ContentRating,
		Studio:    m.Studio,
		Rating:    m.AudienceRating,
		GUIDs:     m.GUIDList(),
		Slug:      m.Slug,
	}
	if m.AddedAt > 0 {
		s.AddedAt = time.Unix(m.AddedAt, 0)
	}
	return s
}

func quality(media []plex.Media) string {
	if len(media) == 0 {
		return ""
	}
	switch r := media[0].VideoResolution; r {
	case "":
		return ""
	case "4k":
		return "4K"
	case "sd":
		return "SD"
	default:
		if r[0] >= '0' && r[0] <= '9' {
			return r + "p"
		}
		return r
	}
}

// Complete reports whether Plex has finished identifying an item: poster present and matched by
// an agent (items of libraries without agent count as matched).
func Complete(it model.Item) bool {
	if it.Thumb == "" || it.Unmatched() {
		return false
	}
	if it.Type == "episode" && it.ShowThumb == "" {
		return false
	}
	return true
}

// SortEpisodes orders episodes by season then episode number.
func SortEpisodes(items []model.Item) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Season != items[j].Season {
			return items[i].Season < items[j].Season
		}
		return items[i].Episode < items[j].Episode
	})
}

// Enricher fetches what the listing lacks: the show of episodes, the tracks of albums.
type Enricher struct {
	API API
	Log *slog.Logger
}

// Show fetches the show of a rating key (nil when it cannot).
func (e Enricher) Show(ctx context.Context, showKey string) *model.Show {
	if showKey == "" {
		return nil
	}
	m, err := e.API.Metadata(ctx, showKey)
	if err != nil {
		e.Log.Warn("show metadata unavailable", "show", showKey, "err", err)
		return nil
	}
	return ToShow(m)
}

// Album counts the tracks and total duration of an album when the listing did not give them.
func (e Enricher) Album(ctx context.Context, it *model.Item) {
	if it.Tracks > 0 && it.Duration > 0 {
		return
	}
	tracks, err := e.API.Children(ctx, it.RatingKey)
	if err != nil {
		e.Log.Warn("album tracks unavailable", "album", it.RatingKey, "err", err)
		return
	}
	var total time.Duration
	for _, t := range tracks {
		total += time.Duration(t.Duration) * time.Millisecond
	}
	it.Tracks = len(tracks)
	if it.Duration == 0 {
		it.Duration = total
	}
}

// Build turns one group of new items (a movie, an album, or episodes of one show) into
// announcements: a new show, or one per season (an episode, or a season batch).
func (e Enricher) Build(ctx context.Context, items []model.Item) []model.Announcement {
	if len(items) == 0 {
		return nil
	}
	first := items[0]
	base := model.Announcement{Server: first.Server, Library: first.Library}
	switch first.Type {
	case "movie":
		base.Kind, base.Items = model.KindMovie, items[:1]
		return []model.Announcement{base}
	case "album":
		it := first
		e.Album(ctx, &it)
		base.Kind, base.Items = model.KindAlbum, []model.Item{it}
		return []model.Announcement{base}
	case "episode":
	default:
		return nil
	}

	eps := append([]model.Item(nil), items...)
	SortEpisodes(eps)
	show := e.Show(ctx, first.ShowKey)
	base.Show = show
	oldest := eps[0].AddedAt
	for _, it := range eps {
		if it.AddedAt.Before(oldest) {
			oldest = it.AddedAt
		}
	}
	if show != nil && !show.AddedAt.IsZero() && !show.AddedAt.Before(oldest.Add(-newShowSlack)) {
		base.Kind, base.Items = model.KindShow, eps
		return []model.Announcement{base}
	}
	var out []model.Announcement
	for start := 0; start < len(eps); {
		end := start
		for end < len(eps) && eps[end].Season == eps[start].Season {
			end++
		}
		a := base
		a.Items = eps[start:end]
		a.Kind = model.KindSeason
		if len(a.Items) == 1 {
			a.Kind = model.KindEpisode
		}
		out = append(out, a)
		start = end
	}
	return out
}
