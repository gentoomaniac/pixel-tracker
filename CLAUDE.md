# pixel-tracker

Go service, layout and CI taken from ~/git/truenas-exporter (kong CLI, zerolog, goreleaser
image to ghcr.io). Read DESIGN.md before changing behaviour and keep it current with each
decision; TASKS.md is the queue (a finished task is removed in its last commit).

- Work in worktrees under `.claude/worktrees/<task>`, atomic commits, ff-only merge to `main`.
- Checks on every commit: `gofumpt -l .` empty, `go vet ./...`, `go test -race ./...`.
- Privacy is a feature: page views per country only. Never log, store or export a visitor's IP
  or header value, never set cookies or visitor IDs (unique visitors were dropped
  on purpose, GDPR). The owner's own exclusion entries in the config are fine.
- Remotes: `origin` GitHub (`gentoomaniac/pixel-trackee`, name typo pending a rename),
  `forgejo` on git.srv.gentoomaniac.net. Push only when asked, with the git-ignored deploy key:
  `GIT_SSH_COMMAND="ssh -i /home/marco/git/pixel-tracker/id_ed25519 -o IdentitiesOnly=yes"`.
  A `v*` tag builds the release image on GitHub.
- Deployment and the Grafana dashboard live in ~/git/puppet (its own rules apply there).
