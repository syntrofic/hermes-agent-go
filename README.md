# hermes-agent-go

A Go reimplementation of [Hermes Agent](https://github.com/NousResearch/hermes-agent) (Nous Research, MIT), aiming at **drop-in replacement**: same `hermes` command line, same `$HERMES_HOME` layout (`config.yaml`, `.env`, `state.db`, `skills/`, `memories/`, `cron/`, …), same tool schemas and prompt surface, same messaging-gateway behavior.

The migration is in progress. [Build and test the Go backend with the terminal, dashboard, browser and desktop clients](docs/INTEGRATION.md). [Open work](docs/REMAINING.md) tracks command paths, individual branches and protocol coverage. [The source inventory](docs/UPSTREAM_SCOPE.md) covers every path in the pinned Git tree. A registered command can still have incomplete behavior.

- Upstream baseline: Hermes Agent **v0.23.6** (`a6d60eda2aa6d0bf59189a79647ca8e35600a141`) — see [`UPSTREAM.md`](UPSTREAM.md)
- Not affiliated with or endorsed by Nous Research.
- License: MIT (same text as upstream, `LICENSE`).

## Build & test

```
go build -o dist/hermes ./cmd/hermes
go test ./...
```

Black-box parity tests compare this binary with the original Python `hermes` using the golden data in `testdata/golden/` (see `PLAN.md` §Verification).

CI definitions live in `ci/` (the publishing token cannot create `.github/workflows`; copy `ci/ci.yml` there to enable GitHub Actions).
