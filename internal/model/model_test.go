package model

import "testing"

func TestDedupeKey(t *testing.T) {
	cases := []struct {
		item Item
		want string
	}{
		{Item{Type: "movie", GUID: "plex://movie/abc", GUIDs: []string{"imdb://tt1"}}, "plex://movie/abc"},
		{Item{Type: "movie", GUID: "local://12", GUIDs: []string{"imdb://tt1"}}, "movie|imdb://tt1"},
		{Item{Type: "movie", GUID: "local://12", Title: "L'Été", Year: 2020}, "movie|lété|2020"},
		{Item{Type: "episode", GUID: "tv.plex.agents.none://5", Show: "E-Penser 2.0", Season: 2026, Episode: 3, Title: "Rhume ?"},
			"episode|epenser20|2026|3|rhume"},
		{Item{Type: "album", GUID: "local://9", Artist: "AC/DC", Title: "Back in Black"}, "album|acdc|backinblack"},
	}
	for _, c := range cases {
		if got := c.item.DedupeKey(); got != c.want {
			t.Errorf("%+v: got %q want %q", c.item, got, c.want)
		}
	}
}

func TestPosterAndLink(t *testing.T) {
	ep := Item{Type: "episode", RatingKey: "e1", Thumb: "/ep", ShowThumb: "/show", SeasonThumb: "/season", ShowKey: "s", SeasonKey: "se"}
	if p := (Announcement{Kind: KindEpisode, Items: []Item{ep}}).Poster(""); p != "/show" {
		t.Errorf("episode poster %q", p)
	}
	if p := (Announcement{Kind: KindSeason, Items: []Item{ep}}).Poster(""); p != "/season" {
		t.Errorf("season poster %q", p)
	}
	if k := (Announcement{Kind: KindSeason, Items: []Item{ep}}).LinkKey(); k != "se" {
		t.Errorf("season link %q", k)
	}
	if k := (Announcement{Kind: KindShow, Items: []Item{ep}}).LinkKey(); k != "s" {
		t.Errorf("show link %q", k)
	}
	if !(Item{GUID: "local://1"}).Unmatched() || (Item{GUID: "plex://x"}).Unmatched() {
		t.Error("Unmatched")
	}
	if KindAlbum.Category() != "music" || KindSeason.Category() != "show" {
		t.Error("Category")
	}
}

func TestDigestHasNoPoster(t *testing.T) {
	d := Announcement{Kind: KindDigest, Digest: []Announcement{{Kind: KindMovie, Items: []Item{{Thumb: "/m"}}}}}
	if p := d.Poster(""); p != "" {
		t.Errorf("digest poster %q", p)
	}
}

func TestEpisodeImage(t *testing.T) {
	yt := Item{Type: "episode", GUID: "tv.plex.agents.none://48867", Thumb: "/video", ShowThumb: "/channel", SeasonThumb: "/year"}
	tv := Item{Type: "episode", GUID: "plex://episode/x", Thumb: "/still", ShowThumb: "/show", SeasonThumb: "/season"}
	cases := []struct {
		item  Item
		kind  Kind
		pref  string
		want  string
		label string
	}{
		{yt, KindEpisode, "", "/video", "library without agent: the video's thumbnail"},
		{yt, KindEpisode, EpisodeImageAuto, "/video", "auto"},
		{yt, KindSeason, "", "/video", "a batch of videos of one channel"},
		{yt, KindShow, "", "/channel", "a new channel keeps the channel's picture"},
		{yt, KindEpisode, EpisodeImageShow, "/channel", "show forced"},
		{tv, KindEpisode, "", "/show", "matched show: the show's poster"},
		{tv, KindSeason, "", "/season", "matched season: the season's poster"},
		{tv, KindEpisode, EpisodeImageEpisode, "/still", "episode forced"},
		{Item{Type: "episode", GUID: "tv.plex.agents.none://1", ShowThumb: "/channel"}, KindEpisode, "", "/channel", "no thumbnail yet: falls back"},
	}
	for _, c := range cases {
		if got := (Announcement{Kind: c.kind, Items: []Item{c.item}}).Poster(c.pref); got != c.want {
			t.Errorf("%s: got %q want %q", c.label, got, c.want)
		}
	}
	if !(Item{GUID: "com.plexapp.agents.none://3"}).PersonalMedia() || (Item{GUID: "local://3"}).PersonalMedia() {
		t.Error("PersonalMedia")
	}
}
