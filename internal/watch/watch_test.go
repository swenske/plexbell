package watch

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.sw-servers.net/swenske/plexbell/internal/config"
	"gitlab.sw-servers.net/swenske/plexbell/internal/metrics"
	"gitlab.sw-servers.net/swenske/plexbell/internal/model"
	"gitlab.sw-servers.net/swenske/plexbell/internal/notify"
	"gitlab.sw-servers.net/swenske/plexbell/internal/plex"
	"gitlab.sw-servers.net/swenske/plexbell/internal/render"
	"gitlab.sw-servers.net/swenske/plexbell/internal/state"
)

// fakeAPI is an in-memory Plex server.
type fakeAPI struct {
	mu       sync.Mutex
	id       plex.Identity
	sections []plex.Section
	items    map[string][]plex.Metadata // by section key
	meta     map[string]plex.Metadata   // shows
	photos   int
}

func newFake(mid string) *fakeAPI {
	return &fakeAPI{
		id: plex.Identity{Name: mid, MachineID: mid, Version: "1.43"},
		sections: []plex.Section{
			{Key: "1", Title: "Films", Type: "movie"},
			{Key: "2", Title: "Séries", Type: "show"},
			{Key: "3", Title: "Musique", Type: "artist"},
			{Key: "4", Title: "Photos", Type: "photo"},
			{Key: "5", Title: "YouTube", Type: "show"},
		},
		items: map[string][]plex.Metadata{},
		meta:  map[string]plex.Metadata{},
	}
}

func (f *fakeAPI) add(section string, m plex.Metadata) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.items[section] = append(f.items[section], m)
}

func (f *fakeAPI) update(section, rk string, fn func(*plex.Metadata)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.items[section] {
		if string(f.items[section][i].RatingKey) == rk {
			fn(&f.items[section][i])
		}
	}
}

func (f *fakeAPI) remove(section, rk string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := f.items[section][:0]
	for _, m := range f.items[section] {
		if string(m.RatingKey) != rk {
			list = append(list, m)
		}
	}
	f.items[section] = list
}

var typeNames = map[int]string{plex.TypeMovie: "movie", plex.TypeEpisode: "episode", plex.TypeAlbum: "album", plex.TypeShow: "show"}

func (f *fakeAPI) Identity(context.Context) (plex.Identity, error) { return f.id, nil }
func (f *fakeAPI) Sections(context.Context) ([]plex.Section, error) {
	return f.sections, nil
}
func (f *fakeAPI) Added(_ context.Context, key string, typ int, since time.Time) ([]plex.Metadata, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []plex.Metadata
	for _, m := range f.items[key] {
		if m.Type == typeNames[typ] && m.AddedAt >= since.Unix() {
			out = append(out, m)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].AddedAt > out[j].AddedAt })
	return out, nil
}
func (f *fakeAPI) Latest(ctx context.Context, key string, typ, n int) ([]plex.Metadata, error) {
	out, _ := f.Added(ctx, key, typ, time.Unix(0, 0))
	return out[:min(n, len(out))], nil
}
func (f *fakeAPI) Metadata(_ context.Context, rk string) (*plex.Metadata, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, ok := f.meta[rk]
	if !ok {
		return nil, io.EOF
	}
	return &m, nil
}
func (f *fakeAPI) Children(context.Context, string) ([]plex.Metadata, error) {
	return []plex.Metadata{{Duration: 180000}, {Duration: 240000}}, nil
}
func (f *fakeAPI) Leaves(context.Context, string) ([]plex.Metadata, error) { return nil, nil }
func (f *fakeAPI) Photo(context.Context, string, int, int) ([]byte, string, error) {
	f.mu.Lock()
	f.photos++
	f.mu.Unlock()
	return []byte{0xff, 0xd8}, "image/jpeg", nil
}
func (f *fakeAPI) Events(ctx context.Context, _ func(), _ func(plex.Event)) error {
	<-ctx.Done()
	return ctx.Err()
}

// recorder is a notifier that keeps what it receives.
type recorder struct {
	mu   sync.Mutex
	msgs []notify.Message
}

func (r *recorder) Name() string                { return "rec" }
func (r *recorder) Check(context.Context) error { return nil }
func (r *recorder) Send(_ context.Context, m notify.Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.msgs = append(r.msgs, m)
	return nil
}
func (r *recorder) titles() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.msgs))
	for _, m := range r.msgs {
		out = append(out, m.Title)
	}
	return out
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time             { return c.t }
func (c *clock) add(d time.Duration)        { c.t = c.t.Add(d) }
func (c *clock) unix(d time.Duration) int64 { return c.t.Add(d).Unix() }

