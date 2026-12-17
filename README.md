# pixel-tracker

A 1x1 tracking pixel for statically hosted websites: counts page views per site and country,
without cookies, JavaScript or keeping anything about the visitor, and exports them to
Prometheus. The sites are defined in the config file.

The design and the reasons behind it are in DESIGN.md.

## Running

```sh
pixel-tracker gen-id                                # a new site ID for the config
pixel-tracker serve --config config.yaml -v         # or just --config; serve is the default
```

`-v` raises the log level from errors to warnings, `-vv` to info; `--no-json` logs for humans.

Container image: `ghcr.io/gentoomaniac/pixel-tracker:<tag>-amd64` (`scratch`, runs as nobody).
Mount the config and the geo database read-only; nothing else needs to be writable.

## Configuration

See [config.example.yaml](config.example.yaml). The config is checked as a whole at startup;
a mistake (duplicate slug or ID, the reserved slug `unknown`, bad exclusion entry, unknown
key) stops the tracker instead of silently dropping a site. Changes take effect on a restart; only the hostnames in
`exclusions` are looked up again every 5 minutes while running.

The geo database is DB-IP "IP to Country Lite" in mmdb format, updated monthly
(https://db-ip.com/db/download/ip-to-country-lite). The tracker reloads it when the file's
mtime changes; replace it by renaming a new file over it, not by writing into it. Without the
file public addresses count as country `unknown` until it appears.

## Embedding

```html
<img src="https://pixel.example.org/p/<id>.gif" alt="" width="1" height="1"
     style="position:absolute" referrerpolicy="strict-origin-when-cross-origin">
```

The public listener answers only `GET`/`HEAD /p/<id>.gif`, always with the same transparent
GIF (unknown or filtered IDs too), and a bare 404 to everything else.

## Metrics

On the admin listener at `/metrics`:

| Metric | Labels | Meaning |
|---|---|---|
| `pixel_hits_total` | site, country | counted page views (ISO 3166 code, `XK`, `private` or `unknown`) |
| `pixel_ignored_total` | site, reason | not counted: `unknown_site`, `disabled`, `excluded`, `referer`, `bot`, `dnt` |
| `pixel_site_info` | site, name, enabled | 1 per configured site |
| `pixel_geoip_build_timestamp_seconds` | | build date of the loaded geo database |

Counters start from zero on each restart; Prometheus' `increase()` and `rate()` handle that.

## Privacy

- The client IP is used only in memory during the request, to match the exclusions and look up
  the country.
- No IP, User-Agent, Referer or other header value is logged, stored or exported.
- No cookies, no visitor IDs, no unique visitors, no per-visitor state.

A note for the sites that embed the pixel, for example:

> This site counts page views per country with its own pixel. It sets no cookies, and no IP
> address or other personal data is stored.

The note covers the tracker; make sure the reverse proxy in front of it doesn't log client IPs
for the pixel route either.

## Attribution

Geo data: IP Geolocation by DB-IP (https://db-ip.com), CC BY 4.0.
