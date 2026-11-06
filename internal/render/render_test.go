package render

import (
	"strings"
	"testing"
	"time"

	"gitlab.sw-servers.net/swenske/plexbell/internal/model"
)

var srv = model.Server{Name: "home", MachineID: "abc123", WebURL: "https://app.plex.tv/desktop"}

func opts() Options {
	return Options{Summary: true, SummaryMax: 60, Buttons: true, Priority: 3, Icon: "https://x/icon.png"}
}

func movie() model.Item {
	return model.Item{
		Server: srv, Library: "Films", RatingKey: "42", Type: "movie", Title: "Dune : Deuxième partie",
		Year: 2024, Summary: "Paul Atréides s'unit à Chani et aux Fremen pour mener la révolte contre ceux qui ont détruit sa famille.",
		Genres: []string{"Science-fiction", "Aventure", "Drame", "Action"}, Duration: 166 * time.Minute,
		Rating: 8.5, Quality: "4K", GUID: "plex://movie/x", GUIDs: []string{"imdb://tt15239678", "tmdb://693134", "tvdb://123"},
	}
}

func episode(season, ep int) model.Item {
	return model.Item{
		Server: srv, Library: "Séries", RatingKey: "e" + itoa(season) + itoa(ep), Type: "episode", Title: "Episode title",
		Show: "The Bear", ShowKey: "100", ShowThumb: "/show/thumb", Season: season, SeasonKey: "s" + itoa(season),
		Episode: ep, Duration: 31 * time.Minute, Summary: "Episode summary", GUID: "plex://episode/" + itoa(ep),
	}
}

func show() *model.Show {
	return &model.Show{RatingKey: "100", Title: "The Bear", Year: 2022, Summary: "Show summary",
		Genres: []string{"Comédie", "Drame"}, GUIDs: []string{"imdb://tt14452776", "tvdb://405556"}}
}

func TestMovieFrench(t *testing.T) {
	r, err := New("fr", nil)
	if err != nil {
		t.Fatal(err)
	}
	m := r.Render(model.Announcement{Kind: model.KindMovie, Server: srv, Library: "Films", Items: []model.Item{movie()}}, opts())
	if m.Title != "Dune : Deuxième partie (2024)" {
		t.Errorf("title %q", m.Title)
	}
	wantBody := "Science-fiction, Aventure, Drame · 2 h 46 · ★ 8,5 · 4K\nNouveau dans Films sur home\n\nPaul Atréides s'unit à Chani et aux Fremen pour mener la…"
	if m.Body != wantBody {
		t.Errorf("body\n%q\nwant\n%q", m.Body, wantBody)
	}
	if m.Click != "https://app.plex.tv/desktop/#!/server/abc123/details?key=%2Flibrary%2Fmetadata%2F42" {
		t.Errorf("click %q", m.Click)
	}
	if len(m.Actions) != 3 || m.Actions[0].Label != "Ouvrir dans Plex" ||
		m.Actions[1].URL != "https://www.imdb.com/title/tt15239678/" || m.Actions[2].URL != "https://www.themoviedb.org/movie/693134" {
		t.Errorf("actions %+v", m.Actions)
	}
	if m.Tags[0] != "movie_camera" || m.Priority != 3 || m.Icon != "https://x/icon.png" {
		t.Errorf("tags %v priority %d icon %q", m.Tags, m.Priority, m.Icon)
	}
}

func TestMovieEnglishNoSummaryNoButtons(t *testing.T) {
	r, _ := New("en", nil)
	o := opts()
	o.Summary, o.Buttons = false, false
	it := movie()
	it.Duration = 45 * time.Minute
	m := r.Render(model.Announcement{Kind: model.KindMovie, Server: srv, Library: "Movies", Items: []model.Item{it}}, o)
	if m.Body != "Science-fiction, Aventure, Drame · 45 min · ★ 8.5 · 4K\nNew in Movies on home" || m.Actions != nil {
		t.Errorf("body %q actions %v", m.Body, m.Actions)
	}
}

