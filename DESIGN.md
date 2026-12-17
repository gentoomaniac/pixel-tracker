# pixel-tracker design

A 1x1 pixel for statically hosted websites. It counts page views per site and country, exports
them to Prometheus. The sites are defined in the config file. No cookies, no JavaScript, no
visitor identification: each request is turned into a country and then forgotten.

Started 2026-12-15. Decisions marked **open** still need the user's answer.

## Embedding

One fixed URL for every site; only the site ID in the path differs (user, 2026-12-15):

```html
<img src="https://<public host>/p/<id>.gif" alt="" width="1" height="1"
     style="position:absolute" referrerpolicy="strict-origin-when-cross-origin">
```

`<id>` is random and opaque (12 lower-case base32 characters), made once with
`pixel-tracker gen-id` and written into the config, so the public URL reveals nothing about
which sites exist and IDs can't be guessed. Each site also has a readable slug (lower-case
letters, digits, `-`; `unknown` is reserved) used as the Prometheus `site` label, which only
the LAN sees.

## Listeners

| Listener | Paths | Exposure |
|---|---|---|
| public, `:8080` | `GET`/`HEAD /p/{id}.gif` only | internet, through Traefik |
| admin, `:8081` | `/metrics`, `/healthz` | LAN only (Traefik allowlist `homelab::trusted_ranges`) |

Two listeners so a Traefik misroute can never put the metrics on the internet.

## Exposing only the pixel

The public side must reveal nothing but the pixel (user, 2026-12-15):

- Traefik: the pixel router is the only router on a public entrypoint; the admin router is on
  the internal entrypoint only, plus the LAN allowlist. A wrong allowlist then still can't
  publish the metrics.
- The public mux has exactly one route, `GET`/`HEAD /p/{id}.gif`. Anything else is a bare `404`
  with an empty body. Health check and metrics are on the admin port only.
- No `Server`, version or framework headers, no error text, no redirects. Query strings are
  ignored. Unknown, disabled and filtered IDs get the same GIF as valid ones, so IDs can't be
  enumerated.
- Rate limiting per client IP is Traefik's `rateLimit` middleware on the pixel router, so the
  application keeps no per-IP state at all.
- `ReadHeaderTimeout` of a few seconds, a small `MaxHeaderBytes` (e.g. 8 KiB), short
  write and idle timeouts.
- Container: `scratch`, non-root user, read-only root filesystem, all capabilities dropped,
  nothing writable; the config file and the geo database are mounted read-only.

## Pixel request

1. Always answer with the same 43-byte transparent GIF, `Cache-Control: no-store`, no cookies,
   whatever happens below, so a page never shows a broken image and the response doesn't reveal
   whether a site exists.
2. Unknown or disabled site: count `pixel_ignored_total{reason="unknown_site"|"disabled"}`
   (site label `unknown` for unknown IDs, so random IDs can't create series) and stop.
3. Client IP: the TCP peer, or, if the peer is in `trusted_proxies` (config, CIDRs), the
   right-most `X-Forwarded-For` entry that isn't a trusted proxy.
   A malformed entry, or a chain of only trusted proxies, falls back to the peer.
4. Filters, per site settings: `Referer` host must be in the site's allowed hosts (if any are
   set; a missing Referer is accepted unless `require_referer`), bots by User-Agent
   (unless `count_bots`), `DNT: 1` / `Sec-GPC: 1` (if `respect_dnt`). Filtered requests count as
   `pixel_ignored_total{reason="referer"|"bot"|"dnt"}`.
   The Referer is matched by host only (case-insensitive, no path, port or subdomain matching);
   a Referer that doesn't parse counts as a mismatch. A bot is a User-Agent that is empty or
   contains one of a short list of lower-case markers (bot, crawl, spider, slurp, headless,
   curl, wget, python-requests, go-http-client).
   Exclusions (per site, see below): a client IP that matches one counts as
   `pixel_ignored_total{reason="excluded"}`.
5. Country: ISO 3166 alpha-2 from the geo database; `unknown` when there's no match, `private`
   for private/loopback addresses.
6. Increment `pixel_hits_total{site, country}`. The IP and headers go out of scope with the
   request; nothing about the visitor is kept.

## Exclusions

