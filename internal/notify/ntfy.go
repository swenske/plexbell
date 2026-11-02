package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// NtfyConfig configures an ntfy notifier.
type NtfyConfig struct {
	Name     string
	URL      string // server, e.g. https://ntfy.sh
	Topic    string
	Token    string
	Username string
	Password string
	Timeout  time.Duration
	Version  string // User-Agent
}

// Ntfy publishes to an ntfy topic: the poster is uploaded as an attachment (PUT with the image as
// body and the text in headers); without image, or when the server refuses attachments, the message
// is published as JSON.
type Ntfy struct {
	c    NtfyConfig
	http *http.Client
}

// NewNtfy returns an ntfy notifier.
func NewNtfy(c NtfyConfig) *Ntfy {
	if c.Timeout == 0 {
		c.Timeout = 30 * time.Second
	}
	c.URL = strings.TrimRight(c.URL, "/")
	return &Ntfy{c: c, http: &http.Client{Timeout: c.Timeout}}
}

// Name is the notifier name from the configuration.
func (n *Ntfy) Name() string { return n.c.Name }

// HTTPError is an error answer of the ntfy server.
type HTTPError struct {
	Status int
	Body   string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("ntfy: HTTP %d %s", e.Status, e.Body)
}

// Send publishes a message.
func (n *Ntfy) Send(ctx context.Context, m Message) error {
	if len(m.Image) > 0 {
		err := n.put(ctx, m)
		var he *HTTPError
		if err == nil || !errors.As(err, &he) {
			return err
		}
		switch he.Status {
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusTooManyRequests:
			return err
		}
		if he.Status >= 500 {
			return err
		}
		// attachments disabled or too large on this server: publish without the image
	}
	return n.post(ctx, m)
}

func (n *Ntfy) auth(h http.Header) {
	switch {
	case n.c.Token != "":
		h.Set("Authorization", "Bearer "+n.c.Token)
	case n.c.Username != "":
		req := http.Request{Header: h}
		req.SetBasicAuth(n.c.Username, n.c.Password)
	}
	ua := "plexbell"
	if n.c.Version != "" {
		ua += "/" + n.c.Version
	}
	h.Set("User-Agent", ua)
}

type jsonAction struct {
	Action string `json:"action"`
	Label  string `json:"label"`
	URL    string `json:"url"`
}

func actions(list []Action) []jsonAction {
	out := make([]jsonAction, 0, len(list))
	for _, a := range list {
		if len(out) == 3 { // ntfy's limit
			break
		}
		out = append(out, jsonAction{Action: "view", Label: a.Label, URL: a.URL})
	}
	return out
}

// header encodes a value for an HTTP header: as-is when it is printable ASCII, else as RFC 2047
// encoded words, which ntfy decodes.
func header(v string) string {
	return mime.BEncoding.Encode("utf-8", v)
}

func (n *Ntfy) put(ctx context.Context, m Message) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, n.c.URL+"/"+n.c.Topic, bytes.NewReader(m.Image))
	if err != nil {
		return err
	}
	h := req.Header
	n.auth(h)
	ext := "jpg"
	if strings.Contains(m.ImageType, "png") {
		ext = "png"
	}
	h.Set("X-Filename", "poster."+ext)
	if m.Title != "" {
		h.Set("X-Title", header(m.Title))
	}
	if m.Body != "" {
		h.Set("X-Message", header(m.Body))
	}
	if len(m.Tags) > 0 {
		h.Set("X-Tags", header(strings.Join(m.Tags, ",")))
	}
	if m.Priority != 0 {
		h.Set("X-Priority", strconv.Itoa(m.Priority))
	}
	if m.Click != "" {
		h.Set("X-Click", m.Click)
	}
	if m.Icon != "" {
		h.Set("X-Icon", m.Icon)
	}
	if len(m.Actions) > 0 {
		raw, err := json.Marshal(actions(m.Actions))
		if err != nil {
			return err
		}
		h.Set("X-Actions", header(string(raw)))
	}
	return n.do(req)
}

func (n *Ntfy) post(ctx context.Context, m Message) error {
	body := map[string]any{"topic": n.c.Topic}
	if m.Title != "" {
		body["title"] = m.Title
	}
	if m.Body != "" {
		body["message"] = m.Body
	}
	if len(m.Tags) > 0 {
		body["tags"] = m.Tags
	}
	if m.Priority != 0 {
		body["priority"] = m.Priority
	}
	if m.Click != "" {
		body["click"] = m.Click
	}
	if m.Icon != "" {
		body["icon"] = m.Icon
	}
	if len(m.Actions) > 0 {
		body["actions"] = actions(m.Actions)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.c.URL+"/", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	n.auth(req.Header)
	req.Header.Set("Content-Type", "application/json")
	return n.do(req)
}

func (n *Ntfy) do(req *http.Request) error {
	resp, err := n.http.Do(req)
	if err != nil {
		return fmt.Errorf("ntfy: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		return &HTTPError{Status: resp.StatusCode, Body: strings.TrimSpace(string(body))}
	}
	return nil
}

// Check verifies the credentials against the account API (nothing is published).
func (n *Ntfy) Check(ctx context.Context) error {
	if n.c.Token == "" && n.c.Username == "" {
		return nil // anonymous: nothing to check without publishing
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, n.c.URL+"/v1/account", nil)
	if err != nil {
		return err
	}
	n.auth(req.Header)
	err = n.do(req)
	var he *HTTPError
	if errors.As(err, &he) && he.Status == http.StatusNotFound {
		return nil // server without the account API (old version or no auth)
	}
	return err
}
