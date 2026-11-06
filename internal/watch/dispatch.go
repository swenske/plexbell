package watch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"gitlab.sw-servers.net/swenske/plexbell/internal/config"
	"gitlab.sw-servers.net/swenske/plexbell/internal/metrics"
	"gitlab.sw-servers.net/swenske/plexbell/internal/model"
	"gitlab.sw-servers.net/swenske/plexbell/internal/notify"
	"gitlab.sw-servers.net/swenske/plexbell/internal/render"
)

// Target is a notifier with its configuration and renderer.
type Target struct {
	Config   config.Notifier
	Notifier notify.Notifier
	Renderer *render.Renderer
}

// Dispatcher routes announcements to the notifiers, turning large batches into digests.
type Dispatcher struct {
	Targets          []Target
	APIs             map[string]API // by server name, for the posters
	MaxNotifications int
	DryRun           io.Writer // when set, messages are printed instead of sent
	Log              *slog.Logger
	Metrics          *metrics.Registry
	Retries          []time.Duration // waits between attempts (default 5s, 30s)

	mu sync.Mutex
}

func (d *Dispatcher) metrics() *metrics.Registry {
	if d.Metrics == nil {
		return metrics.Default
	}
	return d.Metrics
}

// Dispatch sends the announcements of one poll of one server to every notifier that accepts them;
// above MaxNotifications for a notifier, it gets one digest instead.
func (d *Dispatcher) Dispatch(ctx context.Context, anns []model.Announcement) {
	d.mu.Lock()
	defer d.mu.Unlock()
	anns = append([]model.Announcement(nil), anns...)
	sort.SliceStable(anns, func(i, j int) bool {
		ci, cj := categoryOrder[anns[i].Kind.Category()], categoryOrder[anns[j].Kind.Category()]
		if ci != cj {
			return ci < cj
		}
		return anns[i].Primary().AddedAt.Before(anns[j].Primary().AddedAt)
	})
	images := map[string]image{}
	for _, t := range d.Targets {
		var mine []model.Announcement
		for _, a := range anns {
			if t.Config.Accepts(a.Server.Name, a.Library, a.Kind.Category()) {
				mine = append(mine, a)
			}
		}
		if len(mine) == 0 {
			continue
		}
		if d.MaxNotifications > 0 && len(mine) > d.MaxNotifications {
			mine = []model.Announcement{{Kind: model.KindDigest, Server: mine[0].Server, Digest: mine}}
		}
		for _, a := range mine {
			d.Send(ctx, t, a, images)
		}
	}
}

var categoryOrder = map[string]int{"movie": 0, "show": 1, "music": 2}

type image struct {
	data  []byte
	ctype string
}

// Options returns the rendering options of a notifier.
func Options(c config.Notifier) render.Options {
	return render.Options{
		AppLinks:   c.AppLinksEnabled(),
		Summary:    c.SummaryEnabled(),
		SummaryMax: c.SummaryMax,
		Buttons:    c.ButtonsEnabled(),
		Priority:   c.Priority,
		Icon:       c.IconURL(),
	}
}

// Send renders and delivers one announcement to one target (images caches posters by size).
func (d *Dispatcher) Send(ctx context.Context, t Target, a model.Announcement, images map[string]image) bool {
	log := d.Log.With("notifier", t.Config.Name, "kind", string(a.Kind))
	m := t.Renderer.Render(a, Options(t.Config))
	poster := a.Poster(t.Config.EpisodeImage)
	if t.Config.PosterEnabled() && poster != "" {
		key := fmt.Sprintf("%s|%s|%d", a.Server.Name, poster, t.Config.PosterWidth)
		img, ok := images[key]
		if !ok {
			if api := d.APIs[a.Server.Name]; api != nil {
				w := t.Config.PosterWidth
				data, ctype, err := api.Photo(ctx, poster, w, w*3/2)
				if err != nil {
					log.Warn("poster unavailable, sending without it", "err", err)
				}
				img = image{data, ctype}
			}
			if images != nil {
				images[key] = img
			}
		}
		m.Image, m.ImageType = img.data, img.ctype
	}
	if d.DryRun != nil {
		printMessage(d.DryRun, t.Config.Name, m)
		return true
	}
	retries := d.Retries
	if retries == nil {
		retries = []time.Duration{5 * time.Second, 30 * time.Second}
	}
	var err error
	for attempt := 0; ; attempt++ {
		if err = t.Notifier.Send(ctx, m); err == nil {
			break
		}
		if attempt >= len(retries) || !retryable(err) || !sleep(ctx, retries[attempt]) {
			break
		}
		log.Debug("send failed, retrying", "err", err)
	}
	if err != nil {
		d.metrics().Add("plexbell_notifications_total", "Notifications sent, by notifier and result.", 1, "notifier", t.Config.Name, "result", "error")
		log.Error("notification failed", "title", m.Title, "err", err)
		return false
	}
	d.metrics().Add("plexbell_notifications_total", "Notifications sent, by notifier and result.", 1, "notifier", t.Config.Name, "result", "ok")
	log.Info("notification sent", "title", m.Title, "poster", len(m.Image) > 0)
	return true
}

func retryable(err error) bool {
	var he *notify.HTTPError
	if errors.As(err, &he) {
		return he.Status >= 500 || he.Status == http.StatusTooManyRequests
	}
	return true
}

func printMessage(w io.Writer, notifier string, m notify.Message) {
	var b strings.Builder
	fmt.Fprintf(&b, "─── %s · %s [%s] priority %d\n", notifier, m.Title, strings.Join(m.Tags, ","), m.Priority)
	if m.Body != "" {
		b.WriteString(m.Body + "\n")
	}
	fmt.Fprintf(&b, "  click: %s\n", m.Click)
	for _, a := range m.Actions {
		fmt.Fprintf(&b, "  button: %s → %s\n", a.Label, a.URL)
	}
	if len(m.Image) > 0 {
		fmt.Fprintf(&b, "  poster: %s, %d bytes\n", m.ImageType, len(m.Image))
	}
	_, _ = io.WriteString(w, b.String()+"\n")
}