func movieMeta(rk string, added int64, guid string) plex.Metadata {
	return plex.Metadata{RatingKey: plex.Str(rk), Type: "movie", Title: "Movie " + rk, Year: 2024, Thumb: "/t/" + rk,
		GUID: guid, AddedAt: added, Summary: "s"}
}

func episodeMeta(rk, show string, season, ep int, added int64) plex.Metadata {
	return plex.Metadata{RatingKey: plex.Str(rk), Type: "episode", Title: "Ep " + rk, Thumb: "/t/" + rk,
		GUID: "plex://episode/" + rk, AddedAt: added, GrandparentRatingKey: plex.Str(show), GrandparentTitle: "Show " + show,
		GrandparentThumb: "/show/" + show, ParentIndex: season, ParentRatingKey: plex.Str(show + "-s" + itoaTest(season)), Index: ep}
}

func itoaTest(n int) string { return strconv.Itoa(n) }

type env struct {
	t     *testing.T
	clk   *clock
	store *state.Store
	path  string
	rec   *recorder
	disp  *Dispatcher
}

func newEnv(t *testing.T, maxNotif int) *env {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.json")
	store, err := state.Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := render.New("en", nil)
	rec := &recorder{}
	e := &env{t: t, clk: &clock{time.Unix(1_800_000_000, 0)}, store: store, path: path, rec: rec}
	e.disp = &Dispatcher{
		Targets:          []Target{{Config: config.Notifier{Name: "rec", Priority: 3, PosterWidth: 600}, Notifier: rec, Renderer: r}},
		APIs:             map[string]API{},
		MaxNotifications: maxNotif,
		Log:              slog.New(slog.NewTextHandler(io.Discard, nil)),
		Metrics:          metrics.New(),
		Retries:          []time.Duration{},
	}
	return e
}

func (e *env) watcher(name string, api *fakeAPI, srv config.Server) *Watcher {
	e.t.Helper()
	srv.Name = name
	if srv.WebURL == "" {
		srv.WebURL = config.DefaultWebURL
	}
	e.disp.APIs[name] = api
	w := &Watcher{
		Server: srv, PollInterval: 5 * time.Minute, API: api, Store: e.store, Dispatcher: e.disp,
		Grouping: config.Grouping{Window: config.Duration(3 * time.Minute), MetadataWait: config.Duration(15 * time.Minute)},
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)), Metrics: metrics.New(), Now: e.clk.now,
	}
	if _, err := w.Connect(context.Background()); err != nil {
		e.t.Fatal(err)
	}
	return w
}

func (e *env) cycle(w *Watcher) {
	e.t.Helper()
	if err := w.Cycle(context.Background()); err != nil {
		e.t.Fatal(err)
	}
}

func TestBaselineThenNewMovie(t *testing.T) {
	e := newEnv(t, 10)
	api := newFake("m1")
	api.add("1", movieMeta("1", e.clk.unix(-time.Hour), "plex://movie/1"))
	api.add("1", movieMeta("2", e.clk.unix(-5*time.Minute), "plex://movie/2")) // inside the overlap window
	w := e.watcher("home", api, config.Server{})

	e.cycle(w) // first sight: existing items are not news
	e.clk.add(time.Minute)
	e.cycle(w)
	if n := len(e.rec.titles()); n != 0 {
		t.Fatalf("baseline announced %d items: %v", n, e.rec.titles())
	}

	api.add("1", movieMeta("3", e.clk.unix(0), "plex://movie/3"))
	e.cycle(w)
	if len(e.rec.titles()) != 0 {
		t.Fatal("announced before the grouping window")
	}
	e.clk.add(3 * time.Minute)
	e.cycle(w)
	if got := e.rec.titles(); len(got) != 1 || got[0] != "Movie 3 (2024)" {
		t.Fatalf("got %v", got)
	}
	if e.rec.msgs[0].Image == nil {
		t.Error("poster not attached")
	}
	e.clk.add(5 * time.Minute)
	e.cycle(w)
	if len(e.rec.titles()) != 1 {
		t.Errorf("announced twice: %v", e.rec.titles())
	}
}