func TestEpisodeSeasonShow(t *testing.T) {
	r, _ := New("fr", nil)
	ep := model.Announcement{Kind: model.KindEpisode, Server: srv, Library: "Séries", Items: []model.Item{episode(3, 4)}, Show: show()}
	m := r.Render(ep, opts())
	if m.Title != "The Bear · S03E04 · Episode title" || !strings.HasPrefix(m.Body, "Comédie, Drame · 31 min\nNouvel épisode dans Séries sur home") {
		t.Errorf("episode %q / %q", m.Title, m.Body)
	}
	if len(m.Actions) != 3 || m.Actions[2].URL != "https://www.thetvdb.com/dereferrer/series/405556" {
		t.Errorf("episode actions %+v", m.Actions)
	}

	season := model.Announcement{Kind: model.KindSeason, Server: srv, Library: "Séries", Show: show(),
		Items: []model.Item{episode(3, 1), episode(3, 2), episode(3, 3)}}
	m = r.Render(season, opts())
	if m.Title != "The Bear · Saison 3" || !strings.HasPrefix(m.Body, "3 nouveaux épisodes (E01–E03)\nDans Séries sur home\n\nShow summary") {
		t.Errorf("season %q / %q", m.Title, m.Body)
	}
	if !strings.HasSuffix(m.Click, "%2Fs3") {
		t.Errorf("season link %q", m.Click)
	}

	one := season
	one.Items = []model.Item{episode(3, 1)}
	if m = r.Render(one, opts()); !strings.HasPrefix(m.Body, "1 nouvel épisode (E01)") {
		t.Errorf("season of one %q", m.Body)
	}

	newShow := model.Announcement{Kind: model.KindShow, Server: srv, Library: "Séries", Show: show(),
		Items: []model.Item{episode(1, 1), episode(1, 2), episode(2, 1)}}
	m = r.Render(newShow, opts())
	if m.Title != "Nouvelle série : The Bear (2022)" || !strings.HasPrefix(m.Body, "Comédie, Drame · 2 saisons · 3 épisodes") {
		t.Errorf("show %q / %q", m.Title, m.Body)
	}
	if !strings.HasSuffix(m.Click, "%2F100") || newShow.Poster("") != "/show/thumb" {
		t.Errorf("show link %q poster %q", m.Click, newShow.Poster(""))
	}
}

func TestAlbum(t *testing.T) {
	r, _ := New("fr", nil)
	a := model.Announcement{Kind: model.KindAlbum, Server: srv, Library: "Musique", Items: []model.Item{{
		Server: srv, Type: "album", RatingKey: "7", Title: "Tricoroll", Artist: "渡辺香津美", Year: 2011,
		Tracks: 1, Duration: 48 * time.Minute, Genres: []string{"Jazz"},
	}}}
	m := r.Render(a, opts())
	if m.Title != "渡辺香津美 — Tricoroll (2011)" || m.Body != "Jazz · 1 titre · 48 min\nNouvel album dans Musique sur home" {
		t.Errorf("album %q / %q", m.Title, m.Body)
	}
	if len(m.Actions) != 1 || m.Tags[0] != "musical_note" {
		t.Errorf("album actions %v tags %v", m.Actions, m.Tags)
	}
}

func TestDigest(t *testing.T) {
	r, _ := New("en", nil)
	var list []model.Announcement
	for range 12 {
		list = append(list, model.Announcement{Kind: model.KindMovie, Server: srv, Items: []model.Item{movie()}})
	}
	list = append(list, model.Announcement{Kind: model.KindSeason, Server: srv, Show: show(),
		Items: []model.Item{episode(1, 1), episode(1, 2)}})
	d := model.Announcement{Kind: model.KindDigest, Server: srv, Digest: list}
	m := r.Render(d, opts())
	if m.Title != "13 new items on home" {
		t.Errorf("title %q", m.Title)
	}
	if !strings.HasPrefix(m.Body, "12 movies · 1 show (2 episodes)\n\n• Dune : Deuxième partie (2024)") ||
		!strings.HasSuffix(m.Body, "… and 3 more") || strings.Count(m.Body, "•") != 10 {
		t.Errorf("body %q", m.Body)
	}
	if m.Click != "https://app.plex.tv/desktop/" || len(m.Actions) != 1 || m.Tags[0] != "new" {
		t.Errorf("click %q actions %v", m.Click, m.Actions)
	}
}

