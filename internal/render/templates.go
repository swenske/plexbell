package render

// Default templates per language and kind. Fields: see View. Functions: join, dot, pad.
var defaults = map[string]map[string][2]string{
	"en": {
		"movie": {
			`{{.Title}}{{with .Year}} ({{.}}){{end}}`,
			`{{dot (join .Genres ", ") .Duration .Rating .Quality}}
New in {{.Library}} on {{.Server}}{{with .Summary}}

{{.}}{{end}}`,
		},
		"episode": {
			`{{.Show}} · S{{pad .Season}}E{{pad .Episode}}{{with .EpisodeTitle}} · {{.}}{{end}}`,
			`{{dot (join .Genres ", ") .Duration .Quality}}
New episode in {{.Library}} on {{.Server}}{{with .Summary}}

{{.}}{{end}}`,
		},
		"season": {
			`{{.Show}} · Season {{.Season}}`,
			`{{.NewEpisodes}} ({{.EpisodeRange}})
In {{.Library}} on {{.Server}}{{with .Summary}}

{{.}}{{end}}`,
		},
		"show": {
			`New show: {{.Show}}{{with .Year}} ({{.}}){{end}}`,
			`{{dot (join .Genres ", ") .EpisodesText}}
In {{.Library}} on {{.Server}}{{with .Summary}}

{{.}}{{end}}`,
		},
		"album": {
			`{{.Artist}} — {{.Album}}{{with .Year}} ({{.}}){{end}}`,
			`{{dot (join .Genres ", ") .TracksText .Duration}}
New album in {{.Library}} on {{.Server}}{{with .Summary}}

{{.}}{{end}}`,
		},
		"digest": {
			`{{.Count}} new items on {{.Server}}`,
			`{{.Counts}}
{{range .Lines}}
• {{.}}{{end}}{{if .More}}
… and {{.More}} more{{end}}`,
		},
	},
	"fr": {
		"movie": {
			`{{.Title}}{{with .Year}} ({{.}}){{end}}`,
			`{{dot (join .Genres ", ") .Duration .Rating .Quality}}
Nouveau dans {{.Library}} sur {{.Server}}{{with .Summary}}

{{.}}{{end}}`,
		},
		"episode": {
			`{{.Show}} · S{{pad .Season}}E{{pad .Episode}}{{with .EpisodeTitle}} · {{.}}{{end}}`,
			`{{dot (join .Genres ", ") .Duration .Quality}}
Nouvel épisode dans {{.Library}} sur {{.Server}}{{with .Summary}}

{{.}}{{end}}`,
		},
		"season": {
			`{{.Show}} · Saison {{.Season}}`,
			`{{.NewEpisodes}} ({{.EpisodeRange}})
Dans {{.Library}} sur {{.Server}}{{with .Summary}}

{{.}}{{end}}`,
		},
		"show": {
			`Nouvelle série : {{.Show}}{{with .Year}} ({{.}}){{end}}`,
			`{{dot (join .Genres ", ") .EpisodesText}}
Dans {{.Library}} sur {{.Server}}{{with .Summary}}

{{.}}{{end}}`,
		},
		"album": {
			`{{.Artist}} — {{.Album}}{{with .Year}} ({{.}}){{end}}`,
			`{{dot (join .Genres ", ") .TracksText .Duration}}
Nouvel album dans {{.Library}} sur {{.Server}}{{with .Summary}}

{{.}}{{end}}`,
		},
		"digest": {
			`{{.Count}} nouveautés sur {{.Server}}`,
			`{{.Counts}}
{{range .Lines}}
• {{.}}{{end}}{{if .More}}
… et {{.More}} autres{{end}}`,
		},
	},
}

// words are the localized fragments built in code.
type words struct {
	openInPlex  string
	season      string // "Season %d"
	episodes    func(n int) string
	newEpisodes func(n int) string
	seasons     func(n int) string
	tracks      func(n int) string
	movies      func(n int) string
	shows       func(n int) string
	albums      func(n int) string
	newShow     string
	decimal     string
	hours       func(h, m int) string
	minutes     func(m int) string
	digestShow  func(show string, season, n int) string
	digestNew   func(show string, n int) string
	episodeLine func(show string, season, episode int) string
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

var vocab = map[string]words{
	"en": {
		openInPlex: "Open in Plex",
		season:     "Season %d",
		episodes:   func(n int) string { return itoa(n) + plural(n, " episode", " episodes") },
		newEpisodes: func(n int) string {
			return itoa(n) + plural(n, " new episode", " new episodes")
		},
		seasons: func(n int) string { return itoa(n) + plural(n, " season", " seasons") },
		tracks:  func(n int) string { return itoa(n) + plural(n, " track", " tracks") },
		movies:  func(n int) string { return itoa(n) + plural(n, " movie", " movies") },
		shows:   func(n int) string { return itoa(n) + plural(n, " show", " shows") },
		albums:  func(n int) string { return itoa(n) + plural(n, " album", " albums") },
		newShow: "new show",
		decimal: ".",
		hours:   func(h, m int) string { return itoa(h) + "h " + pad2(m) + "m" },
		minutes: func(m int) string { return itoa(m) + " min" },
		digestShow: func(show string, season, n int) string {
			return show + " · Season " + itoa(season) + " (" + itoa(n) + " episodes)"
		},
		digestNew: func(show string, n int) string {
			return show + " (new show, " + itoa(n) + plural(n, " episode)", " episodes)")
		},
		episodeLine: func(show string, season, episode int) string {
			return show + " · S" + pad2(season) + "E" + pad2(episode)
		},
	},
	"fr": {
		openInPlex: "Ouvrir dans Plex",
		season:     "Saison %d",
		episodes:   func(n int) string { return itoa(n) + plural(n, " épisode", " épisodes") },
		newEpisodes: func(n int) string {
			return itoa(n) + plural(n, " nouvel épisode", " nouveaux épisodes")
		},
		seasons: func(n int) string { return itoa(n) + plural(n, " saison", " saisons") },
		tracks:  func(n int) string { return itoa(n) + plural(n, " titre", " titres") },
		movies:  func(n int) string { return itoa(n) + plural(n, " film", " films") },
		shows:   func(n int) string { return itoa(n) + plural(n, " série", " séries") },
		albums:  func(n int) string { return itoa(n) + plural(n, " album", " albums") },
		newShow: "nouvelle série",
		decimal: ",",
		hours:   func(h, m int) string { return itoa(h) + " h " + pad2(m) },
		minutes: func(m int) string { return itoa(m) + " min" },
		digestShow: func(show string, season, n int) string {
			return show + " · Saison " + itoa(season) + " (" + itoa(n) + " épisodes)"
		},
		digestNew: func(show string, n int) string {
			return show + " (nouvelle série, " + itoa(n) + plural(n, " épisode)", " épisodes)")
		},
		episodeLine: func(show string, season, episode int) string {
			return show + " · S" + pad2(season) + "E" + pad2(episode)
		},
	},
}
