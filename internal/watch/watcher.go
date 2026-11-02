package watch

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"strconv"
	"time"

	"gitlab.sw-servers.net/swenske/plexbell/internal/config"
	"gitlab.sw-servers.net/swenske/plexbell/internal/metrics"
	"gitlab.sw-servers.net/swenske/plexbell/internal/model"
	"gitlab.sw-servers.net/swenske/plexbell/internal/plex"
	"gitlab.sw-servers.net/swenske/plexbell/internal/state"
)

const (
	// overlap is how far before the watermark each listing starts, so an item whose addedAt is a
	// little older than the last one seen is not missed.
	overlap = 10 * time.Minute
	// pendingPoll is the poll interval while items wait for their metadata or their siblings.
	pendingPoll = time.Minute
)

// Watcher follows one Plex server.
type Watcher struct {
	Server       config.Server
	Grouping     config.Grouping
	PollInterval time.Duration
	Since        time.Duration // backfill for libraries seen for the first time (0: none)
	API          API
	Store        *state.Store
	Dispatcher   *Dispatcher
	Log          *slog.Logger
	Metrics      *metrics.Registry
	Now          func() time.Time
	TriggerDelay time.Duration // wait after a websocket event before polling (default 15s)

	srv     model.Server
	pending map[string]*pending
	cycle   int
	trigger chan struct{}
}

type pending struct {
	item      model.Item
	section   string
	firstSeen time.Time
	listed    int // last cycle the item was returned by its library
}

func (w *Watcher) init() {
	if w.Now == nil {
		w.Now = time.Now
	}
	if w.Metrics == nil {
		w.Metrics = metrics.Default
	}
	if w.TriggerDelay == 0 {
		w.TriggerDelay = 15 * time.Second
	}
	if w.pending == nil {
		w.pending = map[string]*pending{}
	}
	if w.trigger == nil {
		w.trigger = make(chan struct{}, 1)
	}
	w.srv.Name = w.Server.Name
	w.srv.WebURL = w.Server.WebURL
}

// Connect fetches the server identity.
func (w *Watcher) Connect(ctx context.Context) (plex.Identity, error) {
	w.init()
	id, err := w.API.Identity(ctx)
	if err != nil {
		return id, err
	}
	w.srv.MachineID = id.MachineID
	return id, nil
}

// Run connects (retrying), listens to the websocket and polls until ctx is cancelled.
func (w *Watcher) Run(ctx context.Context) {
	w.init()
	backoff := 5 * time.Second
	for {
		id, err := w.Connect(ctx)
		if err == nil {
			w.Log.Info("connected to Plex", "plex_name", id.Name, "version", id.Version)
			break
		}
		w.Metrics.Add("plexbell_poll_errors_total", "Failed polls of a Plex server.", 1, "server", w.srv.Name)
		w.Log.Warn("Plex server unreachable", "err", err, "retry_in", backoff)
		if !sleep(ctx, backoff) {
			return
		}
		backoff = min(backoff*2, 5*time.Minute)
	}
	if w.Server.RealtimeEnabled() {
		go w.listen(ctx)
	}
	for {
		if err := w.Cycle(ctx); err != nil && ctx.Err() == nil {
			w.Metrics.Add("plexbell_poll_errors_total", "Failed polls of a Plex server.", 1, "server", w.srv.Name)
			w.Log.Warn("poll failed", "err", err)
		}
		timer := time.NewTimer(w.nextWait())
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-w.trigger:
			timer.Stop()
			if !sleep(ctx, w.TriggerDelay) {
				return
			}
			select { // absorb the events of the same scan
			case <-w.trigger:
			default:
			}
		}
	}
}

// nextWait is the time until the next poll: the poll interval, shorter while items are pending.
func (w *Watcher) nextWait() time.Duration {
	wait := w.PollInterval
	if len(w.pending) == 0 {
		return wait
	}
	wait = min(wait, pendingPoll)
	now := w.Now()
	for _, p := range w.pending {
		due := p.firstSeen.Add(w.Grouping.Window.D()).Sub(now)
		if due > 0 && due < wait {
			wait = due
		}
	}
	return max(wait, 5*time.Second)
}

