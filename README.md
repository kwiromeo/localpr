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
go install github.com/kwiromeo/localpr/cmd/localpr@v0.1.0   # Go 1.24+
```

Both tasks build the web UI before compiling Go. For a checkout without Task, build the embedded assets before building the binary:

```sh
npm ci
npm run build
go build -o bin/localpr ./cmd/localpr
```

## Release

The built page in `internal/web/dist` is tracked, because `go install` compiles
from tagged source and has no build step for the web UI. To release a version,
run `npm run build` and commit `internal/web/dist` together with the change,
then tag the commit and push both:

```sh
git tag -a v0.1.0 -m "localpr 0.1.0"
git push origin main
git push origin v0.1.0
```

The tag must point at the commit that holds the renamed module and the tracked
page; a tag on an earlier commit leaves `go install` broken.

## Review branches

Run in a Git worktree; the branches you review must exist locally.

```sh
localpr
```

The page then asks for the pair: it lists the repository's local branches, and you pick the head branch and the base branch to compare. Flags are optional. Given both, the page opens on the diff directly:

```sh
localpr --base main --head feature
```

Given one, that side is preselected and the page asks for the other. The pair must be two different local branches.

To review work in progress, run `localpr --uncommitted`. The page shows the current branch against the working tree: staged and unstaged changes to tracked files, with untracked files left out. The header reads `<branch> → working tree`, and merging is unavailable. Starting without flags offers the same entry as an "Uncommitted changes" button in the chooser. `--uncommitted` cannot be combined with `--base` or `--head`.

localpr prints a review URL and opens it in your browser. The page shows the changes, supports inline comments and viewed-file marks, and offers merge, squash, and rebase strategies. Merging requires a clean worktree.

| Flag            | Default        | Description                                                      |
| --------------- | -------------- | ---------------------------------------------------------------- |
| `--base`        | pick in page   | Base branch; omit with `--uncommitted`                           |
| `--head`        | current branch | Head branch, preselected by `--base`; omit with `--uncommitted`  |
| `--uncommitted` | `false`        | Review the working tree against HEAD instead of a branch pair    |
| `--repo`        | `.`            | Repository to review                                             |
| `--addr`        | `127.0.0.1:0`  | Loopback listen address; port `0` selects a free port            |
| `--open`        | `true`         | Open the review page in a browser; use `--open=false` to disable |

For example, to review a different checkout without opening a browser:

```sh
localpr --repo /path/to/repo --base main --head feature --open=false
```

The printed URL contains a session token in its fragment. Treat it as a secret. The server only listens on a loopback host.

When a review is merged, changes are requested, or the review is closed, localpr exits and prints a JSON result on stdout **after** the URL line. The result has `status`, `strategy`, `mergeSha`, and `comments` fields. Status is `merged`, `changes_requested`, or `closed`. Errors are printed to stderr and return a nonzero exit status.

## Review data

Review sessions and comments are stored in `.localpr/reviews.db` in the repository. localpr adds `.localpr/` to the repository's Git exclude file. Comment anchors are based on content and are re-resolved when comments are read.

## Development

```sh
task test                 # Go tests, TypeScript type check, and Vitest
task e2e                  # build and run Playwright tests
task lint                 # Go and JavaScript/TypeScript lint checks
npm run fmt:check         # check formatting with oxfmt
task dev                  # review server plus the page with hot reload
```

`task dev` runs the review server against this repository and Vite together, proxying `/api` to the server, and prints the page URL with the run's token. The page loads the [Agentation](https://agentation.com) overlay in development, so you can click elements and write notes for an agent; the embedded build leaves it out.

Install the Playwright browser once with `npx playwright install chromium` before running the end-to-end tests.

## License and origins

localpr is licensed under the [Mozilla Public License 2.0](LICENSE).

It includes code adapted from [Oxide Computer Company's skepsis](https://github.com/oxidecomputer/skepsis). Source files carry the MPL notice without a copyright holder line; attribution for the adapted code is recorded here rather than in individual files.

The notice is enforced by [SkyWalking Eyes](https://github.com/apache/skywalking-eyes): `.licenserc.yaml` lists the file kinds that must start with it (`**/*.{ts,tsx,css,html,js,mjs,sh}` and `**/*.go`), and `.github/workflows/license-check.yml` runs the check on every push to `main` and every pull request. To run it locally, install the tool once with `go install github.com/apache/skywalking-eyes/cmd/license-eye@latest` (or `brew install license-eye`), then `license-eye header check`. `license-eye header fix` writes the header for you, but it prepends instead of replacing an existing one, so review its diff.

The previous skepsis README is preserved in [docs/archive/README.md](docs/archive/README.md).
