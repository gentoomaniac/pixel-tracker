# Tasks

The design is in DESIGN.md. Each task is one or a few atomic commits with tests; `gofumpt`,
`go vet`, `go test -race ./...` pass on every commit (the CI in `.github/workflows` runs the same).

1. **Sites from the config file** (DESIGN.md "Sites in the config file"): `sites` in the config
   with validation, `gen-id` subcommand, remove `pkg/store` and SQLite, admin listener with
   `/metrics` and `/healthz` only.
2. **Release:** README (config, embed snippet, metrics, privacy, a suggested note for the sites), example `config.yaml`, push to
   GitHub (the user creates the repo), tag `v0.1.0` so the workflow builds the image.
3. **Puppet (in ~/git/puppet, done by another session):** role
   with `docker::run`, Traefik routers (public pixel, LAN-only admin), mmdb download timer,
   scrape job, DNS in dnsdata `zones/*.db`.
4. **Grafana (in ~/git/puppet/scripts/grafana-dashboards, done by another session):** dashboard in code as described in
   DESIGN.md.

## Later

- Optional page label per site (path from the Referer), with a cap on distinct values.
- Unique visitors were dropped on purpose (GDPR, 2026-12-15); don't add them back without the
  user.
- Referrer statistics (needs the `ref` passed as a query parameter, since the Referer is the
  page itself).
