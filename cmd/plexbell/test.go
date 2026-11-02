package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"gitlab.sw-servers.net/swenske/plexbell/internal/config"
	"gitlab.sw-servers.net/swenske/plexbell/internal/model"
	"gitlab.sw-servers.net/swenske/plexbell/internal/plex"
	"gitlab.sw-servers.net/swenske/plexbell/internal/watch"
)

// cmdTest sends the notification of an existing item, to see what notifications look like.
func cmdTest(args []string) error {
	fs, path := newFlags("test")
	serverName := fs.String("server", "", "server name (default: the first one)")
	notifierName := fs.String("notifier", "", "notifier name (default: all)")
	library := fs.String("library", "", "library title (default: the watched libraries of the server)")
	latest := fs.String("latest", "", "the most recent movie, episode, season, show, album, or a digest")
	item := fs.String("item", "", "rating key of a movie, episode, season, show or album")
	dry := fs.Bool("dry-run", false, "print the notification instead of sending it")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if (*latest == "") == (*item == "") {
		return errors.New("test needs --latest KIND or --item RATINGKEY")
	}
	a, err := setup(*path)
	if err != nil {
		return err
	}
	s, err := a.server(*serverName)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	api := a.apis[s.Name]
	id, err := api.Identity(ctx)
	if err != nil {
		return err
	}
	srv := model.Server{Name: s.Name, MachineID: id.MachineID, WebURL: s.WebURL}
	f := finder{api: api, srv: srv, cfg: s, library: *library, enr: watch.Enricher{API: api, Log: a.log}}

	var ann model.Announcement
	if *item != "" {
		ann, err = f.byKey(ctx, *item)
	} else {
		ann, err = f.latest(ctx, strings.ToLower(*latest))
	}
	if err != nil {
		return err
	}

	var out io.Writer
	if *dry {
		out = os.Stdout
	}
	d := a.dispatcher(out)
	d.Retries = []time.Duration{}
	sent := 0
	for _, t := range a.targets {
		if *notifierName != "" && !strings.EqualFold(t.Config.Name, *notifierName) {
			continue
		}
		if d.Send(ctx, t, ann, nil) {
			sent++
		} else {
			err = fmt.Errorf("notifier %s failed (see the log)", t.Config.Name)
		}
	}
	if sent == 0 && err == nil {
		return fmt.Errorf("no notifier named %q", *notifierName)
	}
	return err
}

type finder struct {
	api     watch.API
	srv     model.Server
	cfg     config.Server
	library string
	enr     watch.Enricher
}

// sections returns the libraries of a type to search.
func (f finder) sections(ctx context.Context, typ string) ([]plex.Section, error) {
	all, err := f.api.Sections(ctx)
	if err != nil {
		return nil, err
	}
	var out []plex.Section
	for _, s := range all {
		if s.Type != typ {
			continue
		}
		if f.library != "" && !strings.EqualFold(s.Title, f.library) {
			continue
		}
		if f.library == "" && !f.cfg.WatchesLibrary(s.Title) {
			continue
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no %s library to search on %s", typ, f.srv.Name)
	}
	return out, nil
}

// newest returns the n most recently added items of a type across the libraries of a type.
func (f finder) newest(ctx context.Context, sectionType string, typ, n int) ([]model.Item, error) {
	secs, err := f.sections(ctx, sectionType)
	if err != nil {
		return nil, err
	}
	var items []model.Item
	for _, s := range secs {
		list, err := f.api.Latest(ctx, s.Key, typ, n)
		if err != nil {
			return nil, err
		}
		for _, m := range list {
			items = append(items, watch.ToItem(f.srv, s.Title, m))
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].AddedAt.After(items[j].AddedAt) })
	if len(items) == 0 {
		return nil, fmt.Errorf("nothing found in the %s libraries", sectionType)
	}
	if len(items) > n {
		items = items[:n]
	}
	return items, nil
}