func TestOverridesAndBadTemplate(t *testing.T) {
	r, err := New("en", map[string][2]string{"movie": {"🎬 {{.Title}}", ""}})
	if err != nil {
		t.Fatal(err)
	}
	m := r.Render(model.Announcement{Kind: model.KindMovie, Server: srv, Library: "Movies", Items: []model.Item{movie()}}, opts())
	if m.Title != "🎬 Dune : Deuxième partie" || !strings.Contains(m.Body, "New in Movies") {
		t.Errorf("override %q / %q", m.Title, m.Body)
	}
	if _, err := New("en", map[string][2]string{"movie": {"{{.Title", ""}}); err == nil {
		t.Error("bad template accepted")
	}
	// a template that fails at execution falls back to the default
	r, _ = New("en", map[string][2]string{"movie": {"{{.Nope}}", ""}})
	if m := r.Render(model.Announcement{Kind: model.KindMovie, Server: srv, Items: []model.Item{movie()}}, opts()); m.Title != "Dune : Deuxième partie (2024)" {
		t.Errorf("fallback %q", m.Title)
	}
}

func TestHelpers(t *testing.T) {
	if got := truncate("one two three four", 9); got != "one two…" {
		t.Errorf("truncate %q", got)
	}
	if got := truncate("short", 10); got != "short" {
		t.Errorf("truncate %q", got)
	}
	items := []model.Item{{Season: 1, Episode: 1}, {Season: 1, Episode: 3}}
	if got := episodeRange(items); got != "E01, E03" {
		t.Errorf("range %q", got)
	}
	if got := episodeRange([]model.Item{{Season: 1, Episode: 9}, {Season: 2, Episode: 2}}); got != "S01E09–S02E02" {
		t.Errorf("range %q", got)
	}
	if got := Link(model.Server{MachineID: "m", WebURL: "https://plex.example.net/web/index.html"}, "5"); got != "https://plex.example.net/web/index.html#!/server/m/details?key=%2Flibrary%2Fmetadata%2F5" {
		t.Errorf("link %q", got)
	}
}

func TestAppLinks(t *testing.T) {
	r, _ := New("fr", nil)
	o := opts()
	o.AppLinks = true
	mv := movie()
	mv.Slug = "dune-part-two"
	m := r.Render(model.Announcement{Kind: model.KindMovie, Server: srv, Library: "Films", Items: []model.Item{mv}}, o)
	web := "https://app.plex.tv/desktop/#!/server/abc123/details?key=%2Flibrary%2Fmetadata%2F42"
	if m.Click != "https://watch.plex.tv/movie/dune-part-two" {
		t.Errorf("click %q", m.Click)
	}
	if len(m.Actions) != 3 || m.Actions[0].URL != m.Click || m.Actions[1].Label != "Plex Web" || m.Actions[1].URL != web ||
		m.Actions[2].Label != "IMDb" {
		t.Errorf("actions %+v", m.Actions)
	}

	ep := episode(3, 4)
	ep.ShowSlug = "the-bear"
	cases := map[model.Kind]string{
		model.KindEpisode: "https://watch.plex.tv/show/the-bear/season/3/episode/4",
		model.KindSeason:  "https://watch.plex.tv/show/the-bear/season/3",
		model.KindShow:    "https://watch.plex.tv/show/the-bear",
	}
	for kind, want := range cases {
		m := r.Render(model.Announcement{Kind: kind, Server: srv, Library: "Séries", Items: []model.Item{ep}, Show: show()}, o)
		if m.Click != want {
			t.Errorf("%s: click %q want %q", kind, m.Click, want)
		}
	}

	// unknown to Plex (no slug: library without agent), music, digest: the server link
	yt := episode(2026, 12)
	m = r.Render(model.Announcement{Kind: model.KindEpisode, Server: srv, Library: "YouTube", Items: []model.Item{yt}}, o)
	if !strings.HasPrefix(m.Click, "https://app.plex.tv/") || len(m.Actions) != 1 {
		t.Errorf("no slug: click %q actions %+v", m.Click, m.Actions)
	}
	al := model.Item{Server: srv, Type: "album", RatingKey: "7", Title: "A", Slug: "x"}
	if m = r.Render(model.Announcement{Kind: model.KindAlbum, Server: srv, Items: []model.Item{al}}, o); !strings.HasPrefix(m.Click, "https://app.plex.tv/") {
		t.Errorf("album click %q", m.Click)
	}
}
