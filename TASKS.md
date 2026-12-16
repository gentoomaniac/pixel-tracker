# Tasks

The design is in DESIGN.md. Each task is one or a few atomic commits with tests; `gofumpt`,
`go vet`, `go test -race ./...` pass on every commit (the CI in `.github/workflows` runs the same).

1. **Config and storage:** config file (`${env:NAME}` substitution like truenas-exporter), SQLite
   store for the sites (with exclusions) and settings, with migrations on startup. Tests on a temp DB.
2. **Pixel handler:** public listener, 43-byte GIF, headers, client IP with trusted proxies,
   site lookup by ID, referer/bot/DNT filters, exclusions (CIDRs and resolved hostnames), the hardening list in DESIGN.md
   ("Exposing only the pixel"). Table tests with `httptest`, including that every other path
   and method is a bare 404.
3. **Geo lookup:** mmdb reader, `unknown`/`private` handling, reload on mtime change. Test with
   MaxMind's test data (`GeoIP2-Country-Test.mmdb` from github.com/maxmind/MaxMind-DB, which has
   the same `country.iso_code` layout as DB-IP).
4. **Metrics:** all metrics from DESIGN.md, counters at 0 for configured sites, a test that
   no metric, log line or file ever carries the client IP or a header value.
5. **Admin UI:** admin listener with `/metrics`, password set on first visit and login
   (DESIGN.md "Admin UI"), `reset-password` subcommand, site list/create/edit/reset/delete,
   global Origin check on every POST, embed snippet, DB-IP attribution. `httptest` tests for
   each form and the CSRF check.
6. **Release:** README (config, embed snippet, metrics, privacy, a suggested note for the sites), example `config.yaml`, push to
   GitHub (the user creates the repo), tag `v0.1.0` so the workflow builds the image.
7. **Puppet (in ~/git/puppet, done by another session):** role
   with `docker::run`, Traefik routers (public pixel, LAN-only admin), mmdb download timer,
   scrape job, DNS in dnsdata `zones/*.db`.
8. **Grafana (in ~/git/puppet/scripts/grafana-dashboards, done by another session):** dashboard in code as described in
   DESIGN.md.

## Later

- Optional page label per site (path from the Referer), with a cap on distinct values.
- Unique visitors were dropped on purpose (GDPR, 2026-12-15); don't add them back without the
  user.
- Referrer statistics (needs the `ref` passed as a query parameter, since the Referer is the
  page itself).
