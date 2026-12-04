// Package config loads and validates the plexbell YAML configuration.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"
)

// Defaults.
const (
	DefaultConfigFile = "/etc/plexbell/config.yaml"
	DefaultStateFile  = "/var/lib/plexbell/state.json"
	DefaultWebURL     = "https://app.plex.tv/desktop"
	DefaultIcon       = "https://gitlab.sw-servers.net/swenske/plexbell/-/raw/main/docs/icon.png"
)

// Config is the whole configuration file.
type Config struct {
	Language     string     `yaml:"language"`
	PollInterval Duration   `yaml:"poll_interval"`
	StateFile    string     `yaml:"state_file"`
	Listen       string     `yaml:"listen"`
	Log          Log        `yaml:"log"`
	Servers      []Server   `yaml:"servers"`
	Grouping     Grouping   `yaml:"grouping"`
	Notifiers    []Notifier `yaml:"notifiers"`
}

// Log configures the logs written to stderr.
type Log struct {
	Format string `yaml:"format"` // text or json
	Level  string `yaml:"level"`  // debug, info, warn, error
}

// Server is one Plex Media Server to watch.
type Server struct {
	Name               string   `yaml:"name"`
	URL                string   `yaml:"url"`
	Token              string   `yaml:"token"`
	TokenFile          string   `yaml:"token_file"`
	Libraries          []string `yaml:"libraries"`
	ExcludeLibraries   []string `yaml:"exclude_libraries"`
	WebURL             string   `yaml:"web_url"`
	Realtime           *bool    `yaml:"realtime"`
	InsecureSkipVerify bool     `yaml:"insecure_skip_verify"`
	Timeout            Duration `yaml:"timeout"`
}

// RealtimeEnabled reports whether the websocket listener is on (default true).
func (s Server) RealtimeEnabled() bool { return s.Realtime == nil || *s.Realtime }

// WatchesLibrary applies the libraries / exclude_libraries filters (case-insensitive titles).
func (s Server) WatchesLibrary(title string) bool {
	if len(s.Libraries) > 0 && !containsFold(s.Libraries, title) {
		return false
	}
	return !containsFold(s.ExcludeLibraries, title)
}

// Grouping tunes when detected items become notifications.
type Grouping struct {
	Window              Duration `yaml:"window"`
	MetadataWait        Duration `yaml:"metadata_wait"`
	MaxNotifications    int      `yaml:"max_notifications"`
	DedupeAcrossServers *bool    `yaml:"dedupe_across_servers"`
}

// Dedupe reports whether the same media found on several servers is announced once (default true).
func (g Grouping) Dedupe() bool { return g.DedupeAcrossServers == nil || *g.DedupeAcrossServers }

// Template overrides the title and/or message of one kind of notification.
type Template struct {
	Title   string `yaml:"title"`
	Message string `yaml:"message"`
}

// Notifier is one notification target.
type Notifier struct {
	Name         string              `yaml:"name"`
	Type         string              `yaml:"type"`
	URL          string              `yaml:"url"`
	Topic        string              `yaml:"topic"`
	Token        string              `yaml:"token"`
	TokenFile    string              `yaml:"token_file"`
	Username     string              `yaml:"username"`
	Password     string              `yaml:"password"`
	PasswordFile string              `yaml:"password_file"`
	Priority     int                 `yaml:"priority"`
	Poster       *bool               `yaml:"poster"`
	PosterWidth  int                 `yaml:"poster_width"`
	EpisodeImage string              `yaml:"episode_image"`
	Summary      *bool               `yaml:"summary"`
	SummaryMax   int                 `yaml:"summary_max"`
	Buttons      *bool               `yaml:"buttons"`
	AppLinks     *bool               `yaml:"app_links"`
	Icon         string              `yaml:"icon"`
	Servers      []string            `yaml:"servers"`
	Libraries    []string            `yaml:"libraries"`
	Types        []string            `yaml:"types"`
	Templates    map[string]Template `yaml:"templates"`
	Timeout      Duration            `yaml:"timeout"`
}

// PosterEnabled reports whether the poster is attached (default true).
func (n Notifier) PosterEnabled() bool { return n.Poster == nil || *n.Poster }

// SummaryEnabled reports whether the summary is included (default true).
func (n Notifier) SummaryEnabled() bool { return n.Summary == nil || *n.Summary }

// AppLinksEnabled reports whether links go to watch.plex.tv when possible (default true).
func (n Notifier) AppLinksEnabled() bool { return n.AppLinks == nil || *n.AppLinks }

// ButtonsEnabled reports whether action buttons are added (default true).
func (n Notifier) ButtonsEnabled() bool { return n.Buttons == nil || *n.Buttons }

// IconURL is the notification icon, empty when disabled with "none".
func (n Notifier) IconURL() string {
	switch strings.ToLower(n.Icon) {
	case "":
		return DefaultIcon
	case "none", "off", "false":
		return ""
	}
	return n.Icon
}

