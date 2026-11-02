// Package plex is a small client for the Plex Media Server HTTP and websocket APIs.
package plex

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Metadata types of the /library/sections/{key}/all?type= filter.
const (
	TypeMovie   = 1
	TypeShow    = 2
	TypeSeason  = 3
	TypeEpisode = 4
	TypeArtist  = 8
	TypeAlbum   = 9
	TypeTrack   = 10
)

const (
	pageSize = 100
	maxItems = 5000 // safety net for a listing
)

// ErrUnauthorized is returned when the server refuses the token.
var ErrUnauthorized = errors.New("unauthorized: check the Plex token")

// Client talks to one Plex Media Server.
type Client struct {
	base    string
	token   string
	version string
	http    *http.Client
}

// Options configure a Client.
type Options struct {
	Timeout            time.Duration
	InsecureSkipVerify bool
	Version            string // reported as X-Plex-Version
}

// New returns a client for the server at baseURL (http://host:32400).
func New(baseURL, token string, o Options) *Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if o.InsecureSkipVerify {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // opt-in for self-signed servers
	}
	if o.Timeout == 0 {
		o.Timeout = 30 * time.Second
	}
	if o.Version == "" {
		o.Version = "dev"
	}
	return &Client{
		base:    strings.TrimRight(baseURL, "/"),
		token:   token,
		version: o.Version,
		http:    &http.Client{Transport: tr, Timeout: o.Timeout},
	}
}

func (c *Client) headers(h http.Header) {
	h.Set("X-Plex-Token", c.token)
	h.Set("X-Plex-Product", "plexbell")
	h.Set("X-Plex-Version", c.version)
	h.Set("X-Plex-Client-Identifier", "plexbell")
	h.Set("X-Plex-Device-Name", "plexbell")
}

// get fetches path (with its raw query) and returns the body.
func (c *Client) get(ctx context.Context, path string, accept string) ([]byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, nil, err
	}
	c.headers(req.Header)
	req.Header.Set("Accept", accept)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("GET %s: %w", stripQuery(path), err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, nil, fmt.Errorf("GET %s: %w", stripQuery(path), err)
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, nil, ErrUnauthorized
	case resp.StatusCode >= 400:
		return nil, nil, fmt.Errorf("GET %s: HTTP %d %s", stripQuery(path), resp.StatusCode, snippet(body))
	}
	return body, resp.Header, nil
}

func (c *Client) container(ctx context.Context, path string) (*Container, error) {
	body, _, err := c.get(ctx, path, "application/json")
	if err != nil {
		return nil, err
	}
	var r struct {
		MediaContainer Container `json:"MediaContainer"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("GET %s: unexpected answer (not a Plex server?): %w", stripQuery(path), err)
	}
	return &r.MediaContainer, nil
}

// Identity returns the server's name, machine identifier and version.
func (c *Client) Identity(ctx context.Context) (Identity, error) {
	mc, err := c.container(ctx, "/")
	if err != nil {
		return Identity{}, err
	}
	if mc.MachineIdentifier == "" {
		return Identity{}, errors.New("unexpected answer from / (not a Plex server?)")
	}
	return Identity{Name: mc.FriendlyName, MachineID: mc.MachineIdentifier, Version: mc.Version}, nil
}

// Sections lists the libraries.
func (c *Client) Sections(ctx context.Context) ([]Section, error) {
	mc, err := c.container(ctx, "/library/sections")
	if err != nil {
		return nil, err
	}
	return mc.Directory, nil
}

// Added lists the items of one type added to a library at or after since, newest first.
func (c *Client) Added(ctx context.Context, sectionKey string, typ int, since time.Time) ([]Metadata, error) {
	q := fmt.Sprintf("type=%d&sort=addedAt:desc&includeGuids=1&addedAt>>=%d", typ, since.Unix())
	return c.list(ctx, "/library/sections/"+url.PathEscape(sectionKey)+"/all", q, maxItems)
}

// Latest lists the n most recently added items of one type in a library.
func (c *Client) Latest(ctx context.Context, sectionKey string, typ, n int) ([]Metadata, error) {
	q := fmt.Sprintf("type=%d&sort=addedAt:desc&includeGuids=1", typ)
	return c.list(ctx, "/library/sections/"+url.PathEscape(sectionKey)+"/all", q, n)
}

func (c *Client) list(ctx context.Context, path, query string, limit int) ([]Metadata, error) {
	var out []Metadata
	for start := 0; start < limit; start += pageSize {
		size := min(pageSize, limit-start)
		mc, err := c.container(ctx, fmt.Sprintf("%s?%s&X-Plex-Container-Start=%d&X-Plex-Container-Size=%d", path, query, start, size))
		if err != nil {
			return nil, err
		}
		out = append(out, mc.Metadata...)
		if len(mc.Metadata) < size {
			break
		}
	}
	return out, nil
}

// Metadata returns one item with its GUIDs.
func (c *Client) Metadata(ctx context.Context, ratingKey string) (*Metadata, error) {
	mc, err := c.container(ctx, "/library/metadata/"+url.PathEscape(ratingKey)+"?includeGuids=1")
	if err != nil {
		return nil, err
	}
	if len(mc.Metadata) == 0 {
		return nil, fmt.Errorf("item %s not found", ratingKey)
	}
	m := mc.Metadata[0]
	if m.LibraryTitle == "" {
		m.LibraryTitle = mc.LibrarySectionTitle
	}
	return &m, nil
}

// Children returns the direct children of an item (the tracks of an album, the seasons of a show).
func (c *Client) Children(ctx context.Context, ratingKey string) ([]Metadata, error) {
	mc, err := c.container(ctx, "/library/metadata/"+url.PathEscape(ratingKey)+"/children?includeGuids=1")
	if err != nil {
		return nil, err
	}
	return mc.Metadata, nil
}

// Leaves returns every episode of a show or season.
func (c *Client) Leaves(ctx context.Context, ratingKey string) ([]Metadata, error) {
	mc, err := c.container(ctx, "/library/metadata/"+url.PathEscape(ratingKey)+"/allLeaves?includeGuids=1")
	if err != nil {
		return nil, err
	}
	for i := range mc.Metadata {
		if mc.Metadata[i].LibraryTitle == "" {
			mc.Metadata[i].LibraryTitle = mc.LibrarySectionTitle
		}
	}
	return mc.Metadata, nil
}

// Photo returns an image of the server (a thumb path) resized by Plex to fit width x height.
func (c *Client) Photo(ctx context.Context, path string, width, height int) ([]byte, string, error) {
	q := url.Values{}
	q.Set("width", strconv.Itoa(width))
	q.Set("height", strconv.Itoa(height))
	q.Set("upscale", "1")
	q.Set("url", path)
	body, h, err := c.get(ctx, "/photo/:/transcode?"+q.Encode(), "image/jpeg,image/png,image/*")
	if err != nil {
		return nil, "", err
	}
	ctype := h.Get("Content-Type")
	if !strings.HasPrefix(ctype, "image/") || len(body) == 0 {
		return nil, "", fmt.Errorf("photo %s: not an image (%s)", path, ctype)
	}
	return body, ctype, nil
}

func stripQuery(path string) string {
	if i := strings.IndexByte(path, '?'); i >= 0 {
		return path[:i]
	}
	return path
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}