Per site, so the owner's own page views don't count (user, 2026-12-16). Only the client IP can
identify the owner, since the pixel sets no cookies. Each site has a list of entries, each
either a CIDR (`10.1.1.0/24`, a single address) or a hostname (`vpn.gentoomaniac.net`, for the
dynamic home IP). Hostnames are resolved (A and AAAA) at startup and every 5 minutes in the
background; the pixel path only matches against the resolved in-memory prefixes. A
failed lookup keeps the last good addresses and is logged with the hostname only. The entries
are the owner's own config, not visitor data.

## Privacy

Decided 2026-12-15: page views only, no unique visitors. A hashed visitor ID kept for weeks would
most likely still be personal data under GDPR (pseudonymised), so the tracker doesn't build one.

- The client IP is used for exactly one thing, the country lookup, in memory during the request.
- No IP, User-Agent, Referer or any other header value is written to disk, logs or metrics; the
  Referer and User-Agent are only compared against the site's filters.
- No cookies, no identifiers, no per-IP state in the application (rate limiting is in Traefik;
  Traefik's access log for this router must be off or drop the client IP, see Deployment).
- The sites carry a short note that page views are counted per country without storing
  personal data (written by the user).

## Metrics

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `pixel_hits_total` | counter | site, country | counted page views |
| `pixel_ignored_total` | counter | site, reason | requests not counted |
| `pixel_site_info` | gauge (1) | site, name, enabled | one per configured site |
| `pixel_geoip_build_timestamp_seconds` | gauge | | build date of the loaded geo database |

Cardinality is bounded: `site` only takes configured slugs (plus `unknown`), `country` only the
codes in `geo.Countries`. All counters start at 0: for every configured site the ignored ones
per reason and the hit ones per country in `geo.Countries` (ISO 3166-1 alpha-2, XK, `unknown`,
`private`; about 250 series per site), for `unknown` only `unknown_site`, the one reason it can
get. Prometheus' `increase()` never counts a series' first sample, so a counter created by its
first increment would lose that increment.

The tracker doesn't aggregate; Prometheus keeps the time series (user, 2026-12-15).

## Geo database

DB-IP "IP to Country Lite" (mmdb, CC BY 4.0, monthly, no account), read with
`github.com/oschwald/maxminddb-golang/v2` (`country.iso_code`). Path from config; reloaded when
the file's mtime changes (checked every few minutes), so the deployment can replace it monthly
without a restart (replace it by rename, not in place, since the reader maps the file). A
missing or unreadable file at startup is logged and the tracker starts anyway, counting every
hit as `unknown` until the file appears. The attribution "IP Geolocation by DB-IP" goes into
the README. MaxMind GeoLite2-Country works with the same code if ever
preferred (needs a key).

## Sites in the config file (user, 2026-12-16)

No admin UI and no database: the sites are part of the config file, managed by Puppet. This
replaced the planned admin UI with its first-visit password and the SQLite store (and the
Postgres question before it): with the sites in the config, nothing is left to store, so there
is no database file, no migrations and nothing to back up.

- The sites are read at startup; the pixel path matches against the in-memory copy.
- A config change takes effect on a restart (Puppet restarts the container when the file
  changes). Counters reset then; Prometheus handles counter resets. A removed site's series
  disappear with the restart.
- The config is validated as a whole at startup: unique slugs and IDs, the reserved slug
  `unknown`, ID format, hostnames, exclusion entries. An invalid config refuses to start, so a typo can't silently drop a site.
- `pixel-tracker gen-id` prints a new random site ID.

Counters are not persisted: Prometheus keeps the history.

## Configuration (file, like the other exporters)

```yaml
public_listen: ":8080"
admin_listen: ":8081"
geoip_database: /data/dbip-country-lite.mmdb
trusted_proxies: ["172.16.0.0/12"]   # Traefik's Docker network
sites:
  - slug: blog                        # Prometheus `site` label
    id: 7k2m5q4x6c3w                  # from `pixel-tracker gen-id`, never change it
    name: Blog                        # optional, defaults to the slug
    allowed_hosts: [blog.example.org] # optional; empty accepts any Referer
    exclusions:                       # optional; CIDRs, addresses or hostnames
      - vpn.gentoomaniac.net
      - 10.1.1.0/24
    enabled: true                     # default true
    require_referer: false
    count_bots: false
    respect_dnt: false
```

## Deployment (puppet repo, not here)

- Image `ghcr.io/gentoomaniac/pixel-tracker:vX.Y.Z-amd64` from the goreleaser release workflow.
- Puppet role: `docker::run`, the config file from Hiera (restart on change), a monthly timer
  that downloads the DB-IP mmdb, Traefik labels for both routers (the pixel router with a `rateLimit` middleware
  and no client IPs in Traefik's access log), a Prometheus scrape job for `:8081/metrics`.
- Grafana dashboard built in code in `scripts/grafana-dashboards` (like `truenas_dashboard.py`):
  variable `site` = `label_values(pixel_site_info, site)` (multi, all); geomap panel
  (location mode Lookup, gazetteer countries, ISO 2 codes) on
  `sum by (country) (increase(pixel_hits_total{site=~"$site"}[$__range]))`; time series of hits
  per site; stat panels for totals; table of top countries; ignored requests by reason.
- Backups: none needed; the config (with the site IDs that are embedded in pages) is in Puppet.

## Network isolation (decided 2026-12-15)

The pixel runs on its own VM (`sto-dmz-a1`, named for the DMZ so later public services can join it, created with Terraform, `vlan_id` on its
network device) in the DMZ, VLAN 107, 10.1.107.0/24, address 10.1.107.10 (10.1.100.0/24 is kept
for a later servers network).

- Proxmox: no change. `vmbr0` isn't VLAN aware; for a NIC with `vlan_id` Proxmox creates
  `eno1.107` and `vmbr0v107` itself when the VM starts.
- UniFi: the DMZ is its own firewall zone; the Proxmox switch port carries VLAN 107 tagged,
  native network unchanged.
- Install: on the LAN with DHCP (PXE, TFTP and ks stay out of the DMZ), then the static address
  and `vlan_id = 107` together. The MAC is fixed in Terraform.
- Traefik allowlists on the LAN hosts: `homelab::dmz_ranges` is only on Vault and the arch repo;
  everything else answers the DMZ with 403.

Firewall, everything not listed is blocked:

| From | To | Ports | Why |
|---|---|---|---|
| Internet | VM | WAN 443 -> VM 8443 (port forward) | the pixel, Traefik's public entrypoint |
| main LAN, WireGuard, Teleport | VM | 443, 22 | metrics and health (internal entrypoint), SSH |
| sto-grafana-b1 (10.1.1.57) | VM | 9100 node, 9101 cAdvisor, 8080 Traefik metrics, 443 pixel admin `/metrics` | Prometheus |
| VM | CoreDNS 10.1.1.52/53 | 53 TCP and UDP | DNS |
| VM | Vault 10.1.1.59, arch repo 10.1.1.19 | 443 | secrets, homelab pacman repo |
| VM | otelcol on grafana-b1 | 4318 | run-puppet traces (optional) |
| VM | internet | any (user, 2026-12-15) | Puppet code from GitHub (Forgejo stays LAN only), pacman, ghcr.io, DB-IP, NTP |

Traefik on the VM has two entrypoints: `public` (:8443) carries only the pixel router (Host
`pixel.gentoomaniac.net`, PathPrefix `/p/`, `rateLimit`, no access log); `websecure` (:443) the
admin router with the LAN allowlist. The port forward targets :8443 only, so nothing on :443 is
reachable from the internet. TLS uses the existing `*.gentoomaniac.net` certificate from Vault
(it covers `pixel.gentoomaniac.net`); it is also the default certificate, so clients without SNI
don't see the internal srv names.

## Open questions for the user

1. **Public exposure:** public hostname `pixel.gentoomaniac.net` (user, 2026-12-15). Nothing
   public exists yet: no public Traefik entrypoint, no port forward; this is the first
   internet-facing service. The home IP is dynamic (`vpn.gentoomaniac.net` is kept current by
   clouddns-update on infra-b1), so `pixel` can be a CNAME to it in Cloud DNS. Host: a new VM of
   its own in the DMZ, VLAN 107 (user, 2026-12-15), see "Network isolation".
2. Authelia: not needed; there is no admin UI, the admin port only serves metrics and health.

2026-12-16: the VM is in the DMZ and Terraform is done; Puppet and reverse DNS are handled in
~/git/puppet by another session.

Decided 2026-12-15: fixed URL with the site ID in the pixel path; page views per country only,
no unique visitors and nothing about the visitor kept; admin and pixel on separate ports, admin
LAN only; no aggregation in the tracker.
