package notify

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"testing"
)

type received struct {
	method, path string
	header       http.Header
	body         []byte
}

func ntfyServer(t *testing.T, handler func(r received) int) (*Ntfy, *[]received) {
	t.Helper()
	var got []received
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rec := received{r.Method, r.URL.Path, r.Header.Clone(), body}
		got = append(got, rec)
		status := handler(rec)
		w.WriteHeader(status)
		if status >= 400 {
			_, _ = w.Write([]byte(`{"code":40014,"http":400,"error":"invalid request: attachments not allowed"}`))
		}
	}))
	t.Cleanup(srv.Close)
	return NewNtfy(NtfyConfig{Name: "me", URL: srv.URL + "/", Topic: "plex", Token: "tk_1", Version: "1.0.0"}), &got
}

func decode(t *testing.T, v string) string {
	t.Helper()
	s, err := new(mime.WordDecoder).DecodeHeader(v)
	if err != nil {
		t.Fatalf("decode %q: %v", v, err)
	}
	return s
}

var msg = Message{
	Title: "Dune : Deuxième partie (2024)", Body: "Science-fiction · 2 h 46\nNouveau dans Films\n\nRésumé…",
	Tags: []string{"movie_camera"}, Priority: 4, Click: "https://app.plex.tv/desktop/#!/server/m/details?key=%2Flibrary%2Fmetadata%2F42",
	Actions: []Action{{"Ouvrir dans Plex", "https://app.plex.tv/x"}, {"IMDb", "https://imdb/x"}, {"TMDB", "https://tmdb/x"}, {"Extra", "https://x"}},
	Icon:    "https://x/icon.png",
}

func TestPutWithPoster(t *testing.T) {
	n, got := ntfyServer(t, func(received) int { return 200 })
	m := msg
	m.Image, m.ImageType = []byte{0xff, 0xd8}, "image/jpeg"
	if err := n.Send(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	r := (*got)[0]
	if r.method != http.MethodPut || r.path != "/plex" || string(r.body) != "\xff\xd8" {
		t.Fatalf("request %s %s %q", r.method, r.path, r.body)
	}
	h := r.header
	if h.Get("Authorization") != "Bearer tk_1" || h.Get("X-Filename") != "poster.jpg" || h.Get("X-Priority") != "4" ||
		h.Get("User-Agent") != "plexbell/1.0.0" || h.Get("X-Click") != m.Click || h.Get("X-Icon") != m.Icon {
		t.Errorf("headers %v", h)
	}
	if decode(t, h.Get("X-Title")) != m.Title || decode(t, h.Get("X-Message")) != m.Body || decode(t, h.Get("X-Tags")) != "movie_camera" {
		t.Errorf("text headers %q / %q", decode(t, h.Get("X-Title")), decode(t, h.Get("X-Message")))
	}
	var acts []jsonAction
	if err := json.Unmarshal([]byte(decode(t, h.Get("X-Actions"))), &acts); err != nil || len(acts) != 3 || acts[0].Label != "Ouvrir dans Plex" || acts[0].Action != "view" {
		t.Errorf("actions %v %v", acts, err)
	}
}

func TestJSONWithoutPoster(t *testing.T) {
	n, got := ntfyServer(t, func(received) int { return 200 })
	if err := n.Send(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	r := (*got)[0]
	if r.method != http.MethodPost || r.path != "/" || r.header.Get("Content-Type") != "application/json" {
		t.Fatalf("request %s %s", r.method, r.path)
	}
	var body map[string]any
	if err := json.Unmarshal(r.body, &body); err != nil {
		t.Fatal(err)
	}
	if body["topic"] != "plex" || body["title"] != msg.Title || body["message"] != msg.Body || body["priority"] != float64(4) ||
		len(body["actions"].([]any)) != 3 || body["click"] != msg.Click {
		t.Errorf("body %v", body)
	}
}

func TestFallbackWhenAttachmentsRefused(t *testing.T) {
	n, got := ntfyServer(t, func(r received) int {
		if r.method == http.MethodPut {
			return 400
		}
		return 200
	})
	m := msg
	m.Image = []byte{1}
	if err := n.Send(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if len(*got) != 2 || (*got)[1].method != http.MethodPost {
		t.Errorf("no JSON fallback: %d requests", len(*got))
	}
}

func TestNoFallbackOnForbidden(t *testing.T) {
	n, got := ntfyServer(t, func(received) int { return 403 })
	m := msg
	m.Image = []byte{1}
	err := n.Send(context.Background(), m)
	var he *HTTPError
	if !errors.As(err, &he) || he.Status != 403 || len(*got) != 1 {
		t.Errorf("err %v requests %d", err, len(*got))
	}
}

func TestBasicAuthAndCheck(t *testing.T) {
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		if r.URL.Path == "/v1/account" && auth != "Basic dTpw" {
			w.WriteHeader(401)
		}
	}))
	defer srv.Close()
	n := NewNtfy(NtfyConfig{URL: srv.URL, Topic: "t", Username: "u", Password: "p"})
	if err := n.Check(context.Background()); err != nil || auth != "Basic dTpw" {
		t.Errorf("check %v auth %q", err, auth)
	}
	bad := NewNtfy(NtfyConfig{URL: srv.URL, Topic: "t", Token: "wrong"})
	if err := bad.Check(context.Background()); err == nil {
		t.Error("bad token accepted")
	}
	anon := NewNtfy(NtfyConfig{URL: srv.URL, Topic: "t"})
	if err := anon.Check(context.Background()); err != nil {
		t.Errorf("anonymous check %v", err)
	}
}
