// Package render turns announcements into notification messages with localized templates.
package render

import (
	"bytes"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"text/template"
	"time"
	"unicode/utf8"

	"gitlab.sw-servers.net/swenske/plexbell/internal/model"
	"gitlab.sw-servers.net/swenske/plexbell/internal/notify"
)

// Options are the per-notifier rendering choices.
type Options struct {
	AppLinks   bool // link to watch.plex.tv (opens the Plex app on phones) when Plex knows the item
	Summary    bool
	SummaryMax int
	Buttons    bool
	Priority   int
	Icon       string
	DigestMax  int // lines listed in a digest
}

// View is the data given to the templates.
type View struct {
	Kind         string
	Server       string
	Library      string
	Title        string
	Year         int
	Summary      string
	Genres       []string
	Duration     string
	Rating       string
	Content      string
	Studio       string
	Quality      string
	Show         string
	Season       int
	Episode      int
	EpisodeTitle string
	Episodes     int
	NewEpisodes  string
	EpisodeRange string
	EpisodesText string
	Seasons      int
	Artist       string
	Album        string
	Tracks       int
	TracksText   string
	Count        int
	Counts       string
	Lines        []string
	More         int
	Link         string // what a tap on the notification opens
	AppLink      string // watch.plex.tv page (empty when Plex does not know the item)
	WebLink      string // the item on the server, in the Plex web app
}

// Renderer renders the messages of one notifier.
type Renderer struct {
	lang string
	w    words
	tpl  map[string][2]*template.Template
	def  map[string][2]*template.Template
}

var funcs = template.FuncMap{
	"join": strings.Join,
	"pad":  pad2,
	// dot joins the non-empty values with " · "
	"dot": func(parts ...string) string {
		var keep []string
		for _, p := range parts {
			if p = strings.TrimSpace(p); p != "" {
				keep = append(keep, p)
			}
		}
		return strings.Join(keep, " · ")
	},
}

// New builds a renderer for a language with optional per-kind overrides (title, message).
func New(lang string, overrides map[string][2]string) (*Renderer, error) {
	base, ok := defaults[lang]
	if !ok {
		return nil, fmt.Errorf("language %q is not supported", lang)
	}
	r := &Renderer{lang: lang, w: vocab[lang], tpl: map[string][2]*template.Template{}, def: map[string][2]*template.Template{}}
	for kind, pair := range base {
		var d, t [2]*template.Template
		for i := range 2 {
			var err error
			if d[i], err = template.New(kind).Funcs(funcs).Parse(pair[i]); err != nil {
				return nil, fmt.Errorf("default template %s: %w", kind, err)
			}
			t[i] = d[i]
			if o, ok := overrides[kind]; ok && o[i] != "" {
				if t[i], err = template.New(kind).Funcs(funcs).Parse(o[i]); err != nil {
					return nil, fmt.Errorf("template %s.%s: %w", kind, []string{"title", "message"}[i], err)
				}
			}
		}
		r.def[kind] = d
		r.tpl[kind] = t
	}
	return r, nil
}

func (r *Renderer) exec(kind string, i int, v View) string {
	var b bytes.Buffer
	if err := r.tpl[kind][i].Execute(&b, v); err != nil {
		b.Reset()
		_ = r.def[kind][i].Execute(&b, v)
	}
	return strings.TrimSpace(b.String())
}

// Render builds the message of an announcement (without the image).
func (r *Renderer) Render(a model.Announcement, o Options) notify.Message {
	v := r.View(a, o)
	kind := string(a.Kind)
	m := notify.Message{
		Title:    r.exec(kind, 0, v),
		Body:     r.exec(kind, 1, v),
		Tags:     []string{tag(a.Kind)},
		Priority: o.Priority,
		Click:    v.Link,
		Icon:     o.Icon,
	}
	if o.Buttons {
		m.Actions = r.actions(a, v)
	}
	return m
}

