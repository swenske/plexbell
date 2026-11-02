# Contributing

Thanks for helping! Issues and merge requests are welcome on
https://gitlab.sw-servers.net/swenske/plexbell.

## Commit messages

Releases, the changelog and the version number are produced automatically by semantic-release from
the commit messages, which therefore follow [Conventional Commits](https://www.conventionalcommits.org/):

| Prefix | Release | Example |
|---|---|---|
| `fix:` | patch (1.2.3 → 1.2.4) | `fix: retry when ntfy answers 429` |
| `feat:` | minor (1.2.3 → 1.3.0) | `feat: Gotify notifier` |
| `feat!:` or a `BREAKING CHANGE:` footer | major | `feat!: rename the grouping keys` |
| `docs:`, `chore:`, `ci:`, `refactor:`, `test:`, `build:` | none | `docs: explain the templates` |

A merge request is squashed with its title as the commit message, so give it a conventional title.
`commitlint` checks it in the pipeline.

## Development

Go 1.26 or later.

```sh
make build test lint             # bin/plexbell, go test -race, golangci-lint v2
bin/plexbell check -c my.yaml    # against your server
bin/plexbell test -c my.yaml --latest movie --dry-run
bin/plexbell run -c my.yaml --dry-run --since 48h --once
make dist deb                    # dist/: static binaries, tarballs and .deb (nfpm in Docker)
make image                       # local image
```

Layout: `internal/plex` (API client and websocket), `internal/watch` (detection, grouping, dedupe,
dispatch), `internal/render` (templates), `internal/notify` (ntfy), `internal/state` (JSON state),
`internal/config`. A new notifier implements `notify.Notifier` and gets a `type:` in the configuration.

Dependencies are kept to a minimum (YAML and websocket); prefer the standard library.

## Releases

Every push to `main` runs lint and tests, then semantic-release decides from the commits whether a
release is due. A release means a `vX.Y.Z` tag, a GitLab release with notes and an updated
`CHANGELOG.md`, and a tag pipeline that builds:

- the image `registry.sw-servers.net/swenske/plexbell` as `X.Y.Z`, `X.Y`, `X` and `latest` (amd64, arm64);
- static binaries, tarballs and `.deb` packages (amd64, arm64), attached to the GitLab release;
- the `.deb` packages published on https://apt.sw-servers.net/plexbell.