// listen keeps the websocket open and turns library events into poll triggers.
func (w *Watcher) listen(ctx context.Context) {
	backoff := 5 * time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := w.API.Events(ctx, func() {
			w.Metrics.Set("plexbell_websocket_connected", "1 while the Plex websocket is connected.", 1, "server", w.srv.Name)
			w.Log.Debug("websocket connected")
		}, func(e plex.Event) {
			if e.LibraryChange() {
				w.Log.Debug("library event", "kind", e.Kind, "section", e.SectionID, "item", e.ItemID, "state", e.State, "activity", e.ActivityType)
				w.Trigger()
			}
		})
		w.Metrics.Set("plexbell_websocket_connected", "1 while the Plex websocket is connected.", 0, "server", w.srv.Name)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, plex.ErrUnauthorized) {
			w.Log.Warn("websocket refused (token); polling only", "err", err)
			return
		}
		if time.Since(start) > time.Minute {
			backoff = 5 * time.Second
		}
		w.Log.Debug("websocket closed", "err", err, "retry_in", backoff)
		if !sleep(ctx, backoff) {
			return
		}
		backoff = min(backoff*2, 5*time.Minute)
	}
}

// Trigger asks for a poll soon.
func (w *Watcher) Trigger() {
	select {
	case w.trigger <- struct{}{}:
	default:
	}
}

