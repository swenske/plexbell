// Command plexbell watches Plex Media Servers and notifies about new movies, episodes and albums.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata" // TZ works in images without zoneinfo

	"gitlab.sw-servers.net/swenske/plexbell/internal/config"
	"gitlab.sw-servers.net/swenske/plexbell/internal/httpd"
	"gitlab.sw-servers.net/swenske/plexbell/internal/metrics"
	"gitlab.sw-servers.net/swenske/plexbell/internal/notify"
	"gitlab.sw-servers.net/swenske/plexbell/internal/plex"
	"gitlab.sw-servers.net/swenske/plexbell/internal/render"
	"gitlab.sw-servers.net/swenske/plexbell/internal/state"
	"gitlab.sw-servers.net/swenske/plexbell/internal/watch"
)

// version is set at build time (-ldflags "-X main.version=1.2.3").
var version = "dev"

const usage = `plexbell %s - notifications for new items on Plex Media Servers

Usage:
  plexbell [run] [-c FILE] [--dry-run] [--since DURATION] [--once]
  plexbell check [-c FILE]
  plexbell test [-c FILE] [--server NAME] [--notifier NAME] [--library TITLE]
                (--latest movie|episode|season|show|album|digest | --item RATINGKEY) [--dry-run]
  plexbell events [-c FILE] [--server NAME]
  plexbell healthcheck [-c FILE]
  plexbell version

The configuration file defaults to $PLEXBELL_CONFIG, else %s.
Run "plexbell <command> -h" for the options of a command.
`

func main() {
	args := os.Args[1:]
	cmd := "run"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "run":
		err = cmdRun(args)
	case "check":
		err = cmdCheck(args)
	case "test":
		err = cmdTest(args)
	case "events":
		err = cmdEvents(args)
	case "healthcheck":
		err = cmdHealthcheck(args)
	case "version", "--version":
		fmt.Println("plexbell", version)
	case "help", "-h", "--help":
		fmt.Printf(usage, version, config.DefaultConfigFile)
	default:
		fmt.Fprintf(os.Stderr, usage, version, config.DefaultConfigFile)
		os.Exit(2)
	}
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, "plexbell:", err)
		}
		os.Exit(1)
	}
}

func defaultConfigPath() string {
	if v := os.Getenv("PLEXBELL_CONFIG"); v != "" {
		return v
	}
	return config.DefaultConfigFile
}

func newFlags(name string) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	path := fs.String("c", defaultConfigPath(), "configuration file")
	fs.StringVar(path, "config", defaultConfigPath(), "configuration file")
	return fs, path
}

func newLogger(c *config.Config) *slog.Logger {
	var level slog.Level
	_ = level.UnmarshalText([]byte(c.Log.Level))
	opts := &slog.HandlerOptions{Level: level}
	if c.Log.Format == "json" {
		// ECS-like field names, as the other containers of a Filebeat/Elastic setup
		opts.ReplaceAttr = func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) > 0 {
				return a
			}
			switch a.Key {
			case slog.TimeKey:
				a.Key = "@timestamp"
			case slog.LevelKey:
				a.Key = "log.level"
				a.Value = slog.StringValue(strings.ToLower(a.Value.String()))
			case slog.MessageKey:
				a.Key = "message"
			}
			return a
		}
		return slog.New(slog.NewJSONHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stderr, opts))
}

// app holds what the commands share.
type app struct {
	cfg     *config.Config
	log     *slog.Logger
	apis    map[string]watch.API
	targets []watch.Target
}

func setup(path string) (*app, error) {
	cfg, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	a := &app{cfg: cfg, log: newLogger(cfg), apis: map[string]watch.API{}}
	for _, s := range cfg.Servers {
		a.apis[s.Name] = plex.New(s.URL, s.Token, plex.Options{
			Timeout: s.Timeout.D(), InsecureSkipVerify: s.InsecureSkipVerify, Version: version,
		})
	}
	for _, n := range cfg.Notifiers {
		overrides := map[string][2]string{}
		for k, t := range n.Templates {
			overrides[strings.ToLower(k)] = [2]string{t.Title, t.Message}
		}
		r, err := render.New(cfg.Language, overrides)
		if err != nil {
			return nil, fmt.Errorf("notifier %s: %w", n.Name, err)
		}
		a.targets = append(a.targets, watch.Target{
			Config:   n,
			Renderer: r,
			Notifier: notify.NewNtfy(notify.NtfyConfig{
				Name: n.Name, URL: n.URL, Topic: n.Topic, Token: n.Token,
				Username: n.Username, Password: n.Password, Timeout: n.Timeout.D(), Version: version,
			}),
		})
	}
	return a, nil
}

func (a *app) dispatcher(dryRun io.Writer) *watch.Dispatcher {
	return &watch.Dispatcher{
		Targets:          a.targets,
		APIs:             a.apis,
		MaxNotifications: a.cfg.Grouping.MaxNotifications,
		DryRun:           dryRun,
		Log:              a.log,
	}
}

func (a *app) server(name string) (config.Server, error) {
	if name == "" {
		return a.cfg.Servers[0], nil
	}
	for _, s := range a.cfg.Servers {
		if strings.EqualFold(s.Name, name) {
			return s, nil
		}
	}
	return config.Server{}, fmt.Errorf("no server named %q in the configuration", name)
}

