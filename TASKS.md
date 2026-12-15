# Tasks

The design is in DESIGN.md. Each task is one or a few atomic commits with tests; `gofumpt`,
`go vet`, `go test -race ./...` pass on every commit (the CI in `.github/workflows` runs the same).

1. **Config and storage:** config file (`${env:NAME}` substitution like truenas-exporter), SQLite
   store for sites, settings, salt and seen set, with migrations on startup. Tests on a temp DB.
2. **Pixel handler:** public listener, 43-byte GIF, headers, client IP with trusted proxies,
   site lookup, referer/bot/DNT filters, rate limit. Table tests with `httptest`.
3. **Geo lookup:** mmdb reader, `unknown`/`private` handling, reload on mtime change. Test with
   MaxMind's test data (`GeoIP2-Country-Test.mmdb` from github.com/maxmind/MaxMind-DB, which has
   the same `country.iso_code` layout as DB-IP).
4. **Uniques and metrics:** salt per period, HMAC hash, seen set, period rollover, all metrics
   from DESIGN.md, counters at 0 for configured sites. Tests with an injectable clock.
5. **Admin UI:** admin listener with `/metrics`, site list/create/edit/reset/delete, global
   settings, Origin check on every POST, embed snippet, DB-IP attribution. `httptest` tests for
   each form and the CSRF check.
6. **Release:** README (config, embed snippet, metrics, privacy), example `config.yaml`, push to
   GitHub (the user creates the repo), tag `v0.1.0` so the workflow builds the image.
7. **Puppet (in ~/git/puppet, after the user answers the open questions in DESIGN.md):** role
   with `docker::run`, Traefik routers (public pixel, LAN-only admin), mmdb download timer,
   scrape job, DNS in dnsdata `zones/*.db`.
8. **Grafana (in ~/git/puppet/scripts/grafana-dashboards):** dashboard in code as described in
   DESIGN.md.

## Later

- Optional page label per site (path from the Referer), with a cap on distinct values.
- Referrer statistics (needs the `ref` passed as a query parameter, since the Referer is the
  page itself).