// Cycle lists the libraries, updates the pending items and announces those that are ready.
func (w *Watcher) Cycle(ctx context.Context) error {
	w.init()
	now := w.Now()
	mid := w.srv.MachineID
	sections, err := w.API.Sections(ctx)
	if err != nil {
		return err
	}
	w.cycle++
	listed := map[string]bool{}  // libraries listed without error in this cycle
	present := map[string]bool{} // libraries still watched
	returned := map[string][]returnedItem{}
	var errs []error
	for _, s := range sections {
		types := TypesFor(s.Type)
		if len(types) == 0 || !w.Server.WatchesLibrary(s.Title) {
			continue
		}
		present[s.Key] = true
		from, known := w.Store.Watermark(mid, s.Key)
		baseline := false
		switch {
		case w.Since > 0:
			// backfill: everything added since then that was not announced yet
			back := now.Add(-w.Since)
			if known && from.Add(-overlap).Before(back) {
				back = from.Add(-overlap)
			}
			from = back
		case !known:
			// library seen for the first time: what is there now is not news
			baseline = true
			from = now.Add(-overlap)
			w.Store.SetWatermark(mid, s.Key, now)
			w.Log.Info("new library, starting from now", "library", s.Title)
		default:
			from = from.Add(-overlap)
		}
		ok := true
		for _, typ := range types {
			items, err := w.API.Added(ctx, s.Key, typ, from)
			if err != nil {
				errs = append(errs, err)
				ok = false
				continue
			}
			for _, m := range items {
				rk := string(m.RatingKey)
				added := time.Unix(m.AddedAt, 0)
				returned[s.Key] = append(returned[s.Key], returnedItem{rk, added})
				if w.Store.Seen(mid, rk) {
					continue
				}
				if baseline {
					w.Store.MarkSeen(mid, rk, added)
					continue
				}
				it := ToItem(w.srv, s.Title, m)
				if p := w.pending[rk]; p != nil {
					p.item, p.listed = it, w.cycle
					continue
				}
				w.pending[rk] = &pending{item: it, section: s.Key, firstSeen: now, listed: w.cycle}
				w.Log.Debug("new item", "library", s.Title, "type", it.Type, "title", label(it), "rating_key", rk)
			}
		}
		if ok {
			listed[s.Key] = true
		}
	}
	for rk, p := range w.pending {
		if !present[p.section] || (listed[p.section] && p.listed != w.cycle) {
			w.Log.Debug("pending item gone", "title", label(p.item), "rating_key", rk)
			delete(w.pending, rk)
		}
	}

	w.announce(ctx, now)

	for key, items := range returned {
		if !listed[key] {
			continue
		}
		wm, _ := w.Store.Watermark(mid, key)
		for _, r := range items {
			if r.addedAt.After(wm) && w.Store.Seen(mid, r.rk) {
				wm = r.addedAt
			}
		}
		for _, p := range w.pending {
			if p.section == key && p.item.AddedAt.Before(wm) {
				wm = p.item.AddedAt
			}
		}
		w.Store.SetWatermark(mid, key, wm)
	}
	w.Metrics.Set("plexbell_pending_items", "Items waiting for metadata or grouping.", float64(len(w.pending)), "server", w.srv.Name)
	if len(errs) == 0 {
		w.Store.SetLastPoll(mid, w.srv.Name, now)
		w.Metrics.Set("plexbell_last_poll_timestamp_seconds", "Last successful poll of a Plex server.", float64(now.Unix()), "server", w.srv.Name)
	}
	w.Store.Prune(now)
	if err := w.Store.Save(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

type returnedItem struct {
	rk      string
	addedAt time.Time
}

// announce builds and dispatches the groups of pending items that are ready.
func (w *Watcher) announce(ctx context.Context, now time.Time) {
	groups := map[string][]*pending{}
	for rk, p := range w.pending {
		key := p.item.Type + ":" + rk
		if p.item.Type == "episode" && p.item.ShowKey != "" {
			key = "show:" + p.item.ShowKey
		}
		groups[key] = append(groups[key], p)
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	window, wait := w.Grouping.Window.D(), w.Grouping.MetadataWait.D()
	enr := Enricher{API: w.API, Log: w.Log}
	var anns []model.Announcement
	for _, k := range keys {
		g := groups[k]
		oldest, newest := g[0].firstSeen, g[0].firstSeen
		ready := true
		for _, p := range g {
			if p.firstSeen.Before(oldest) {
				oldest = p.firstSeen
			}
			if p.firstSeen.After(newest) {
				newest = p.firstSeen
			}
			if !Complete(p.item) && now.Sub(p.firstSeen) < wait {
				ready = false
			}
		}
		quiet := now.Sub(newest) >= window
		forced := now.Sub(oldest) >= wait+window
		if (!ready || !quiet) && !forced {
			continue
		}
		items := make([]model.Item, 0, len(g))
		for _, p := range g {
			items = append(items, p.item)
		}
		SortEpisodes(items)
		fresh := w.claim(items, now)
		for _, it := range items {
			w.Store.MarkSeen(w.srv.MachineID, it.RatingKey, it.AddedAt)
			delete(w.pending, it.RatingKey)
		}
		if len(fresh) == 0 {
			w.Log.Info("already announced (other server)", "title", label(items[0]), "items", len(items))
			continue
		}
		for _, a := range enr.Build(ctx, fresh) {
			w.Metrics.Add("plexbell_announcements_total", "Announcements built, by kind.", 1, "server", w.srv.Name, "kind", string(a.Kind))
			anns = append(anns, a)
		}
	}
	if len(anns) > 0 {
		w.Dispatcher.Dispatch(ctx, anns)
	}
}

// claim keeps the items not announced yet by any server (when deduplication is on).
func (w *Watcher) claim(items []model.Item, now time.Time) []model.Item {
	if !w.Grouping.Dedupe() {
		return items
	}
	keys := make([]string, len(items))
	for i, it := range items {
		keys[i] = it.DedupeKey()
	}
	ok := w.Store.Claim(keys, now)
	var out []model.Item
	for i, it := range items {
		if ok[i] {
			out = append(out, it)
		}
	}
	return out
}

func label(it model.Item) string {
	switch it.Type {
	case "episode":
		return it.Show + " S" + strconv.Itoa(it.Season) + "E" + strconv.Itoa(it.Episode) + " " + it.Title
	case "album":
		return it.Artist + " - " + it.Title
	}
	return it.Title
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