func TestWaitsForMetadataThenForces(t *testing.T) {
	e := newEnv(t, 10)
	api := newFake("m1")
	w := e.watcher("home", api, config.Server{})
	e.cycle(w)

	m := movieMeta("10", e.clk.unix(0), "local://10")
	m.Thumb = ""
	api.add("1", m)
	e.cycle(w)
	e.clk.add(5 * time.Minute)
	e.cycle(w)
	if len(e.rec.titles()) != 0 {
		t.Fatal("announced an unmatched item before metadata_wait")
	}
	// Plex matches it: announced at the next poll
	api.update("1", "10", func(m *plex.Metadata) { m.GUID, m.Thumb, m.Title = "plex://movie/10", "/t/10", "Real Title" })
	e.clk.add(time.Minute)
	e.cycle(w)
	if got := e.rec.titles(); len(got) != 1 || got[0] != "Real Title (2024)" {
		t.Fatalf("got %v", got)
	}

	// never matched: announced anyway after metadata_wait
	m = movieMeta("11", e.clk.unix(0), "local://11")
	m.Thumb = ""
	api.add("1", m)
	e.cycle(w)
	e.clk.add(14 * time.Minute)
	e.cycle(w)
	if len(e.rec.titles()) != 1 {
		t.Fatal("forced too early")
	}
	e.clk.add(2 * time.Minute)
	e.cycle(w)
	if got := e.rec.titles(); len(got) != 2 {
		t.Fatalf("not forced after metadata_wait: %v", got)
	}
}

func TestSeasonBatchAndNewShow(t *testing.T) {
	e := newEnv(t, 10)
	api := newFake("m1")
	api.meta["100"] = plex.Metadata{RatingKey: "100", Type: "show", Title: "Old Show", AddedAt: e.clk.unix(-365 * 24 * time.Hour),
		Guids: []plex.GUID{{ID: "imdb://tt1"}}}
	api.meta["200"] = plex.Metadata{RatingKey: "200", Type: "show", Title: "Fresh Show", Year: 2026, AddedAt: e.clk.unix(time.Minute)}
	w := e.watcher("home", api, config.Server{})
	e.cycle(w)

	for i := 1; i <= 3; i++ {
		api.add("2", episodeMeta("e"+itoaTest(i), "100", 4, i, e.clk.unix(0)))
	}
	e.cycle(w)
	e.clk.add(2 * time.Minute)
	api.add("2", episodeMeta("e5", "100", 5, 1, e.clk.unix(0))) // a sibling arrives: the window restarts
	api.add("2", episodeMeta("f1", "200", 1, 1, e.clk.unix(0)))
	api.add("2", episodeMeta("f2", "200", 1, 2, e.clk.unix(0)))
	e.cycle(w)
	e.clk.add(2 * time.Minute)
	e.cycle(w)
	if len(e.rec.titles()) != 0 {
		t.Fatalf("announced while siblings were still arriving: %v", e.rec.titles())
	}
	e.clk.add(time.Minute)
	e.cycle(w)
	got := strings.Join(e.rec.titles(), " | ")
	want := "Old Show · Season 4 | Old Show · S05E01 · Ep e5 | New show: Fresh Show (2026)"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if body := e.rec.msgs[0].Body; !strings.HasPrefix(body, "3 new episodes (E01–E03)") {
		t.Errorf("season body %q", body)
	}
}

func TestDedupeAcrossServers(t *testing.T) {
	e := newEnv(t, 10)
	a, b := newFake("ma"), newFake("mb")
	wa := e.watcher("alpha", a, config.Server{})
	wb := e.watcher("beta", b, config.Server{})
	e.cycle(wa)
	e.cycle(wb)

	a.add("1", movieMeta("1", e.clk.unix(0), "plex://movie/same"))
	e.cycle(wa)
	e.clk.add(4 * time.Minute)
	e.cycle(wa)
	// the other server scans the same file later, with another rating key
	b.add("1", movieMeta("77", e.clk.unix(0), "plex://movie/same"))
	b.add("5", plex.Metadata{RatingKey: "y1", Type: "episode", Title: "Video", Thumb: "/t", GUID: "tv.plex.agents.none://y1",
		GrandparentTitle: "Channel", GrandparentThumb: "/c", ParentIndex: 2026, Index: 3, AddedAt: e.clk.unix(0)})
	a.add("5", plex.Metadata{RatingKey: "x9", Type: "episode", Title: "Video", Thumb: "/t", GUID: "tv.plex.agents.none://x9",
		GrandparentTitle: "Channel", GrandparentThumb: "/c", ParentIndex: 2026, Index: 3, AddedAt: e.clk.unix(0)})
	e.cycle(wa)
	e.cycle(wb)
	e.clk.add(4 * time.Minute)
	e.cycle(wa)
	e.cycle(wb)
	if got := e.rec.titles(); len(got) != 2 || got[0] != "Movie 1 (2024)" || !strings.HasPrefix(got[1], "Channel · S2026E03") {
		t.Fatalf("got %v", got)
	}
	if !e.store.Seen("mb", "77") {
		t.Error("deduplicated item not marked seen")
	}
}