func cmdRun(args []string) error {
	fs, path := newFlags("run")
	dry := fs.Bool("dry-run", false, "print the notifications instead of sending them, never write the state")
	since := fs.Duration("since", 0, "also announce what was added in this period and not announced yet (e.g. 24h)")
	once := fs.Bool("once", false, "poll every server once, announce immediately and exit")
	if err := fs.Parse(args); err != nil {
		return err
	}
	a, err := setup(*path)
	if err != nil {
		return err
	}
	store, err := state.Open(a.cfg.StateFile, *dry)
	if err != nil {
		return err
	}
	var out io.Writer
	if *dry {
		out = os.Stdout
	}
	disp := a.dispatcher(out)
	grouping := a.cfg.Grouping
	if *once {
		grouping.Window, grouping.MetadataWait = 0, 0
	}
	metrics.Default.Set("plexbell_build_info", "plexbell version.", 1, "version", version)
	a.log.Info("plexbell starting", "version", version, "servers", len(a.cfg.Servers), "notifiers", len(a.targets), "dry_run", *dry)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var wg sync.WaitGroup
	var errs []error
	var mu sync.Mutex
	for _, s := range a.cfg.Servers {
		w := &watch.Watcher{
			Server: s, Grouping: grouping, PollInterval: a.cfg.PollInterval.D(), Since: *since,
			API: a.apis[s.Name], Store: store, Dispatcher: disp, Log: a.log.With("server", s.Name),
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if !*once {
				w.Run(ctx)
				return
			}
			if _, err := w.Connect(ctx); err != nil {
				mu.Lock()
				errs = append(errs, fmt.Errorf("%s: %w", s.Name, err))
				mu.Unlock()
				return
			}
			if err := w.Cycle(ctx); err != nil {
				mu.Lock()
				errs = append(errs, fmt.Errorf("%s: %w", s.Name, err))
				mu.Unlock()
			}
		}()
	}
	if a.cfg.Listen != "" && !*once {
		go func() {
			if err := httpd.Serve(ctx, a.cfg.Listen, metrics.Default, health(a.cfg, store), a.log); err != nil {
				a.log.Error("HTTP endpoints", "err", err)
			}
		}()
	}
	wg.Wait()
	if err := store.Save(); err != nil {
		errs = append(errs, err)
	}
	a.log.Info("plexbell stopped")
	return errors.Join(errs...)
}

// health reports a server as healthy when it was polled successfully recently.
func health(cfg *config.Config, store *state.Store) httpd.Health {
	limit := max(3*cfg.PollInterval.D(), 10*time.Minute)
	return func() (bool, map[string]string) {
		polls := store.LastPolls()
		ok := true
		detail := map[string]string{}
		for _, s := range cfg.Servers {
			t, seen := polls[s.Name]
			switch {
			case !seen || t.Unix() <= 0:
				detail[s.Name] = "never polled"
				ok = false
			case time.Since(t) > limit:
				detail[s.Name] = "last poll " + t.Format(time.RFC3339)
				ok = false
			default:
				detail[s.Name] = "ok " + t.Format(time.RFC3339)
			}
		}
		return ok, detail
	}
}

func cmdHealthcheck(args []string) error {
	fs, path := newFlags("healthcheck")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(*path)
	if err != nil {
		return err
	}
	store, err := state.Open(cfg.StateFile, true)
	if err != nil {
		return err
	}
	ok, detail := health(cfg, store)()
	for name, d := range detail {
		fmt.Printf("%s: %s\n", name, d)
	}
	if !ok {
		return errors.New("unhealthy")
	}
	return nil
}

func cmdCheck(args []string) error {
	fs, path := newFlags("check")
	if err := fs.Parse(args); err != nil {
		return err
	}
	a, err := setup(*path)
	if err != nil {
		return err
	}
	fmt.Printf("configuration %s: ok (language %s, poll every %s, state %s)\n",
		*path, a.cfg.Language, a.cfg.PollInterval.D(), a.cfg.StateFile)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	failed := false
	for _, s := range a.cfg.Servers {
		api := a.apis[s.Name]
		id, err := api.Identity(ctx)
		if err != nil {
			fmt.Printf("server %s: FAILED: %v\n", s.Name, err)
			failed = true
			continue
		}
		fmt.Printf("server %s: ok, %q version %s (machine %s)\n", s.Name, id.Name, id.Version, id.MachineID)
		sections, err := api.Sections(ctx)
		if err != nil {
			fmt.Printf("  libraries: FAILED: %v\n", err)
			failed = true
			continue
		}
		for _, sec := range sections {
			status := "watched"
			switch {
			case watch.TypesFor(sec.Type) == nil:
				status = "ignored (" + sec.Type + " library)"
			case !s.WatchesLibrary(sec.Title):
				status = "excluded"
			}
			fmt.Printf("  library %-24q %-7s %s\n", sec.Title, sec.Type, status)
		}
	}
	for _, t := range a.targets {
		if err := t.Notifier.Check(ctx); err != nil {
			fmt.Printf("notifier %s: FAILED: %v\n", t.Config.Name, err)
			failed = true
			continue
		}
		fmt.Printf("notifier %s: ok (%s %s/%s)\n", t.Config.Name, t.Config.Type, t.Config.URL, t.Config.Topic)
	}
	if failed {
		return errors.New("some checks failed")
	}
	return nil
}

func cmdEvents(args []string) error {
	fs, path := newFlags("events")
	name := fs.String("server", "", "server name (default: the first one)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	a, err := setup(*path)
	if err != nil {
		return err
	}
	s, err := a.server(*name)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err = a.apis[s.Name].Events(ctx, func() {
		fmt.Fprintf(os.Stderr, "connected to %s, waiting for events (Ctrl-C to stop)\n", s.Name)
	}, func(e plex.Event) {
		fmt.Printf("%s %s section=%s item=%s type=%d state=%d activity=%s %s library_change=%v\n",
			time.Now().Format(time.TimeOnly), e.Kind, e.SectionID, e.ItemID, e.Type, e.State,
			e.ActivityType, e.ActivityEvent, e.LibraryChange())
	})
	if ctx.Err() != nil {
		return nil
	}
	return err
}
