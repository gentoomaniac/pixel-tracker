# pixel-tracker design

A 1x1 pixel for statically hosted websites. It counts page views and rough unique visitors per
site and country, exports them to Prometheus, and has a small admin UI to manage sites. No
cookies, no JavaScript, no raw IPs stored or logged.

Started 2026-12-15. Decisions marked **open** still need the user's answer.

## Embedding

One fixed URL for every site; only the site ID in the path differs (user, 2026-12-15):

```html
<img src="https://<public host>/p/<id>.gif" alt="" width="1" height="1"
     style="position:absolute" referrerpolicy="strict-origin-when-cross-origin">
```

`<id>` is random and opaque (e.g. 12 base32 characters), generated when the site is created, so
the public URL reveals nothing about which sites exist and IDs can't be guessed. Each site also
has a readable slug (lower-case letters, digits, `-`) used in the admin UI and as the Prometheus
`site` label, which only the LAN sees. The admin UI shows the snippet for each site.

## Listeners

| Listener | Paths | Exposure |
|---|---|---|
| public, `:8080` | `GET /p/{site}.gif`, `GET /healthz` | internet, through Traefik |
| admin, `:8081` | `/` (admin UI), `/metrics` | LAN only (Traefik allowlist `homelab::trusted_ranges`) |

Two listeners so a Traefik misroute can never put the admin UI or metrics on the internet.

## Exposing only the pixel

The public side must reveal nothing but the pixel (user, 2026-12-15):

- Traefik: the pixel router is the only router on a public entrypoint; the admin router is on
  the internal entrypoint only, plus the LAN allowlist. A wrong allowlist then still can't
  publish the admin UI.
- The public mux has exactly one route, `GET`/`HEAD /p/{id}.gif`. Anything else is a bare `404`
  with an empty body. Health check and metrics are on the admin port only.
- No `Server`, version or framework headers, no error text, no redirects. Query strings are
  ignored. Unknown, disabled and filtered IDs get the same GIF as valid ones, so IDs can't be
  enumerated.
- `ReadHeaderTimeout` of a few seconds, a small `MaxHeaderBytes` (e.g. 8 KiB), short
  write and idle timeouts.
- Container: `scratch`, non-root user, read-only root filesystem, all capabilities dropped,
  only `/data` writable.
- Optional, stronger: the same binary with `serve-pixel` and `serve-admin` subcommands, run as
  two containers sharing the SQLite volume (WAL), so the public container doesn't run the admin
  code at all. Not planned for v0.1.

## Pixel request

1. Always answer with the same 43-byte transparent GIF, `Cache-Control: no-store`, no cookies,
   whatever happens below, so a page never shows a broken image and the response doesn't reveal
   whether a site exists.
2. Unknown or disabled site: count `pixel_ignored_total{reason="unknown_site"|"disabled"}`
   (site label `unknown` for unknown IDs, so random IDs can't create series) and stop.
3. Client IP: the TCP peer, or, if the peer is in `trusted_proxies` (config, CIDRs), the
   right-most `X-Forwarded-For` entry that isn't a trusted proxy.
4. Filters, per site settings: `Referer` host must be in the site's allowed hosts (if any are
   set; a missing Referer is accepted unless `require_referer`), bots by User-Agent
   (unless `count_bots`), `DNT: 1` / `Sec-GPC: 1` (if `respect_dnt`). Filtered requests count as
   `pixel_ignored_total{reason="referer"|"bot"|"dnt"}`.
5. Country: ISO 3166 alpha-2 from the geo database; `unknown` when there's no match, `private`
   for private/loopback addresses.
6. Unique visitor: `hash = HMAC-SHA256(salt, site | ip | fingerprint)`, first 16 bytes. The
   fingerprint is what the request headers carry (no JavaScript with a pixel): `User-Agent`,
   `Accept-Language`, `Accept-Encoding`, and Chromium's default client hints `Sec-CH-UA`,
   `Sec-CH-UA-Mobile`, `Sec-CH-UA-Platform` (empty when missing). If the hash isn't in the seen
   table, insert it and increment `pixel_unique_visitors_total`; either way set its `last_seen`
   to now.
7. Increment `pixel_hits_total`.

A per-IP rate limit (in memory, e.g. 60 requests/minute) stops one client from inflating counts;
over the limit counts as `pixel_ignored_total{reason="rate_limit"}`.

## Privacy

Goal (user, 2026-12-15): distinguish visitors, never know who they are.

- Static salt, 32 random bytes, from the environment (Vault in the deployment), **not** stored in
  the database: the hash input space (IPv4 x common browsers) is small enough to brute-force, so
  a leaked database alone must not be enough to test whether a given IP visited.
- Sliding window: a hash is deleted when it hasn't been seen for `retention_days` (global
  setting, 30-90, default 90; purged hourly). A visitor who returns within the window is not a
  new unique; one who returns later is.
- Raw IPs and headers are never written to disk or logs (the hash prefix at most, at debug
  level).
- A browser update (new User-Agent) or a new IP makes the same person a new unique; phones
  change IP often, so uniques are overcounted. Accepted: the numbers are rough.
- Legal note for the user, not a code decision: a hashed identifier kept for up to 90 days is
  most likely still personal data under GDPR (pseudonymised), even without cookies; whether the
  sites need a notice is the user's call.