// View computes the template data of an announcement.
func (r *Renderer) View(a model.Announcement, o Options) View {
	p := a.Primary()
	v := View{
		Kind:    string(a.Kind),
		Server:  a.Server.Name,
		Library: a.Library,
		Title:   p.Title,
		Year:    p.Year,
		Genres:  p.Genres,
		Content: p.Content,
		Studio:  p.Studio,
		Quality: p.Quality,
		WebLink: Link(a.Server, a.LinkKey()),
	}
	if o.AppLinks {
		v.AppLink = AppLink(a)
	}
	summary := p.Summary
	switch a.Kind {
	case model.KindMovie:
		v.Duration = r.duration(p.Duration)
		v.Rating = r.rating(p.Rating)
	case model.KindEpisode:
		v.Show = p.Show
		v.Season, v.Episode, v.EpisodeTitle = p.Season, p.Episode, p.Title
		v.Duration = r.duration(p.Duration)
		r.showFields(&v, a)
	case model.KindSeason, model.KindShow:
		v.Show = p.Show
		v.Season = p.Season
		v.Episodes = len(a.Items)
		v.NewEpisodes = r.w.newEpisodes(len(a.Items))
		v.Seasons = len(a.Seasons())
		v.EpisodeRange = episodeRange(a.Items)
		v.EpisodesText = r.episodesText(a)
		r.showFields(&v, a)
		summary = ""
		if a.Show != nil {
			summary = a.Show.Summary
		}
		if a.Kind == model.KindShow && a.Show != nil && a.Show.Year != 0 {
			v.Year = a.Show.Year
		}
	case model.KindAlbum:
		v.Artist, v.Album = p.Artist, p.Title
		v.Tracks = p.Tracks
		if p.Tracks > 0 {
			v.TracksText = r.w.tracks(p.Tracks)
		}
		v.Duration = r.duration(p.Duration)
	case model.KindDigest:
		r.digest(&v, a, o)
		v.WebLink, v.AppLink = Link(a.Server, ""), ""
		summary = ""
	}
	v.Link = v.WebLink
	if v.AppLink != "" {
		v.Link = v.AppLink
	}
	if o.Summary {
		v.Summary = truncate(summary, o.SummaryMax)
	}
	if len(v.Genres) > maxGenres {
		v.Genres = v.Genres[:maxGenres]
	}
	return v
}

const (
	maxGenres  = 3
	maxLineLen = 80
)

func (r *Renderer) showFields(v *View, a model.Announcement) {
	if a.Show == nil {
		return
	}
	if a.Show.Title != "" {
		v.Show = a.Show.Title
	}
	if len(a.Show.Genres) > 0 {
		v.Genres = a.Show.Genres
	}
	if v.Content == "" {
		v.Content = a.Show.Content
	}
	if v.Studio == "" {
		v.Studio = a.Show.Studio
	}
}

func (r *Renderer) episodesText(a model.Announcement) string {
	seasons := a.Seasons()
	if len(seasons) == 1 {
		return fmt.Sprintf(r.w.season, seasons[0]) + " · " + r.w.episodes(len(a.Items))
	}
	return r.w.seasons(len(seasons)) + " · " + r.w.episodes(len(a.Items))
}

func (r *Renderer) digest(v *View, a model.Announcement, o Options) {
	v.Count = len(a.Digest)
	var movies, shows, episodes, albums int
	for _, d := range a.Digest {
		switch d.Kind {
		case model.KindMovie:
			movies++
		case model.KindEpisode, model.KindSeason, model.KindShow:
			shows++
			episodes += len(d.Items)
		case model.KindAlbum:
			albums++
		}
	}
	var counts []string
	if movies > 0 {
		counts = append(counts, r.w.movies(movies))
	}
	if shows > 0 {
		counts = append(counts, r.w.shows(shows)+" ("+r.w.episodes(episodes)+")")
	}
	if albums > 0 {
		counts = append(counts, r.w.albums(albums))
	}
	v.Counts = strings.Join(counts, " · ")
	limit := o.DigestMax
	if limit <= 0 {
		limit = 10
	}
	for i, d := range a.Digest {
		if i == limit {
			v.More = len(a.Digest) - limit
			break
		}
		v.Lines = append(v.Lines, r.line(d))
	}
}

// line is the one-line label of an announcement in a digest.
func (r *Renderer) line(a model.Announcement) string {
	p := a.Primary()
	show := p.Show
	if a.Show != nil && a.Show.Title != "" {
		show = a.Show.Title
	}
	switch a.Kind {
	case model.KindMovie:
		if p.Year != 0 {
			return p.Title + " (" + itoa(p.Year) + ")"
		}
		return p.Title
	case model.KindEpisode:
		line := r.w.episodeLine(show, p.Season, p.Episode)
		if p.Title != "" {
			line += " · " + p.Title
		}
		return truncate(line, maxLineLen)
	case model.KindSeason:
		return r.w.digestShow(show, p.Season, len(a.Items))
	case model.KindShow:
		return r.w.digestNew(show, len(a.Items))
	case model.KindAlbum:
		return p.Artist + " — " + p.Title
	}
	return p.Title
}