func TestDigestAboveMax(t *testing.T) {
	e := newEnv(t, 3)
	api := newFake("m1")
	w := e.watcher("home", api, config.Server{})
	e.cycle(w)
	for i := range 5 {
		api.add("1", movieMeta("d"+itoaTest(i), e.clk.unix(0), "plex://movie/d"+itoaTest(i)))
	}
	api.add("3", plex.Metadata{RatingKey: "al", Type: "album", Title: "Album", ParentTitle: "Artist", Thumb: "/t", GUID: "plex://album/1",
		AddedAt: e.clk.unix(0)})
	e.cycle(w)
	e.clk.add(4 * time.Minute)
	e.cycle(w)
	got := e.rec.titles()
	if len(got) != 1 || got[0] != "6 new items on home" {
		t.Fatalf("got %v", got)
	}
	if !strings.HasPrefix(e.rec.msgs[0].Body, "5 movies · 1 album") {
		t.Errorf("digest body %q", e.rec.msgs[0].Body)
	}
}

func TestRestartNoDuplicateAndPendingSurvives(t *testing.T) {
	e := newEnv(t, 10)
	api := newFake("m1")
	w := e.watcher("home", api, config.Server{})
	e.cycle(w)
	api.add("1", movieMeta("1", e.clk.unix(0), "plex://movie/1"))
	e.cycle(w)
	e.clk.add(4 * time.Minute)
	e.cycle(w) // announced, saved
	api.add("1", movieMeta("2", e.clk.unix(0), "plex://movie/2"))
	e.cycle(w) // pending only, then the process stops

	// restart: new store from the file, new watcher
	store, err := state.Open(e.path, false)
	if err != nil {
		t.Fatal(err)
	}
	e.store = store
	e.clk.add(30 * time.Minute) // later than the overlap: the watermark must not have passed item 2
	w2 := e.watcher("home", api, config.Server{})
	e.cycle(w2)
	e.clk.add(4 * time.Minute)
	e.cycle(w2)
	if got := e.rec.titles(); len(got) != 2 || got[1] != "Movie 2 (2024)" {
		t.Fatalf("got %v", got)
	}
}

func TestFiltersAndGoneItems(t *testing.T) {
	e := newEnv(t, 10)
	api := newFake("m1")
	w := e.watcher("home", api, config.Server{ExcludeLibraries: []string{"youtube"}})
	e.cycle(w)
	api.add("5", episodeMeta("y", "9", 1, 1, e.clk.unix(0)))
	api.add("1", movieMeta("gone", e.clk.unix(0), "plex://movie/gone"))
	e.cycle(w)
	api.remove("1", "gone") // deleted before being announced
	e.clk.add(4 * time.Minute)
	e.cycle(w)
	if got := e.rec.titles(); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
	if len(w.pending) != 0 {
		t.Errorf("pending %d", len(w.pending))
	}
}

func TestNotifierFilters(t *testing.T) {
	e := newEnv(t, 10)
	e.disp.Targets[0].Config.Types = []string{"show"}
	api := newFake("m1")
	w := e.watcher("home", api, config.Server{})
	e.cycle(w)
	api.add("1", movieMeta("1", e.clk.unix(0), "plex://movie/1"))
	e.cycle(w)
	e.clk.add(4 * time.Minute)
	e.cycle(w)
	if got := e.rec.titles(); len(got) != 0 {
		t.Fatalf("movie sent to a show-only notifier: %v", got)
	}
}

func TestBuildAlbumTracks(t *testing.T) {
	api := newFake("m")
	enr := Enricher{API: api, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	anns := enr.Build(context.Background(), []model.Item{{Type: "album", RatingKey: "a", Title: "A"}})
	if len(anns) != 1 || anns[0].Kind != model.KindAlbum || anns[0].Items[0].Tracks != 2 || anns[0].Items[0].Duration != 7*time.Minute {
		t.Fatalf("%+v", anns)
	}
}

func TestDryRunPrints(t *testing.T) {
	e := newEnv(t, 10)
	var out strings.Builder
	e.disp.DryRun = &out
	api := newFake("m1")
	w := e.watcher("home", api, config.Server{})
	e.cycle(w)
	api.add("1", movieMeta("1", e.clk.unix(0), "plex://movie/1"))
	e.cycle(w)
	e.clk.add(4 * time.Minute)
	e.cycle(w)
	if len(e.rec.titles()) != 0 || !strings.Contains(out.String(), "Movie 1 (2024)") || !strings.Contains(out.String(), "poster: image/jpeg") {
		t.Errorf("dry run: sent %v, printed %q", e.rec.titles(), out.String())
	}
}