## Metrics

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `pixel_hits_total` | counter | site, country | counted page views |
| `pixel_unique_visitors_total` | counter | site, country | hit from a hash not seen in the last `retention_days` |
| `pixel_visitors_in_window` | gauge | site | hashes in the seen table, i.e. unique visitors in the last `retention_days` |
| `pixel_ignored_total` | counter | site, reason | requests not counted |
| `pixel_site_info` | gauge (1) | site, name, enabled | one per configured site |
| `pixel_geoip_build_timestamp_seconds` | gauge | | build date of the loaded geo database |

Cardinality is bounded: `site` only takes configured slugs (plus `unknown`), `country` only ISO
codes plus `unknown`/`private`. Counters start at 0 for every configured site on startup.

The tracker doesn't aggregate; Prometheus keeps the time series (user, 2026-12-15).
`increase(pixel_unique_visitors_total[$__range])` is "new visitors in the range" (new = not
seen in the previous `retention_days`), not exact uniques over the range; the dashboard labels
it that way. `pixel_visitors_in_window` gives "unique visitors in the last N days" directly.

## Geo database

DB-IP "IP to Country Lite" (mmdb, CC BY 4.0, monthly, no account), read with
`github.com/oschwald/maxminddb-golang/v2` (`country.iso_code`). Path from config; reloaded when
the file's mtime changes (checked every few minutes), so the deployment can replace it monthly
without a restart. The attribution "IP Geolocation by DB-IP" goes into the admin UI footer and
the README. MaxMind GeoLite2-Country works with the same code if ever preferred (needs a key).

## Storage

SQLite via `modernc.org/sqlite` (no CGO, keeps the `scratch` image), file in `/data`.

- `sites(id PK, slug UNIQUE, name, allowed_hosts, enabled, require_referer, count_bots, respect_dnt, created_at)`
- `settings(key PK, value)`: `retention_days`
- `seen(site, hash, last_seen, PK(site, hash))`, index on `last_seen` for the purge

Writes to `seen` happen on every hit; batch them (e.g. flush every few seconds) if SQLite turns
out to be a bottleneck, keeping an in-memory map as the source of truth for the check.

Counters themselves are not persisted: Prometheus handles counter resets on restart.

## Admin UI

Server-rendered `html/template`, embedded with `embed.FS`, no JavaScript needed.

- Site list with today's hits and current uniques, and the embed snippet.
- Create site: slug, name, allowed hosts; the random ID is generated (both immutable).
- Edit: name, allowed hosts, enabled, require_referer, count_bots, respect_dnt.
- Reset site: clears its seen set (uniques start over) and zeroes its in-process counters.
  Prometheus keeps the history; deleting it needs the Prometheus admin API and is out of scope.
- Delete site (with confirmation): removes it and its series.
- Global settings: `retention_days` (30-90).

No login of its own: access is limited by the Traefik allowlist, optionally Authelia in front
(**open**). Because there's no login, every state change is a POST that checks the `Origin`
header against the admin host, so a page on the internet can't make the admin's browser change
settings (CSRF).

## Configuration (file, like the other exporters)

```yaml
public_listen: ":8080"
admin_listen: ":8081"
database: /data/pixel-tracker.db
geoip_database: /data/dbip-country-lite.mmdb
salt: "${env:PIXEL_SALT}"            # 32+ random bytes, base64; from Vault, never in the DB
trusted_proxies: ["172.16.0.0/12"]   # Traefik's Docker network
admin_origin: https://pixel-admin.srv.gentoomaniac.net
rate_limit_per_minute: 60
```

## Deployment (puppet repo, not here)

- Image `ghcr.io/gentoomaniac/pixel-tracker:vX.Y.Z-amd64` from the goreleaser release workflow.
- Puppet role: `docker::run`, `/srv/pixel-tracker` for data, a monthly timer that downloads the
  DB-IP mmdb, Traefik labels for both routers, a Prometheus scrape job for `:8081/metrics`.
- Grafana dashboard built in code in `scripts/grafana-dashboards` (like `truenas_dashboard.py`):
  variable `site` = `label_values(pixel_site_info, site)` (multi, all); geomap panel
  (location mode Lookup, gazetteer countries, ISO 2 codes) on
  `sum by (country) (increase(pixel_hits_total{site=~"$site"}[$__range]))`; time series of hits
  and unique visitors; stat panels for totals; table of top countries; ignored requests by reason.
- Backups: the SQLite file only holds sites and settings that matter; add it to a `backup::job`.

## Open questions for the user

1. **Public exposure:** the pixel must be reachable from the internet. Which host serves it, and
   which public hostname (e.g. `pixel.gentoomaniac.net`)? Is there a public Traefik entrypoint
   or port forward today, or does this need one? It's a small Go binary, not PHP, but still the
   first new internet-facing service.
2. Authelia in front of the admin UI, or the LAN allowlist alone? (The user said LAN only;
   Authelia would be on top.)

Decided 2026-12-15: fixed URL with the site ID in the pixel path; headers fingerprint in the
hash; static salt with a 30-90 day sliding window; admin and pixel on separate ports, admin LAN
only; no aggregation in the tracker.