// Accepts applies the notifier filters to a server name, library title and category (movie, show,
// music). An empty library or category is not filtered (digests).
func (n Notifier) Accepts(server, library, category string) bool {
	if len(n.Servers) > 0 && !containsFold(n.Servers, server) {
		return false
	}
	if library != "" && len(n.Libraries) > 0 && !containsFold(n.Libraries, library) {
		return false
	}
	if category != "" && len(n.Types) > 0 && !containsFold(n.Types, category) {
		return false
	}
	return true
}

// Duration is a time.Duration written as "90s", "5m", "1h30m" in YAML.
type Duration time.Duration

// UnmarshalYAML parses a Go duration string.
func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	var s string
	if err := value.Decode(&s); err != nil {
		return err
	}
	v, err := time.ParseDuration(strings.TrimSpace(s))
	if err != nil {
		return fmt.Errorf("line %d: invalid duration %q (examples: 90s, 5m, 1h)", value.Line, s)
	}
	*d = Duration(v)
	return nil
}

// D returns the time.Duration.
func (d Duration) D() time.Duration { return time.Duration(d) }

var (
	categories = []string{"movie", "show", "music"}
	kinds      = []string{"movie", "episode", "season", "show", "album", "digest"}
	envRef     = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)
)

// Load reads, expands, defaults and validates a configuration file.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(raw)
}

// Parse decodes a configuration (unknown keys are errors), resolves ${VAR} and *_file secrets, applies
// the defaults and validates the result.
func Parse(raw []byte) (*Config, error) {
	var c Config
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("config: %w", err)
	}
	if err := c.resolve(); err != nil {
		return nil, err
	}
	c.defaults()
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// expand replaces ${VAR} with the environment variable; a missing variable is an error.
func expand(field, s string) (string, error) {
	var missing []string
	out := envRef.ReplaceAllStringFunc(s, func(m string) string {
		name := envRef.FindStringSubmatch(m)[1]
		v, ok := os.LookupEnv(name)
		if !ok {
			missing = append(missing, name)
		}
		return v
	})
	if len(missing) > 0 {
		return "", fmt.Errorf("config: %s uses undefined environment variable %s", field, strings.Join(missing, ", "))
	}
	return out, nil
}

func secret(field, value, file string) (string, error) {
	if file != "" {
		if value != "" {
			return "", fmt.Errorf("config: %s and %s_file are both set", field, field)
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("config: %s_file: %w", field, err)
		}
		return strings.TrimSpace(string(b)), nil
	}
	return value, nil
}

func (c *Config) resolve() error {
	var err error
	ex := func(field string, p *string) {
		if err == nil {
			*p, err = expand(field, *p)
		}
	}
	ex("state_file", &c.StateFile)
	ex("listen", &c.Listen)
	for i := range c.Servers {
		s := &c.Servers[i]
		pre := fmt.Sprintf("servers[%d].", i)
		ex(pre+"url", &s.URL)
		ex(pre+"token", &s.Token)
		ex(pre+"token_file", &s.TokenFile)
		ex(pre+"web_url", &s.WebURL)
		if err == nil {
			s.Token, err = secret(pre+"token", s.Token, s.TokenFile)
		}
	}
	for i := range c.Notifiers {
		n := &c.Notifiers[i]
		pre := fmt.Sprintf("notifiers[%d].", i)
		ex(pre+"url", &n.URL)
		ex(pre+"topic", &n.Topic)
		ex(pre+"token", &n.Token)
		ex(pre+"token_file", &n.TokenFile)
		ex(pre+"username", &n.Username)
		ex(pre+"password", &n.Password)
		ex(pre+"password_file", &n.PasswordFile)
		ex(pre+"icon", &n.Icon)
		if err == nil {
			n.Token, err = secret(pre+"token", n.Token, n.TokenFile)
		}
		if err == nil {
			n.Password, err = secret(pre+"password", n.Password, n.PasswordFile)
		}
	}
	return err
}

func (c *Config) defaults() {
	if c.Language == "" {
		c.Language = "en"
	}
	if c.PollInterval == 0 {
		c.PollInterval = Duration(5 * time.Minute)
	}
	if v := os.Getenv("PLEXBELL_STATE_FILE"); v != "" {
		c.StateFile = v
	}
	if c.StateFile == "" {
		c.StateFile = DefaultStateFile
	}
	if c.Log.Format == "" {
		c.Log.Format = "text"
	}
	if c.Log.Level == "" {
		c.Log.Level = "info"
	}
	if c.Grouping.Window == 0 {
		c.Grouping.Window = Duration(3 * time.Minute)
	}
	if c.Grouping.MetadataWait == 0 {
		c.Grouping.MetadataWait = Duration(15 * time.Minute)
	}
	if c.Grouping.MaxNotifications == 0 {
		c.Grouping.MaxNotifications = 10
	}
	for i := range c.Servers {
		s := &c.Servers[i]
		s.URL = strings.TrimRight(s.URL, "/")
		if s.WebURL == "" {
			s.WebURL = DefaultWebURL
		}
		if s.Timeout == 0 {
			s.Timeout = Duration(30 * time.Second)
		}
	}
	for i := range c.Notifiers {
		n := &c.Notifiers[i]
		if n.Type == "" {
			n.Type = "ntfy"
		}
		n.URL = strings.TrimRight(n.URL, "/")
		if n.Priority == 0 {
			n.Priority = 3
		}
		if n.PosterWidth == 0 {
			n.PosterWidth = 600
		}
		if n.EpisodeImage == "" {
			n.EpisodeImage = "auto"
		}
		if n.SummaryMax == 0 {
			n.SummaryMax = 350
		}
		if n.Timeout == 0 {
			n.Timeout = Duration(30 * time.Second)
		}
	}
}

