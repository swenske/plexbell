package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseDefaultsAndSecrets(t *testing.T) {
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "plex.token")
	if err := os.WriteFile(tokenFile, []byte("secret-plex\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NTFY_TOKEN", "tk_abc")
	t.Setenv("PLEXBELL_STATE_FILE", "")
	c, err := Parse([]byte(`
language: fr
servers:
  - name: home
    url: http://plex.lan:32400/
    token_file: ` + tokenFile + `
    exclude_libraries: [YouTube]
notifiers:
  - name: me
    url: https://ntfy.example.net/
    topic: plex
    token: ${NTFY_TOKEN}
    types: [movie, show]
`))
	if err != nil {
		t.Fatal(err)
	}
	s := c.Servers[0]
	if s.Token != "secret-plex" || s.URL != "http://plex.lan:32400" || s.WebURL != DefaultWebURL {
		t.Errorf("server = %+v", s)
	}
	if !s.RealtimeEnabled() || s.WatchesLibrary("youtube") || !s.WatchesLibrary("Films") {
		t.Errorf("server filters wrong")
	}
	n := c.Notifiers[0]
	if n.Token != "tk_abc" || n.Type != "ntfy" || n.URL != "https://ntfy.example.net" || n.Priority != 3 {
		t.Errorf("notifier = %+v", n)
	}
	if !n.PosterEnabled() || !n.SummaryEnabled() || !n.ButtonsEnabled() || n.IconURL() != DefaultIcon || n.EpisodeImage != "auto" {
		t.Errorf("notifier defaults wrong")
	}
	if c.PollInterval.D() != 5*time.Minute || c.Grouping.Window.D() != 3*time.Minute ||
		c.Grouping.MetadataWait.D() != 15*time.Minute || c.Grouping.MaxNotifications != 10 || !c.Grouping.Dedupe() {
		t.Errorf("grouping defaults = %+v, poll %s", c.Grouping, c.PollInterval.D())
	}
	if c.StateFile != DefaultStateFile || c.Language != "fr" {
		t.Errorf("state %q language %q", c.StateFile, c.Language)
	}
	if !n.Accepts("home", "Films", "movie") || n.Accepts("home", "Musique", "music") || !n.Accepts("home", "", "") {
		t.Errorf("Accepts filters wrong")
	}
}

func TestParseErrors(t *testing.T) {
	cases := map[string]struct {
		yaml string
		want []string
	}{
		"unknown key": {`servers: []
colour: blue`, []string{"colour"}},
		"empty": {``, []string{"at least one Plex server", "at least one notifier"}},
		"missing env": {`
servers: [{name: a, url: "http://x:32400", token: "${NOPE_UNSET_VAR}"}]
notifiers: [{name: n, url: "https://ntfy.sh", topic: t}]`, []string{"NOPE_UNSET_VAR"}},
		"many problems": {`
language: de
poll_interval: 5s
servers:
  - {name: a, url: "ftp://x", token: t}
  - {name: A, url: "http://x:32400"}
notifiers:
  - {name: n, url: "https://ntfy.sh", topic: "a/b", priority: 9, types: [films], servers: [zzz], templates: {film: {title: x}}, episode_image: still}
  - {name: m, type: gotify, url: "https://g"}`, []string{
			`language: "de"`, "poll_interval", "servers[0].url", `"A" is used twice`, "servers[1]: token",
			"topic", "priority", "types", "unknown server", "unknown kind", `"gotify"`, "episode_image",
		}},
		"bad duration": {`poll_interval: soon`, []string{"invalid duration"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatal("no error")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not mention %q", err, w)
				}
			}
		})
	}
}

func TestSecretFileAndValueConflict(t *testing.T) {
	_, err := Parse([]byte(`
servers: [{name: a, url: "http://x:32400", token: t, token_file: /nonexistent}]
notifiers: [{name: n, url: "https://ntfy.sh", topic: t}]`))
	if err == nil || !strings.Contains(err.Error(), "both set") {
		t.Fatalf("err = %v", err)
	}
}

func TestIconNone(t *testing.T) {
	if (Notifier{Icon: "none"}).IconURL() != "" {
		t.Error("icon none should disable the icon")
	}
	if (Notifier{Icon: "https://x/i.png"}).IconURL() != "https://x/i.png" {
		t.Error("custom icon lost")
	}
}
