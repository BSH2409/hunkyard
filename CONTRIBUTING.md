# Contributing to Hunkyard

## Before You Start

For bug fixes and small improvements, feel free to open a PR directly. For larger changes - new features, significant refactors, or anything that touches core architecture - please open an issue first to discuss the approach. This avoids spending time on something that might not be the right direction.

## Build from Source

See [Development](docs/guide.md#development) in the guide for build instructions.

### Cross-compile

```bash
make build-all
# Outputs to dist/:
#   hunkyard-darwin-arm64, hunkyard-darwin-amd64
#   hunkyard-linux-amd64, hunkyard-linux-arm64
#   hunkyard-windows-amd64.exe, hunkyard-windows-arm64.exe
```

## Go Tests

```bash
go test ./...
```

## Frontend Tests

```bash
npm ci --ignore-scripts
make test-frontend
npm run test:perf
```

`make setup-hooks` turns on the pre-commit checks.

## E2E Tests

The `test/e2e/` directory has a Playwright test suite that runs the full frontend against a real Hunkyard server. Requires Node.js (listed in `mise.toml`).

```bash
cd test/e2e && npm install && npx playwright install chromium

make e2e                                              # Run full suite
cd test/e2e && npx playwright test tests/comments.spec.ts  # Run one test file
cd test/e2e && npx playwright test --headed                # Run with visible browser
make e2e-report                                       # View HTML report
```

**If your change touches the frontend, include E2E tests.** See the test organization table in `CLAUDE.md` and the existing specs in `test/e2e/tests/` for conventions and helpers.

## Local Testing & Seed Fixtures

`make test-diff` is a manual, visual seed harness for the review UI. It builds `hunkyard`, spins up several local server instances - each seeding a different representative review scenario - prints their localhost URLs, and then blocks so you can open the tabs and eyeball the result. It is **not** an automated assertion suite; it exists for the parts of the review UI where visual correctness matters and automated assertions are awkward to write.

```bash
make test-diff          # builds hunkyard, seeds the scenarios, runs from port 3001 up
```

Each instance binds a consecutive port starting at the one you pass (default `3001`) and covers a distinct scenario:

| # | Port | Scenario |
| --- | --- | --- |
| 1 | `3001` | Multi-round markdown review - resolved comments, threaded replies, deletion markers, inter-round diff |
| 2 | `3002` | Code diff - word-level diff, folded-line comments in spacer gaps, orphaned comments on a removed file |
| 3 | `3003` | Carry-forward (file mode) - comment positioning across a v1 → v2 content change |
| 4 | `3004` | Carry-forward (git mode) - same carry-forward exercise in a git context |
| 5 | `3005` | Range mode (`--range A..B`) - SHA-pinned diff, focus-picker round-trip |
| 6 | `3006` | Stacked PR - layer / full-stack diff-scope toggle and the push gate |

The harness seeds comments, swaps in v2 content to simulate agent edits, and signals round-complete, then prints what to look for at each URL. Use it when working on diff rendering, round-to-round state, the resolved-comment UI, carry-forward, range mode, or the stacked-PR toggle.

**Treat these scenarios as living seed fixtures.** When you add or change a review-UI feature, add a new seeded scenario (or extend an existing one) in `test/shell/test-diff.sh` so a reviewer can spin it up and eyeball your change locally. A new scenario typically means starting another server instance on the next port and seeding the comments/content that exercise the feature.

## Integration Tests

These exercise hunkyard against its real collaborator - GitHub. They are heavier than the unit suite and live behind build tags so `go test ./...` stays fast and hermetic. Extend them when you touch the surfaces they cover.

### hunkyard ↔ GitHub PR roundtrip

`make e2e-roundtrip` runs the live GitHub PR roundtrip in `roundtrip_integration_test.go` (build tag `e2e_github`): each scenario opens a real sandbox PR, drives `hunkyard pull` / `hunkyard push` through one state transition, and asserts on both local review-file and live PR state. It needs `gh` authenticated and `HUNKYARD_ROUNDTRIP_REPO=<owner>/hunkyard-roundtrip-sandbox` exported. Scenarios are slow (~10–25s each) and rate-limited, which is why they stay out of CI.

The local-only build rejects `hunkyard pull` and `hunkyard push`, so the suite passes only with a binary built without `localonly.Install()`.

```bash
make e2e-roundtrip                                              # all scenarios
./scripts/e2e-roundtrip.sh -run TestRoundtrip_PushIsIdempotent -v   # one
```

When you change `hunkyard pull` / `hunkyard push`, GitHub comment-bucket logic, or reply posting, **add a `TestRoundtrip_<Name>` scenario** for the new state transition. If a scenario is currently `t.Skip`'d against a known bug and your change fixes it, remove the skip and run it. See `test/roundtrip/README.md` for one-time setup and authoring notes.

### Leave a seed behind

When you ship a review-UI feature, leave a seeded scenario in `test/shell/test-diff.sh`; when you ship GitHub-sync behavior, leave an integration test case. The next contributor - and you, three months from now - should be able to spin up your feature and verify it without reverse-engineering it first.

## Linting

```bash
gofmt -l .
golangci-lint run ./...
npx eslint web/app.js
npx stylelint "web/*.css"
bash scripts/check-css-vars.sh
```
