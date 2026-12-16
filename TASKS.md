# Tasks

The design is in DESIGN.md. Each task is one or a few atomic commits with tests; `gofumpt`,
`go vet`, `go test -race ./...` pass on every commit (the CI in `.github/workflows` runs the same).

1. **Puppet (in ~/git/puppet, done by another session):** role
   with `docker::run`, Traefik routers (public pixel, LAN-only admin), mmdb download timer,
   scrape job, DNS in dnsdata `zones/*.db`.
2. **Grafana (in ~/git/puppet/scripts/grafana-dashboards, done by another session):** dashboard in code as described in
   DESIGN.md.

## Later

- Optional page label per site (path from the Referer), with a cap on distinct values.
- Unique visitors were dropped on purpose (GDPR, 2026-12-15); don't add them back without the
  user.
- Referrer statistics (needs the `ref` passed as a query parameter, since the Referer is the
  page itself).
