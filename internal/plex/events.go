package plex

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/coder/websocket"
)

// Event is one notification of the server's websocket, reduced to what plexbell uses.
type Event struct {
	Kind          string // timeline, activity, ...
	SectionID     string
	ItemID        string
	Type          int    // metadata type of a timeline entry
	State         int    // timeline state: 0 created, 5 done, 9 deleted...
	ActivityType  string // library.update.section, library.refresh.items...
	ActivityEvent string // started, updated, ended
}

// LibraryChange reports whether the event may mean new items in a library.
func (e Event) LibraryChange() bool {
	switch e.Kind {
	case "timeline":
		switch e.Type {
		case TypeMovie, TypeShow, TypeSeason, TypeEpisode, TypeArtist, TypeAlbum, TypeTrack:
			return e.State != 9 // deleted
		}
	case "activity":
		return e.ActivityEvent == "ended" && strings.HasPrefix(e.ActivityType, "library.")
	}
	return false
}

type notification struct {
	NotificationContainer struct {
		Type          string `json:"type"`
		TimelineEntry []struct {
			Identifier string `json:"identifier"`
			SectionID  Str    `json:"sectionID"`
			ItemID     Str    `json:"itemID"`
			Type       int    `json:"type"`
			State      int    `json:"state"`
		} `json:"TimelineEntry"`
		ActivityNotification []struct {
			Event    string `json:"event"`
			Activity struct {
				Type    string `json:"type"`
				Context struct {
					LibrarySectionID Str `json:"librarySectionID"`
				} `json:"Context"`
			} `json:"Activity"`
		} `json:"ActivityNotification"`
	} `json:"NotificationContainer"`
}

// ParseEvents decodes one websocket message.
func ParseEvents(msg []byte) ([]Event, error) {
	var n notification
	if err := json.Unmarshal(msg, &n); err != nil {
		return nil, err
	}
	nc := n.NotificationContainer
	var out []Event
	for _, t := range nc.TimelineEntry {
		if t.Identifier != "" && t.Identifier != "com.plexapp.plugins.library" {
			continue
		}
		out = append(out, Event{Kind: "timeline", SectionID: string(t.SectionID), ItemID: string(t.ItemID), Type: t.Type, State: t.State})
	}
	for _, a := range nc.ActivityNotification {
		out = append(out, Event{
			Kind: "activity", SectionID: string(a.Activity.Context.LibrarySectionID),
			ActivityType: a.Activity.Type, ActivityEvent: a.Event,
		})
	}
	if len(out) == 0 && nc.Type != "" {
		out = append(out, Event{Kind: nc.Type})
	}
	return out, nil
}

// Events connects to the server's notification websocket and calls fn for each event until the
// connection fails or ctx is cancelled. onConnect is called once the connection is up.
func (c *Client) Events(ctx context.Context, onConnect func(), fn func(Event)) error {
	u := c.base + "/:/websockets/notifications"
	switch {
	case strings.HasPrefix(u, "https://"):
		u = "wss://" + strings.TrimPrefix(u, "https://")
	case strings.HasPrefix(u, "http://"):
		u = "ws://" + strings.TrimPrefix(u, "http://")
	}
	h := http.Header{}
	c.headers(h)
	// the HTTP client's overall timeout would cut the long-lived connection: dial with a copy without it
	hc := *c.http
	hc.Timeout = 0
	conn, resp, err := websocket.Dial(ctx, u, &websocket.DialOptions{HTTPHeader: h, HTTPClient: &hc})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return ErrUnauthorized
		}
		return fmt.Errorf("websocket: %w", err)
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(4 << 20)
	if onConnect != nil {
		onConnect()
	}
	for {
		_, msg, err := conn.Read(ctx)
		if err != nil {
			return fmt.Errorf("websocket: %w", err)
		}
		events, err := ParseEvents(msg)
		if err != nil {
			continue // a message of another shape: not ours to understand
		}
		for _, e := range events {
			fn(e)
		}
	}
}
