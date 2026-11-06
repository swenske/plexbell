<p align="center"><img src="docs/logo.png" width="96" alt="plexbell"></p>

# plexbell

Notifications for new items on your Plex Media Servers. plexbell watches one or more servers and, when a
movie, episodes or an album are added, sends a notification to [ntfy](https://ntfy.sh) with the poster,
the summary, the genres and duration, and a link that opens the item in Plex. Episodes of a season
arrive as one notification, the same movie on two servers is announced once, and a big import becomes a
single summary instead of a flood.

[![pipeline](https://gitlab.sw-servers.net/swenske/plexbell/badges/main/pipeline.svg)](https://gitlab.sw-servers.net/swenske/plexbell/-/pipelines)
[![release](https://gitlab.sw-servers.net/swenske/plexbell/-/badges/release.svg)](https://gitlab.sw-servers.net/swenske/plexbell/-/releases)

One static binary, no database, no web UI: a YAML file, a Docker image (amd64 and arm64, about 10 MB) or
a Debian package with a hardened systemd unit.

**Features**: real-time detection through the server's websocket plus a safety-net poll (nothing is
lost while plexbell or Plex is down), waits for Plex to find the poster and summary, groups the
episodes of a season and announces new shows as such, deduplicates across servers, summary above N
notifications, poster attached to the notification (no image hosting, the Plex token never leaves
plexbell), buttons Open in Plex / IMDb / TMDB, English and French messages with overridable templates,
per-notifier filters (servers, libraries, movie/show/music), `/healthz` and Prometheus `/metrics`.

## Quick start (Docker)

Requirements: Docker with Compose, a Plex server reachable from the container, its
[token](https://support.plex.tv/articles/204059436-finding-an-authentication-token-x-plex-token/), and an
ntfy topic (ntfy.sh or your own server).

```sh
mkdir plexbell && cd plexbell
curl -fsSLO https://gitlab.sw-servers.net/swenske/plexbell/-/raw/main/docker-compose.yml
curl -fsSL -o config.yaml https://gitlab.sw-servers.net/swenske/plexbell/-/raw/main/config.example.yaml
printf 'PLEX_TOKEN=xxxxxxxx\nNTFY_TOKEN=\nTZ=Europe/Paris\n' > .env && chmod 600 .env
# edit config.yaml: the server URL, the ntfy URL and topic
docker compose run --rm plexbell check          # connects to Plex and ntfy, lists the libraries
docker compose run --rm plexbell test --latest movie   # sends the notification of your latest movie
docker compose up -d
```

On the first start plexbell records what is already in the libraries and announces only what is added
afterwards.

## Quick start (Debian, Ubuntu)

Packages for amd64 and arm64 on [apt.sw-servers.net](https://apt.sw-servers.net/) (the binary is static:
any Debian or Ubuntu release with systemd):

```sh
sudo install -d -m 0755 /usr/share/keyrings
curl -fsSL https://apt.sw-servers.net/apt-sw-servers.net.gpg.asc \
  | sudo gpg --dearmor -o /usr/share/keyrings/apt-sw-servers-archive-keyring.gpg
sudo tee /etc/apt/sources.list.d/plexbell.sources >/dev/null <<'EOF'
Types: deb
URIs: https://apt.sw-servers.net/plexbell
Suites: stable
Components: main
Signed-By: /usr/share/keyrings/apt-sw-servers-archive-keyring.gpg
EOF
sudo apt update && sudo apt install plexbell
sudoedit /etc/plexbell/config.yaml          # root:plexbell 0640, kept on upgrades
sudo -u plexbell plexbell check
sudo systemctl enable --now plexbell
journalctl -u plexbell -f
```

The service runs as the `plexbell` user with its state in `/var/lib/plexbell`. Variables used as
`${NAME}` in the configuration can be set in `/etc/default/plexbell` (mode 0600).

Static binaries and the `.deb` files are also attached to every
[release](https://gitlab.sw-servers.net/swenske/plexbell/-/releases).

## What notifications look like

| Kind | Title | Message |
|---|---|---|
| movie | `Dune: Part Two (2024)` | genres · 2h 46m · ★ 8.5 · 4K, "New in Movies on home", summary |
| episode | `The Bear · S03E04 · Violet` | genres · 31 min, "New episode in TV Shows on home", summary |
| season | `The Bear · Season 3` | "10 new episodes (E01–E10)", show summary |
| show | `New show: Shōgun (2024)` | genres · Season 1 · 10 episodes, show summary |
| album | `Artist — Album (2024)` | genres · 12 tracks · 48 min |
| digest | `37 new items on home` | "12 movies · 3 shows (25 episodes) · 2 albums" and the first ten |

Each carries the poster (resized by Plex, about 50 to 100 KB; for episodes of a library without agent,
such as YouTube downloads, the video's own thumbnail), an emoji tag, the plexbell icon, a click
action and up to three buttons:

- **Open in Plex** (also what a tap on the notification opens): for movies and shows Plex knows, their
  `watch.plex.tv` page, down to the season or the episode; phones with the Plex app open it in the app,
  which shows where to watch it, your server included. Items Plex does not know (home videos,
  downloads in a library without agent), music and digests open the server in the Plex web app.
- **Plex Web**: the item on your server in the Plex web app (`app.plex.tv`, or your `web_url`), handy on
  a computer. It works for every account the server is shared with: you can give the topic to friends.
- **IMDb**, then TMDB or TVDB when there is room.

`app_links: false` makes every link go to the Plex web app.

## How it works

- **Detection**: every library is listed with `addedAt >= watermark`, the newest first, the watermark
  being the last item handled (minus 10 minutes, for items stamped a little in the past). Events of the
  server's websocket (`/:/websockets/notifications`) trigger that listing within seconds; without
  events it runs every `poll_interval`, and every minute while items are waiting. Movie libraries are
  listed for movies, show libraries for episodes, music libraries for albums; photo libraries are
  ignored.
- **Waiting**: a new item waits until Plex has matched it (poster, agent GUID), at most
  `metadata_wait`; and until no other episode of the same show arrived for `window`, so that a season
  pack becomes one notification.
- **Grouping**: episodes of a show whose own entry is as new as the episodes form a "new show"; else
  one notification per season (one episode, or a season batch).
- **Deduplication**: an item is identified by its Plex GUID (`plex://movie/...`), else its IMDb/TMDB/TVDB
  id, else its type and titles (libraries without agent). An identity announced once, by any server, is
  not announced again for 30 days, even if a rescan gives the item a new rating key.
- **Links**: `watch.plex.tv` pages are built from the slug Plex stores for matched movies and shows
  (`watch.plex.tv/movie/<slug>`, `/show/<slug>/season/<n>/episode/<m>`); the custom `plex://` scheme
  only opens the app's home screen, so it is not used.
- **Delivery**: per notifier, above `max_notifications` announcements at once, a digest. The poster is
  uploaded with the message (ntfy `PUT` with attachment); if the ntfy server refuses attachments the
  message goes without it. Failures are retried twice (5 s, 30 s).
- **State**: a small JSON file (watermarks, rating keys seen, identities announced), written atomically.

## Configuration

Start from [config.example.yaml](config.example.yaml). Any value can use `${VARIABLE}` (an undefined
variable is an error); secrets can come from files (`token_file`, `password_file`). Unknown keys are
errors, and `plexbell check` validates everything.

| Key | Default | Purpose |
|---|---|---|
| `language` | `en` | `en` or `fr` |
| `poll_interval` | `5m` | safety-net poll (minimum 30s) |
| `state_file` | `/var/lib/plexbell/state.json` | the Docker image sets `PLEXBELL_STATE_FILE=/data/state.json` |
| `listen` | unset | address for `/healthz` and `/metrics`, e.g. `127.0.0.1:9469` |
| `log.format` / `log.level` | `text` / `info` | `json` gives ECS-like fields; `debug` logs every item and event |
| `servers[].name` | required | shown in notifications, used in filters |
| `servers[].url` | required | e.g. `http://192.168.1.10:32400` |
| `servers[].token` / `token_file` | required | the server's X-Plex-Token |
| `servers[].libraries` / `exclude_libraries` | all | library titles to watch, or to skip |
| `servers[].web_url` | `https://app.plex.tv/desktop` | base of the links; your own: `https://plex.example.net/web/index.html` |
| `servers[].realtime` | `true` | listen to the websocket |
| `servers[].insecure_skip_verify` | `false` | accept any certificate (https by IP) |
| `servers[].timeout` | `30s` | HTTP timeout |
| `grouping.window` | `3m` | quiet time before a group is announced |
| `grouping.metadata_wait` | `15m` | longest wait for posters and summaries |
| `grouping.max_notifications` | `10` | above, one digest per notifier |
| `grouping.dedupe_across_servers` | `true` | announce the same media once |
| `notifiers[].name` | required | |
| `notifiers[].type` | `ntfy` | only ntfy for now |
| `notifiers[].url` / `topic` | required | e.g. `https://ntfy.sh` and a hard-to-guess topic |
| `notifiers[].token` / `token_file` | none | ntfy access token; or `username` + `password` (`password_file`) |
| `notifiers[].priority` | `3` | 1 to 5 |
| `notifiers[].poster` / `poster_width` | `true` / `600` | attach the poster, its width in pixels |
| `notifiers[].episode_image` | `auto` | image of episodes and seasons: `auto` = the episode's own thumbnail in libraries without agent (YouTube downloads, home videos), the show's (or season's) poster otherwise; `show`; `episode` |
| `notifiers[].summary` / `summary_max` | `true` / `350` | include the summary, cut at this many characters |
| `notifiers[].buttons` | `true` | Open in Plex, Plex Web, IMDb (TMDB when there is room) |
| `notifiers[].app_links` | `true` | movies and shows link to `watch.plex.tv` (opens the Plex app on phones) |
| `notifiers[].icon` | the plexbell logo | icon URL (JPEG/PNG), `none` to disable |
| `notifiers[].servers` / `libraries` / `types` | all | filters; types among `movie`, `show`, `music` |
| `notifiers[].templates` | built-in | per kind, see below |
| `notifiers[].timeout` | `30s` | HTTP timeout |

### Templates

`templates` replaces the title and/or message of a kind (`movie`, `episode`, `season`, `show`, `album`,
`digest`) with a [Go template](https://pkg.go.dev/text/template). A template that fails falls back to
the built-in one.

```yaml
notifiers:
  - name: friends
    url: https://ntfy.example.net
    topic: plex-news
    types: [movie, show]
    templates:
      movie:
        title: "🎬 {{.Title}}{{with .Year}} ({{.}}){{end}}"
        message: "{{dot (join .Genres \", \") .Duration .Rating}}\n{{.Summary}}"
```

Fields: `.Kind`, `.Server`, `.Library`, `.Title`, `.Year`, `.Summary`, `.Genres` (list, at most three),
`.Duration`, `.Rating` (`★ 8.5`), `.Content` (PG-13...), `.Studio`, `.Quality` (`4K`, `1080p`), `.Link`
(what a tap opens), `.AppLink` (watch.plex.tv, may be empty), `.WebLink` (Plex web app);
episodes and seasons: `.Show`, `.Season`, `.Episode`, `.EpisodeTitle`, `.Episodes`, `.NewEpisodes`,
`.EpisodeRange`, `.EpisodesText`, `.Seasons`; albums: `.Artist`, `.Album`, `.Tracks`, `.TracksText`;
digests: `.Count`, `.Counts`, `.Lines` (list), `.More`. Functions: `join`, `dot` (joins the non-empty
values with ` · `), `pad` (two digits).

### ntfy

- On **ntfy.sh** a topic is public to whoever knows its name: pick a long random one.
- On **your own server**, with `auth-default-access: deny-all`, give plexbell its own user, allowed to
  write only:

  ```sh
  ntfy user add plexbell
  ntfy access plexbell 'plex*' write-only
  ntfy token add plexbell          # -> token: in plexbell's configuration
  ```

- **Posters** need attachments on the server (`attachment-cache-dir` and `base-url` in `server.yml`;
  ntfy.sh has them). Without, notifications arrive without the image.

## Commands

```
plexbell [run] [-c FILE] [--dry-run] [--since 24h] [--once]
plexbell check [-c FILE]
plexbell test [-c FILE] [--server NAME] [--notifier NAME] [--library TITLE]
              (--latest movie|episode|season|show|album|digest | --item RATINGKEY) [--dry-run]
plexbell events [-c FILE] [--server NAME]
plexbell healthcheck [-c FILE]
plexbell version
```

- `run --dry-run` prints the notifications instead of sending them and never writes the state;
  `--since 48h` also announces what was added in that period and not announced yet; `--once` polls each
  server once, announces at once and exits.
- `test` sends the notification of an existing item (the latest of a kind, or a rating key: the number
  in the item's Plex URL), to see and tune what notifications look like.
- `events` prints the server's websocket events (troubleshooting).
- `healthcheck` exits 1 when a server has not been polled for 3 poll intervals (10 minutes at least); the
  Docker image uses it.

The configuration file is `-c`, else `$PLEXBELL_CONFIG`, else `/etc/plexbell/config.yaml`.

## Monitoring

With `listen:` set, `/healthz` answers 200 (or 503) with the last poll of each server, and `/metrics`
exposes `plexbell_notifications_total{notifier,result}`, `plexbell_announcements_total{server,kind}`,
`plexbell_poll_errors_total{server}`, `plexbell_last_poll_timestamp_seconds{server}`,
`plexbell_pending_items{server}`, `plexbell_websocket_connected{server}` and `plexbell_build_info{version}`.

## Notes

- **Which token**: the token of the server owner works for everything, but it opens the whole plex.tv
  account: store it as a secret (see [SECURITY.md](SECURITY.md)).
- **Libraries without agent** (home videos, YouTube downloads): items count as matched as soon as they
  have a thumbnail.
- **Compared to Tautulli**: Tautulli also announces recently added items, among many other things (it
  monitors playback). plexbell does only this, with no database or web server, posts the poster to ntfy
  directly, and groups seasons and servers.

## Contributing

Bug reports and merge requests are welcome: see [CONTRIBUTING.md](CONTRIBUTING.md) and
[SECURITY.md](SECURITY.md).

## License

plexbell is released under the [MIT license](LICENSE). Not affiliated with Plex Inc.
