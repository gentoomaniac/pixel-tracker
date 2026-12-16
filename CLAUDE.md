# pixel-tracker

Go service, layout and CI taken from ~/git/truenas-exporter (kong CLI, zerolog, goreleaser
image to ghcr.io). Read DESIGN.md before changing behaviour and keep it current with each
decision; TASKS.md is the queue (a finished task is removed in its last commit).

- Work in worktrees under `.claude/worktrees/<task>`, atomic commits, ff-only merge to `main`.
- Checks on every commit: `gofumpt -l .` empty, `go vet ./...`, `go test -race ./...`.
- Privacy is a feature: page views per country only. Never log, store or export a visitor's IP
  or header value, never set cookies or visitor IDs on the pixel (unique visitors were dropped
  on purpose, GDPR). The admin session cookie and the admin's own exclusion entries are fine.
- No remote yet: the user creates the GitHub repo; push only when asked.
- Deployment and the Grafana dashboard live in ~/git/puppet (its own rules apply there).