func (f finder) latest(ctx context.Context, kind string) (model.Announcement, error) {
	switch kind {
	case "movie":
		items, err := f.newest(ctx, "movie", plex.TypeMovie, 1)
		if err != nil {
			return model.Announcement{}, err
		}
		return f.one(ctx, model.KindMovie, items)
	case "episode":
		items, err := f.newest(ctx, "show", plex.TypeEpisode, 1)
		if err != nil {
			return model.Announcement{}, err
		}
		return f.one(ctx, model.KindEpisode, items)
	case "season":
		items, err := f.newest(ctx, "show", plex.TypeEpisode, 1)
		if err != nil {
			return model.Announcement{}, err
		}
		return f.byKey(ctx, items[0].SeasonKey)
	case "show":
		secs, err := f.sections(ctx, "show")
		if err != nil {
			return model.Announcement{}, err
		}
		var best *plex.Metadata
		for _, s := range secs {
			list, err := f.api.Latest(ctx, s.Key, plex.TypeShow, 1)
			if err != nil {
				return model.Announcement{}, err
			}
			if len(list) > 0 && (best == nil || list[0].AddedAt > best.AddedAt) {
				best = &list[0]
			}
		}
		if best == nil {
			return model.Announcement{}, errors.New("no show found")
		}
		return f.byKey(ctx, string(best.RatingKey))
	case "album":
		items, err := f.newest(ctx, "artist", plex.TypeAlbum, 1)
		if err != nil {
			return model.Announcement{}, err
		}
		return f.one(ctx, model.KindAlbum, items)
	case "digest":
		var digest []model.Announcement
		for _, k := range []struct {
			section string
			typ     int
			kind    model.Kind
		}{{"movie", plex.TypeMovie, model.KindMovie}, {"show", plex.TypeEpisode, model.KindEpisode}, {"artist", plex.TypeAlbum, model.KindAlbum}} {
			items, err := f.newest(ctx, k.section, k.typ, 5)
			if err != nil {
				continue
			}
			for _, it := range items {
				a, err := f.one(ctx, k.kind, []model.Item{it})
				if err == nil {
					digest = append(digest, a)
				}
			}
		}
		if len(digest) == 0 {
			return model.Announcement{}, errors.New("nothing found for a digest")
		}
		return model.Announcement{Kind: model.KindDigest, Server: f.srv, Digest: digest}, nil
	}
	return model.Announcement{}, fmt.Errorf("unknown kind %q (movie, episode, season, show, album, digest)", kind)
}

// one builds the announcement of a single item with an explicit kind.
func (f finder) one(ctx context.Context, kind model.Kind, items []model.Item) (model.Announcement, error) {
	it := items[0]
	a := model.Announcement{Kind: kind, Server: f.srv, Library: it.Library, Items: []model.Item{it}}
	switch kind {
	case model.KindEpisode:
		a.Show = f.enr.Show(ctx, it.ShowKey)
	case model.KindAlbum:
		f.enr.Album(ctx, &a.Items[0])
	}
	return a, nil
}

func (f finder) byKey(ctx context.Context, rk string) (model.Announcement, error) {
	m, err := f.api.Metadata(ctx, rk)
	if err != nil {
		return model.Announcement{}, err
	}
	switch m.Type {
	case "movie":
		return f.one(ctx, model.KindMovie, []model.Item{watch.ToItem(f.srv, m.LibraryTitle, *m)})
	case "episode":
		return f.one(ctx, model.KindEpisode, []model.Item{watch.ToItem(f.srv, m.LibraryTitle, *m)})
	case "album":
		return f.one(ctx, model.KindAlbum, []model.Item{watch.ToItem(f.srv, m.LibraryTitle, *m)})
	case "season", "show":
		list := f.api.Leaves
		if m.Type == "season" {
			list = f.api.Children
		}
		leaves, err := list(ctx, rk)
		if err != nil {
			return model.Announcement{}, err
		}
		if len(leaves) == 0 {
			return model.Announcement{}, fmt.Errorf("%s %s has no episode", m.Type, rk)
		}
		items := make([]model.Item, 0, len(leaves))
		for _, l := range leaves {
			lib := l.LibraryTitle
			if lib == "" {
				lib = m.LibraryTitle
			}
			items = append(items, watch.ToItem(f.srv, lib, l))
		}
		watch.SortEpisodes(items)
		kind := model.KindSeason
		showKey := string(m.ParentRatingKey)
		if m.Type == "show" {
			kind, showKey = model.KindShow, rk
		}
		return model.Announcement{
			Kind: kind, Server: f.srv, Library: items[0].Library, Items: items,
			Show: f.enr.Show(ctx, showKey),
		}, nil
	}
	return model.Announcement{}, fmt.Errorf("item %s is a %s: not supported", rk, m.Type)
}
