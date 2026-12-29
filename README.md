# localpr

A local pull-request review for two Git branches. localpr serves a browser UI for reviewing the diff, adding comments, and deciding whether to merge, request changes, or close the review. It runs as one Go binary with the web UI embedded.

## Requirements

- Git
- Go 1.24 or later
- Node.js and npm, to build the embedded web UI
- [Task](https://taskfile.dev), to run the build tasks

## Build and install

```sh
task build                # builds bin/localpr
task install              # installs localpr into GOBIN
```

Both tasks build the web UI before compiling Go. For a checkout without Task, build the embedded assets before building the binary:

```sh
npm ci
npm run build
go build -o bin/localpr ./cmd/localpr
```

## Review branches

Run in a Git worktree with both branches available locally:

```sh
localpr --base main --head feature
```

localpr prints a review URL and opens it in your browser. The page shows the changes, supports inline comments and viewed-file marks, and offers merge, squash, and rebase strategies. The base and head must be different local branches. Merging requires a clean worktree.

| Flag     | Default       | Description                                                      |
| -------- | ------------- | ---------------------------------------------------------------- |
| `--base` | required      | Base branch                                                      |
| `--head` | required      | Head branch                                                      |
| `--repo` | `.`           | Repository to review                                             |
| `--addr` | `127.0.0.1:0` | Loopback listen address; port `0` selects a free port            |
| `--open` | `true`        | Open the review page in a browser; use `--open=false` to disable |

For example, to review a different checkout without opening a browser:

```sh
localpr --repo /path/to/repo --base main --head feature --open=false
```

The printed URL contains a session token in its fragment. Treat it as a secret. The server only listens on a loopback host.

When a review is merged, changes are requested, or the review is closed, localpr exits and prints a JSON result on stdout **after** the URL line. The result has `status`, `strategy`, `mergeSha`, and `comments` fields. Status is `merged`, `changes_requested`, or `closed`. Errors are printed to stderr and return a nonzero exit status.

## Review data

Review sessions and comments are stored in `.localpr/reviews.db` in the repository. localpr adds `.localpr/` to the repository's Git exclude file. Comment anchors are based on content and are re-resolved when comments are read.

## Embed in Go

The `pkg/prreview` package provides `Run(ctx, opts)`, which serves a review until a decision or context cancellation:

```go
result, err := prreview.Run(ctx, prreview.ReviewOptions{
    RepoPath:    ".",
    BaseBranch:  "main",
    HeadBranch:  "feature",
    Addr:        "127.0.0.1:0",
    OpenBrowser: true,
    OnReady:     func(url string) { fmt.Println(url) },
})
```

Import `localpr/pkg/prreview` and handle `result` and `err` in the calling application.

## Development

```sh
task test                 # Go tests, TypeScript type check, and Vitest
task e2e                  # build and run Playwright tests
task lint                 # Go and JavaScript/TypeScript lint checks
```

Install the Playwright browser once with `npx playwright install chromium` before running the end-to-end tests.

## License and origins

localpr is licensed under the [Mozilla Public License 2.0](LICENSE).

It includes code adapted from [Oxide Computer Company's skepsis](https://github.com/oxidecomputer/skepsis).

The previous skepsis README is preserved in [docs/archive/README.md](docs/archive/README.md).
