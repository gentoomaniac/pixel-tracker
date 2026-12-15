# pixel-tracker design

A 1x1 pixel for statically hosted websites. It counts page views and rough unique visitors per
site and country, exports them to Prometheus, and has a small admin UI to manage sites. No
cookies, no JavaScript, no raw IPs stored or logged.

Started 2026-12-15. Decisions marked **open** still need the user's answer.

## Embedding

```html
<img src="https://<public host>/p/<site>.gif" alt="" width="1" height="1"
     style="position:absolute" referrerpolicy="strict-origin-when-cross-origin">
```

`<site>` is the site's slug: lower-case letters, digits and `-`, also used as the Prometheus
`site` label. The admin UI shows this snippet for each site.

## Listeners

| Listener | Paths | Exposure |
|---|---|---|
| public, `:8080` | `GET /p/{site}.gif`, `GET /healthz` | internet, through Traefik |
| admin, `:8081` | `/` (admin UI), `/metrics` | LAN only (Traefik allowlist `homelab::trusted_ranges`) |

Two listeners so a Traefik misroute can never put the admin UI or metrics on the internet.

## Pixel request

1. Always answer with the same 43-byte transparent GIF, `Cache-Control: no-store`, no cookies,
   whatever happens below, so a page never shows a broken image and the response doesn't reveal
   whether a site exists.
2. Unknown or disabled site: count `pixel_ignored_total{reason="unknown_site"|"disabled"}`
   (site label `unknown` for unknown slugs, so random slugs can't create series) and stop.
3. Client IP: the TCP peer, or, if the peer is in `trusted_proxies` (config, CIDRs), the
   right-most `X-Forwarded-For` entry that isn't a trusted proxy.
4. Filters, per site settings: `Referer` host must be in the site's allowed hosts (if any are
   set; a missing Referer is accepted unless `require_referer`), bots by User-Agent
   (unless `count_bots`), `DNT: 1` / `Sec-GPC: 1` (if `respect_dnt`). Filtered requests count as
   `pixel_ignored_total{reason="referer"|"bot"|"dnt"}`.
5. Country: ISO 3166 alpha-2 from the geo database; `unknown` when there's no match, `private`
   for private/loopback addresses.
6. Unique visitor: `hash = HMAC-SHA256(salt, site + "|" + ip)`, first 16 bytes. If the hash isn't
   in the current period's seen set, add it and increment `pixel_unique_visitors_total`.
7. Increment `pixel_hits_total`.

A per-IP rate limit (in memory, e.g. 60 requests/minute) stops one client from inflating counts;
over the limit counts as `pixel_ignored_total{reason="rate_limit"}`.

## Privacy

- The salt is 32 random bytes per period (default: one UTC day, global setting `salt_period`:
  day/week/month). It lives in SQLite only while its period is current, so the day's uniques
  survive a restart, and is deleted together with the seen set when the period rolls over.
  After that the hashes can't be linked to an IP or across periods (same scheme as Plausible).
- Raw IPs are never written to disk or logs (log the hash prefix at most, at debug level).
- Longer salt periods count "unique per week/month" but keep linkable hashes longer.

## Metrics

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `pixel_hits_total` | counter | site, country | counted page views |
| `pixel_unique_visitors_total` | counter | site, country | first hit of a visitor in the current salt period |
| `pixel_unique_visitors_current` | gauge | site | size of the current period's seen set |
| `pixel_ignored_total` | counter | site, reason | requests not counted |
| `pixel_site_info` | gauge (1) | site, name, enabled | one per configured site |
| `pixel_geoip_build_timestamp_seconds` | gauge | | build date of the loaded geo database |

Cardinality is bounded: `site` only takes configured slugs (plus `unknown`), `country` only ISO
codes plus `unknown`/`private`. Counters start at 0 for every configured site on startup.

Uniques over a range longer than one salt period can't be computed exactly; summing
`increase(pixel_unique_visitors_total[...])` gives "visitor-days" (with the default day period),
which the dashboard labels as such.

## Geo database

DB-IP "IP to Country Lite" (mmdb, CC BY 4.0, monthly, no account), read with
`github.com/oschwald/maxminddb-golang/v2` (`country.iso_code`). Path from config; reloaded when
the file's mtime changes (checked every few minutes), so the deployment can replace it monthly
without a restart. The attribution "IP Geolocation by DB-IP" goes into the admin UI footer and
the README. MaxMind GeoLite2-Country works with the same code if ever preferred (needs a key).

## Storage

SQLite via `modernc.org/sqlite` (no CGO, keeps the `scratch` image), file in `/data`.

- `sites(slug PK, name, allowed_hosts, enabled, require_referer, count_bots, respect_dnt, created_at)`
- `settings(key PK, value)`: `salt_period`
- `salt(period PK, salt)`: only the current period
- `seen(site, hash, PK(site, hash))`: cleared on period rollover

Counters themselves are not persisted: Prometheus handles counter resets on restart.

## Admin UI

Server-rendered `html/template`, embedded with `embed.FS`, no JavaScript needed.

- Site list with today's hits and current uniques, and the embed snippet.
- Create site: slug (immutable), name, allowed hosts.
- Edit: name, allowed hosts, enabled, require_referer, count_bots, respect_dnt.
- Reset site: clears its seen set (uniques start over) and zeroes its in-process counters.
  Prometheus keeps the history; deleting it needs the Prometheus admin API and is out of scope.
- Delete site (with confirmation): removes it and its series.
- Global settings: salt period (a change rotates the salt now and clears all seen sets).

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
trusted_proxies: ["172.16.0.0/12"]   # Traefik's Docker network
admin_origin: https://pixel-admin.srv.gentoomaniac.net
rate_limit_per_minute: 60
```

## Deployment (puppet repo, not here)

- Image `ghcr.io/gentoomaniac/pixel-tracker:vX.Y.Z-amd64` from the goreleaser release workflow.
- Puppet role: `docker::run`, `/srv/pixel-tracker` for data, a monthly timer that downloads the
  DB-IP mmdb, Traefik labels for both routers, a Prometheus scrape job for `:8081/metrics`.
- Grafana dashboard built in code in `scripts/grafana-dashboards` (like `truenas_dashboard.py`):
  variable `site` = `label_values(pixel_hits_total, site)` (multi, all); geomap panel
  (location mode Lookup, gazetteer countries, ISO 2 codes) on
  `sum by (country) (increase(pixel_hits_total{site=~"$site"}[$__range]))`; time series of hits
  and unique visitors; stat panels for totals; table of top countries; ignored requests by reason.
- Backups: the SQLite file only holds sites and settings that matter; add it to a `backup::job`.

## Open questions for the user

1. **Public exposure:** the pixel must be reachable from the internet. Which host serves it, and
   which public hostname (e.g. `pixel.gentoomaniac.net`)? Is there a public Traefik entrypoint
   or port forward today, or does this need one? It's a small Go binary, not PHP, but still the
   first new internet-facing service.
2. Authelia in front of the admin UI, or the LAN allowlist alone?
3. Salt period: day (default, most private) or week/month for longer-range uniques?