// actions are the buttons: Open in Plex, Plex Web when the first one goes to watch.plex.tv, then
// IMDb and TMDB/TVDB while there is room (ntfy shows three).
func (r *Renderer) actions(a model.Announcement, v View) []notify.Action {
	out := []notify.Action{{Label: r.w.openInPlex, URL: v.Link}}
	if v.AppLink != "" {
		out = append(out, notify.Action{Label: "Plex Web", URL: v.WebLink})
	}
	if a.Kind == model.KindDigest || a.Kind == model.KindAlbum {
		return out
	}
	guids := a.Primary().GUIDs
	media := "movie"
	if a.Kind != model.KindMovie {
		media = "tv"
		guids = nil
		if a.Show != nil {
			guids = a.Show.GUIDs
		}
	}
	var imdb, tmdb, tvdb string
	for _, g := range guids {
		scheme, id, ok := strings.Cut(g, "://")
		if !ok || id == "" {
			continue
		}
		switch scheme {
		case "imdb":
			imdb = "https://www.imdb.com/title/" + url.PathEscape(id) + "/"
		case "tmdb":
			tmdb = "https://www.themoviedb.org/" + media + "/" + url.PathEscape(id)
		case "tvdb":
			kind := "movie"
			if media == "tv" {
				kind = "series"
			}
			tvdb = "https://www.thetvdb.com/dereferrer/" + kind + "/" + url.PathEscape(id)
		}
	}
	if imdb != "" {
		out = append(out, notify.Action{Label: "IMDb", URL: imdb})
	}
	switch {
	case tmdb != "":
		out = append(out, notify.Action{Label: "TMDB", URL: tmdb})
	case tvdb != "":
		out = append(out, notify.Action{Label: "TVDB", URL: tvdb})
	}
	if len(out) > maxActions {
		out = out[:maxActions]
	}
	return out
}

const (
	maxActions = 3 // what ntfy displays
	watchURL   = "https://watch.plex.tv/"
)

// AppLink is the watch.plex.tv page of a movie or show known to Plex: phones with the Plex app open
// it in the app (a link to the server item, app.plex.tv, opens a browser). Empty for items Plex does
// not know (libraries without agent, unmatched items) and for music.
func AppLink(a model.Announcement) string {
	p := a.Primary()
	switch a.Kind {
	case model.KindMovie:
		if p.Slug != "" {
			return watchURL + "movie/" + url.PathEscape(p.Slug)
		}
	case model.KindEpisode, model.KindSeason, model.KindShow:
		slug := p.ShowSlug
		if a.Show != nil && a.Show.Slug != "" {
			slug = a.Show.Slug
		}
		if slug != "" {
			return watchURL + "show/" + url.PathEscape(slug) + showPath(a)
		}
	}
	return ""
}

// showPath narrows a show link to the season or the episode.
func showPath(a model.Announcement) string {
	p := a.Primary()
	switch a.Kind {
	case model.KindEpisode:
		return "/season/" + itoa(p.Season) + "/episode/" + itoa(p.Episode)
	case model.KindSeason:
		return "/season/" + itoa(p.Season)
	}
	return ""
}

// Link is the Plex web app URL of an item (or of the server when ratingKey is empty).
func Link(s model.Server, ratingKey string) string {
	base := s.WebURL
	if !strings.HasSuffix(base, ".html") && !strings.HasSuffix(base, "/") {
		base += "/"
	}
	if ratingKey == "" || s.MachineID == "" {
		return base
	}
	return base + "#!/server/" + s.MachineID + "/details?key=" + url.QueryEscape("/library/metadata/"+ratingKey)
}

func tag(k model.Kind) string {
	switch k {
	case model.KindMovie:
		return "movie_camera"
	case model.KindEpisode, model.KindSeason, model.KindShow:
		return "tv"
	case model.KindAlbum:
		return "musical_note"
	}
	return "new"
}

func (r *Renderer) duration(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	m := int(d.Round(time.Minute) / time.Minute)
	if m < 60 {
		return r.w.minutes(max(m, 1))
	}
	return r.w.hours(m/60, m%60)
}

func (r *Renderer) rating(v float64) string {
	if v <= 0 {
		return ""
	}
	return "★ " + strings.Replace(strconv.FormatFloat(v, 'f', 1, 64), ".", r.w.decimal, 1)
}

func episodeRange(items []model.Item) string {
	if len(items) == 0 {
		return ""
	}
	first, last := items[0], items[len(items)-1]
	if first.Season != last.Season {
		return "S" + pad2(first.Season) + "E" + pad2(first.Episode) + "–S" + pad2(last.Season) + "E" + pad2(last.Episode)
	}
	if len(items) == 1 {
		return "E" + pad2(first.Episode)
	}
	contiguous := true
	for i := 1; i < len(items); i++ {
		if items[i].Episode != items[i-1].Episode+1 {
			contiguous = false
			break
		}
	}
	if contiguous {
		return "E" + pad2(first.Episode) + "–E" + pad2(last.Episode)
	}
	parts := make([]string, 0, len(items))
	for _, it := range items {
		parts = append(parts, "E"+pad2(it.Episode))
	}
	if len(parts) > 6 {
		return parts[0] + "…" + parts[len(parts)-1]
	}
	return strings.Join(parts, ", ")
}

// truncate shortens s to at most n characters, at a word boundary, with an ellipsis.
func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if n <= 0 || utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)
	cut := string(runes[:n])
	if i := strings.LastIndexAny(cut, " \n\t"); i > n/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:.-–—\n\t") + "…"
}

func pad2(n int) string {
	if n >= 0 && n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

func itoa(n int) string { return strconv.Itoa(n) }