// Validate reports every problem of the configuration at once.
func (c *Config) Validate() error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	if c.Language != "en" && c.Language != "fr" {
		bad("language: %q is not supported (en, fr)", c.Language)
	}
	if c.PollInterval.D() < 30*time.Second {
		bad("poll_interval: %s is too short (minimum 30s)", c.PollInterval.D())
	}
	if c.Log.Format != "text" && c.Log.Format != "json" {
		bad("log.format: %q (text or json)", c.Log.Format)
	}
	switch c.Log.Level {
	case "debug", "info", "warn", "error":
	default:
		bad("log.level: %q (debug, info, warn, error)", c.Log.Level)
	}
	if c.Grouping.Window.D() < 0 || c.Grouping.MetadataWait.D() < 0 || c.Grouping.MaxNotifications < 1 {
		bad("grouping: window and metadata_wait must be positive, max_notifications at least 1")
	}

	if len(c.Servers) == 0 {
		bad("servers: at least one Plex server is required")
	}
	names := map[string]bool{}
	for i, s := range c.Servers {
		pre := fmt.Sprintf("servers[%d]", i)
		if s.Name == "" {
			bad("%s.name is required", pre)
		} else if names[strings.ToLower(s.Name)] {
			bad("%s.name %q is used twice", pre, s.Name)
		}
		names[strings.ToLower(s.Name)] = true
		if err := checkURL(s.URL); err != nil {
			bad("%s.url: %v", pre, err)
		}
		if s.Token == "" {
			bad("%s: token or token_file is required", pre)
		}
		if err := checkURL(s.WebURL); err != nil {
			bad("%s.web_url: %v", pre, err)
		}
	}

	if len(c.Notifiers) == 0 {
		bad("notifiers: at least one notifier is required")
	}
	nnames := map[string]bool{}
	for i, n := range c.Notifiers {
		pre := fmt.Sprintf("notifiers[%d]", i)
		if n.Name == "" {
			bad("%s.name is required", pre)
		} else if nnames[strings.ToLower(n.Name)] {
			bad("%s.name %q is used twice", pre, n.Name)
		}
		nnames[strings.ToLower(n.Name)] = true
		if n.Type != "ntfy" {
			bad("%s.type: %q is not supported (ntfy)", pre, n.Type)
			continue
		}
		if err := checkURL(n.URL); err != nil {
			bad("%s.url: %v", pre, err)
		}
		if n.Topic == "" || strings.ContainsAny(n.Topic, "/?# ") {
			bad("%s.topic: a topic name is required (no slash or space)", pre)
		}
		if n.Token != "" && (n.Username != "" || n.Password != "") {
			bad("%s: use either token or username/password", pre)
		}
		if (n.Username == "") != (n.Password == "") {
			bad("%s: username and password go together", pre)
		}
		if n.Priority < 1 || n.Priority > 5 {
			bad("%s.priority: %d (1 to 5)", pre, n.Priority)
		}
		if n.PosterWidth < 100 || n.PosterWidth > 2000 {
			bad("%s.poster_width: %d (100 to 2000)", pre, n.PosterWidth)
		}
		switch n.EpisodeImage {
		case "auto", "show", "episode":
		default:
			bad("%s.episode_image: %q (auto, show, episode)", pre, n.EpisodeImage)
		}
		for _, s := range n.Servers {
			if !names[strings.ToLower(s)] {
				bad("%s.servers: unknown server %q", pre, s)
			}
		}
		for _, t := range n.Types {
			if !containsFold(categories, t) {
				bad("%s.types: %q (movie, show, music)", pre, t)
			}
		}
		for k := range n.Templates {
			if !containsFold(kinds, k) {
				bad("%s.templates: unknown kind %q (%s)", pre, k, strings.Join(kinds, ", "))
			}
		}
		if n.IconURL() != "" {
			if err := checkURL(n.IconURL()); err != nil {
				bad("%s.icon: %v", pre, err)
			}
		}
	}
	return errors.Join(errs...)
}

func checkURL(s string) error {
	if s == "" {
		return errors.New("required")
	}
	u, err := url.Parse(s)
	if err != nil {
		return err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%q is not an http(s) URL", s)
	}
	return nil
}

func containsFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(strings.TrimSpace(v), strings.TrimSpace(s)) {
			return true
		}
	}
	return false
}
