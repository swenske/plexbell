package plex

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func server(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New(srv.URL, "tok", Options{Timeout: 5 * time.Second, Version: "test"})
}

func TestIdentitySectionsAndHeaders(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Plex-Token") != "tok" || r.Header.Get("X-Plex-Product") != "plexbell" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if strings.Contains(r.URL.RawQuery, "tok") {
			t.Errorf("token leaked in the query: %s", r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(`{"MediaContainer":{"friendlyName":"home","machineIdentifier":"abc","version":"1.43"}}`))
		case "/library/sections":
			_, _ = w.Write(fixture(t, "sections.json"))
		default:
			http.NotFound(w, r)
		}
	})
	id, err := c.Identity(context.Background())
	if err != nil || id.MachineID != "abc" || id.Name != "home" {
		t.Fatalf("identity %+v %v", id, err)
	}
	secs, err := c.Sections(context.Background())
	if err != nil || len(secs) != 6 {
		t.Fatalf("sections %d %v", len(secs), err)
	}
	if secs[0].Key == "" || secs[0].Title == "" || secs[0].Type == "" {
		t.Errorf("section %+v", secs[0])
	}
}

func TestAddedQueryAndPaging(t *testing.T) {
	calls := 0
	since := time.Unix(1700000000, 0)
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		q := r.URL.RawQuery
		if !strings.Contains(q, "addedAt>>=1700000000") || !strings.Contains(q, "type=4") || !strings.Contains(q, "sort=addedAt:desc") {
			t.Errorf("query %s", q)
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(q, "X-Plex-Container-Start=0&") {
			// a full page: the client must ask for the next one
			var b strings.Builder
			b.WriteString(`{"MediaContainer":{"Metadata":[`)
			for i := range pageSize {
				if i > 0 {
					b.WriteString(",")
				}
				b.WriteString(`{"ratingKey":"1","type":"episode"}`)
			}
			b.WriteString(`]}}`)
			_, _ = w.Write([]byte(b.String()))
			return
		}
		_, _ = w.Write(fixture(t, "episodes.json"))
	})
	items, err := c.Added(context.Background(), "5", TypeEpisode, since)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || len(items) != pageSize+3 {
		t.Fatalf("calls %d items %d", calls, len(items))
	}
	ep := items[pageSize]
	if ep.Type != "episode" || ep.GrandparentTitle == "" || ep.ParentIndex == 0 || ep.Index == 0 || ep.AddedAt == 0 {
		t.Errorf("episode %+v", ep)
	}
}

func TestMetadataDetailWithRatingList(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(fixture(t, "movie_detail.json"))
	})
	m, err := c.Metadata(context.Background(), "48667")
	if err != nil {
		t.Fatal(err) // the detail view has "Rating": [...] next to "rating": 7.9
	}
	if m.Type != "movie" || len(m.GUIDList()) < 2 || len(m.Genres()) == 0 || m.LibraryTitle == "" {
		t.Errorf("movie %+v", m)
	}
	if !strings.HasPrefix(m.GUID, "plex://movie/") || m.AudienceRating == 0 {
		t.Errorf("guid %q rating %v", m.GUID, m.AudienceRating)
	}
}

func TestListingFixtures(t *testing.T) {
	for _, name := range []string{"movies.json", "albums.json"} {
		c := server(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(fixture(t, name))
		})
		items, err := c.Latest(context.Background(), "1", TypeMovie, 5)
		if err != nil || len(items) == 0 {
			t.Fatalf("%s: %d %v", name, len(items), err)
		}
		if items[0].RatingKey == "" || items[0].Thumb == "" {
			t.Errorf("%s: %+v", name, items[0])
		}
	}
}

func TestUnauthorizedAndErrors(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("boom"))
	})
	if _, err := c.Identity(context.Background()); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("err = %v", err)
	}
	_, err := c.Sections(context.Background())
	if err == nil || !strings.Contains(err.Error(), "HTTP 500 boom") {
		t.Errorf("err = %v", err)
	}
}

func TestPhoto(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/photo/:/transcode" || r.URL.Query().Get("url") != "/library/metadata/1/thumb/2" ||
			r.URL.Query().Get("width") != "600" {
			t.Errorf("photo request %s", r.URL)
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte{0xff, 0xd8, 0xff})
	})
	b, ctype, err := c.Photo(context.Background(), "/library/metadata/1/thumb/2", 600, 900)
	if err != nil || ctype != "image/jpeg" || len(b) != 3 {
		t.Fatalf("%v %q %d", err, ctype, len(b))
	}
}

func TestParseEvents(t *testing.T) {
	ev, err := ParseEvents([]byte(`{"NotificationContainer":{"type":"timeline","size":2,"TimelineEntry":[
		{"identifier":"com.plexapp.plugins.library","sectionID":"1","itemID":"42","type":1,"state":5},
		{"identifier":"com.plexapp.plugins.library","sectionID":1,"itemID":43,"type":4,"state":9}]}}`))
	if err != nil || len(ev) != 2 {
		t.Fatalf("%v %v", ev, err)
	}
	if !ev[0].LibraryChange() || ev[1].LibraryChange() || ev[1].SectionID != "1" || ev[1].ItemID != "43" {
		t.Errorf("events %+v", ev)
	}
	ev, _ = ParseEvents([]byte(`{"NotificationContainer":{"type":"activity","ActivityNotification":[
		{"event":"ended","Activity":{"type":"library.update.section","Context":{"librarySectionID":"2"}}}]}}`))
	if len(ev) != 1 || !ev[0].LibraryChange() || ev[0].SectionID != "2" {
		t.Errorf("activity %+v", ev)
	}
	ev, _ = ParseEvents([]byte(`{"NotificationContainer":{"type":"playing","PlaySessionStateNotification":[{}]}}`))
	if len(ev) != 1 || ev[0].LibraryChange() {
		t.Errorf("playing %+v", ev)
	}
}

func TestStr(t *testing.T) {
	var s struct{ A, B, C Str }
	if err := jsonUnmarshal(`{"A":"12","B":34,"C":null}`, &s); err != nil {
		t.Fatal(err)
	}
	if s.A != "12" || s.B != "34" || s.C != "" || s.B.Int() != 34 {
		t.Errorf("%+v", s)
	}
}

func jsonUnmarshal(s string, v any) error { return json.Unmarshal([]byte(s), v) }
