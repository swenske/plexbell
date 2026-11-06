// Package model holds the media items plexbell detects and the announcements it sends.
package model

import (
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Kind is what an announcement is about.
type Kind string

const (
	KindMovie   Kind = "movie"   // one movie
	KindEpisode Kind = "episode" // one episode of an existing show
	KindSeason  Kind = "season"  // several episodes of the same season of an existing show
	KindShow    Kind = "show"    // a show that did not exist before, with its episodes
	KindAlbum   Kind = "album"   // one music album
	KindDigest  Kind = "digest"  // a summary of many announcements
)

// Category groups kinds for the notifier filters: movie, show or music.
func (k Kind) Category() string {
	switch k {
	case KindMovie:
		return "movie"
	case KindEpisode, KindSeason, KindShow:
		return "show"
	case KindAlbum:
		return "music"
	}
	return string(k)
}

// Server identifies the Plex server an item comes from.
type Server struct {
	Name      string // name given in the configuration
	MachineID string // machineIdentifier of the server
	WebURL    string // Plex web app base used for links
}

// Item is a movie, an episode or an album found in a library.
type Item struct {
	Server    Server
	Library   string
	RatingKey string
	Type      string // movie, episode, album
	Title     string
	Year      int
	Summary   string
	Thumb     string // Plex path of the poster
	Genres    []string
	Duration  time.Duration
	Rating    float64
	Content   string // content rating (PG-13...)
	Studio    string
	Quality   string // 4K, 1080p...
	GUID      string
	GUIDs     []string // imdb://, tmdb://, tvdb://...
	Slug      string   // watch.plex.tv name (movies matched by the Plex agent)
	AddedAt   time.Time

	// episodes
	Show        string
	ShowKey     string
	ShowThumb   string
	ShowSlug    string
	Season      int
	SeasonKey   string
	SeasonThumb string
	Episode     int

	// albums
	Artist string
	Tracks int
}

// PersonalMedia reports whether the item comes from a library without agent (home videos, YouTube
// downloads): its own thumbnail is the real picture of the video, not a frame Plex picked.
func (i Item) PersonalMedia() bool {
	return strings.HasPrefix(i.GUID, "tv.plex.agents.none://") || strings.HasPrefix(i.GUID, "com.plexapp.agents.none://")
}

// Unmatched reports whether Plex has not identified the item yet (no agent match).
func (i Item) Unmatched() bool {
	return i.GUID == "" || strings.HasPrefix(i.GUID, "local://")
}

// DedupeKey identifies the same media on several servers: the Plex or external GUID when there is
// one, else the type and normalized titles (items of a library without agent have per-server GUIDs).
func (i Item) DedupeKey() string {
	if strings.HasPrefix(i.GUID, "plex://") {
		return i.GUID
	}
	for _, g := range i.GUIDs {
		if strings.Contains(g, "://") {
			return i.Type + "|" + g
		}
	}
	parts := []string{i.Type, norm(i.Title), strconv.Itoa(i.Year)}
	switch i.Type {
	case "episode":
		parts = []string{i.Type, norm(i.Show), strconv.Itoa(i.Season), strconv.Itoa(i.Episode), norm(i.Title)}
	case "album":
		parts = []string{i.Type, norm(i.Artist), norm(i.Title)}
	}
	return strings.Join(parts, "|")
}

func norm(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Show is the show-level metadata used for episode announcements.
type Show struct {
	RatingKey string
	Title     string
	Year      int
	Summary   string
	Thumb     string
	Genres    []string
	Content   string
	Studio    string
	Rating    float64
	GUIDs     []string
	Slug      string
	AddedAt   time.Time
}

// Announcement is one notification-worthy event.
type Announcement struct {
	Kind    Kind
	Server  Server
	Library string
	Items   []Item // the movie, album or episodes (sorted by season and episode)
	Show    *Show  // for episodes, seasons and new shows
	Digest  []Announcement
}

// Primary is the first item of the announcement.
func (a Announcement) Primary() Item {
	if len(a.Items) == 0 {
		return Item{}
	}
	return a.Items[0]
}

// LinkKey is the rating key the notification links to.
func (a Announcement) LinkKey() string {
	p := a.Primary()
	switch a.Kind {
	case KindSeason:
		if p.SeasonKey != "" {
			return p.SeasonKey
		}
		return p.ShowKey
	case KindShow:
		return p.ShowKey
	}
	return p.RatingKey
}

// Episode image choices of Poster.
const (
	EpisodeImageAuto    = "auto"    // the episode's own thumbnail in libraries without agent, else the show's poster
	EpisodeImageShow    = "show"    // always the show's (or season's) poster
	EpisodeImageEpisode = "episode" // always the episode's thumbnail
)

// Poster is the Plex path of the image attached to the notification; episodeImage chooses between the
// episode's thumbnail and the show's poster for episodes and seasons (EpisodeImage*, empty = auto).
func (a Announcement) Poster(episodeImage string) string {
	if a.Kind == KindDigest {
		return "" // the poster of one item would misrepresent a summary of many
	}
	p := a.Primary()
	if (a.Kind == KindEpisode || a.Kind == KindSeason) && p.Thumb != "" {
		switch episodeImage {
		case EpisodeImageEpisode:
			return p.Thumb
		case EpisodeImageShow:
		default:
			if p.PersonalMedia() {
				return p.Thumb
			}
		}
	}
	switch a.Kind {
	case KindEpisode, KindShow:
		if p.ShowThumb != "" {
			return p.ShowThumb
		}
		if a.Show != nil && a.Show.Thumb != "" {
			return a.Show.Thumb
		}
	case KindSeason:
		if p.SeasonThumb != "" {
			return p.SeasonThumb
		}
		if p.ShowThumb != "" {
			return p.ShowThumb
		}
		if a.Show != nil && a.Show.Thumb != "" {
			return a.Show.Thumb
		}
	}
	return p.Thumb
}

// Seasons lists the distinct season numbers of the items, in order.
func (a Announcement) Seasons() []int {
	var out []int
	for _, it := range a.Items {
		if len(out) == 0 || out[len(out)-1] != it.Season {
			out = append(out, it.Season)
		}
	}
	return out
}
