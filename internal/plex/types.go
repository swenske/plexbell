package plex

import (
	"bytes"
	"encoding/json"
	"strconv"
)

// Identity describes a server.
type Identity struct {
	Name      string
	MachineID string
	Version   string
}

// Container is the MediaContainer envelope of every JSON answer.
type Container struct {
	Size                int        `json:"size"`
	FriendlyName        string     `json:"friendlyName"`
	MachineIdentifier   string     `json:"machineIdentifier"`
	Version             string     `json:"version"`
	LibrarySectionID    Str        `json:"librarySectionID"`
	LibrarySectionTitle string     `json:"librarySectionTitle"`
	Directory           []Section  `json:"Directory"`
	Metadata            []Metadata `json:"Metadata"`
}

// Section is a library.
type Section struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	Type  string `json:"type"` // movie, show, artist, photo
	Agent string `json:"agent"`
	UUID  string `json:"uuid"`
}

// Tag is a genre, director... entry.
type Tag struct {
	Tag string `json:"tag"`
}

// GUID is an external identifier (imdb://tt..., tmdb://..., tvdb://..., mbid://...).
type GUID struct {
	ID string `json:"id"`
}

// Media is one version of an item.
type Media struct {
	VideoResolution string `json:"videoResolution"`
}

// Metadata is a library item as the JSON API returns it.
type Metadata struct {
	RatingKey             Str             `json:"ratingKey"`
	Key                   string          `json:"key"`
	GUID                  string          `json:"guid"`
	Type                  string          `json:"type"`
	Title                 string          `json:"title"`
	Summary               string          `json:"summary"`
	Year                  int             `json:"year"`
	Thumb                 string          `json:"thumb"`
	Art                   string          `json:"art"`
	Duration              int64           `json:"duration"` // milliseconds
	AddedAt               int64           `json:"addedAt"`
	UpdatedAt             int64           `json:"updatedAt"`
	AudienceRating        float64         `json:"audienceRating"`
	Rating                float64         `json:"rating"`
	ContentRating         string          `json:"contentRating"`
	Studio                string          `json:"studio"`
	Index                 int             `json:"index"`
	ParentIndex           int             `json:"parentIndex"`
	LeafCount             int             `json:"leafCount"`
	ParentRatingKey       Str             `json:"parentRatingKey"`
	ParentTitle           string          `json:"parentTitle"`
	ParentThumb           string          `json:"parentThumb"`
	GrandparentRatingKey  Str             `json:"grandparentRatingKey"`
	GrandparentTitle      string          `json:"grandparentTitle"`
	GrandparentThumb      string          `json:"grandparentThumb"`
	Slug                  string          `json:"slug"`            // watch.plex.tv name of a movie or show
	GrandparentSlug       string          `json:"grandparentSlug"` // of the show of an episode
	LibrarySectionID      Str             `json:"librarySectionID"`
	LibraryTitle          string          `json:"librarySectionTitle"`
	OriginallyAvailableAt string          `json:"originallyAvailableAt"`
	Ratings               json.RawMessage `json:"Rating"` // the detail view's rating list; also keeps it from matching "rating"
	Genre                 []Tag           `json:"Genre"`
	Guids                 []GUID          `json:"Guid"`
	Media                 []Media         `json:"Media"`
}

// GUIDList returns the external identifiers.
func (m Metadata) GUIDList() []string {
	out := make([]string, 0, len(m.Guids))
	for _, g := range m.Guids {
		out = append(out, g.ID)
	}
	return out
}

// Genres returns the genre names.
func (m Metadata) Genres() []string {
	out := make([]string, 0, len(m.Genre))
	for _, g := range m.Genre {
		out = append(out, g.Tag)
	}
	return out
}

// Str decodes a JSON string or number into a string (Plex is not consistent about keys).
type Str string

// UnmarshalJSON accepts "123", 123 and null.
func (s *Str) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*s = ""
		return nil
	}
	if b[0] == '"' {
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*s = Str(v)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*s = Str(n.String())
	return nil
}

// Int returns the value as an integer (0 when it is not a number).
func (s Str) Int() int {
	n, _ := strconv.Atoi(string(s))
	return n
}
