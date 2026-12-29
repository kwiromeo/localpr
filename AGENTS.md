# localpr

A local pull-request review for two git branches. One Go binary serves an
embedded React page: it shows the diff between the branches, keeps review
comments in SQLite (anchored by content, re-resolved on every read), and
merges, squashes, or rebases when the reviewer decides. `Run(ctx, opts)` in
`pkg/prreview` blocks until the review is merged, changes are requested, or
the review is closed.

## Layout

- `cmd/localpr/main.go` — CLI flags, signal handling, JSON result on stdout.
- `pkg/prreview/` — the review server: `run.go` (lifecycle), `api.go` (HTTP
  contracts), `git.go`/`diff.go` (git and patch parsing), `store.go` (SQLite),
  `anchor.go` (content-hash line anchors), `merge.go` (merge/squash/rebase).
- `internal/web/` — `//go:embed all:dist`; `dist` is Vite's build output.
- `src/`, `index.html` — the React SPA; `src/shared/` holds the wire types and
  pure helpers it imports.
- `e2e/` — Playwright tests that run `bin/localpr` against temp repos.

## Build and test

Builds use [Task](https://taskfile.dev) (`Taskfile.yml`); install it with
`go install github.com/go-task/task/v3/cmd/task@latest`. `task web` builds the
page into `internal/web/dist` (required before any Go build, because of the
embed). `task build` produces `bin/localpr`. `task test` runs `go test ./...`,
`tsc --noEmit`, and the Vitest unit tests. `task e2e` builds the binary and
runs Playwright (needs `npx playwright install chromium` once). `task install`
installs the `localpr` command into `GOBIN`. Format with `npm run fmt`; lint
with `npm run lint`.

Local review state lives in `.localpr/reviews.db`, added to
`.git/info/exclude` at startup so it never dirties the worktree.
