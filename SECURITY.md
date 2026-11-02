# Security

plexbell is a small daemon with no user interface. It reads Plex libraries and publishes notifications;
the optional HTTP listener (`listen:`) only serves `/healthz` and `/metrics` and should stay on a private
address.

To report a vulnerability, open a **confidential** issue on
https://gitlab.sw-servers.net/swenske/plexbell/-/issues (tick "This issue is confidential"). Please do not
post exploits in public issues. Reports get an answer within a week.

Secrets handled by plexbell:

- **Plex token**: the token of the server owner gives access to the whole plex.tv account, not only to
  the libraries. Keep it out of world-readable files: `token_file:` (mode 0600 or 0640 with the service's
  group), or `${PLEX_TOKEN}` from an environment file. The .deb installs `/etc/plexbell/config.yaml` as
  `root:plexbell 0640`.
- **ntfy credentials**: prefer a dedicated ntfy user with write-only access to the topics plexbell uses
  (`ntfy access plexbell 'plex*' write-only`) and an access token.
- Tokens travel only in HTTP headers, never in URLs, and are never logged.

Posters are fetched from Plex (resized by the server) and uploaded to ntfy as attachments: anyone who can
read the topic can see them, and the Plex token is never part of any URL sent to ntfy.
