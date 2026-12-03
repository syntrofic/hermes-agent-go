# hermes-agent-go

A Go reimplementation of [Hermes Agent](https://github.com/NousResearch/hermes-agent) (Nous Research, MIT), aiming at **drop-in replacement**: same `hermes` command line, same `$HERMES_HOME` layout (`config.yaml`, `.env`, `state.db`, `skills/`, `memories/`, `cron/`, …), same tool schemas and prompt surface, same messaging-gateway behavior.

> Status: early. Upstream is ~1.2M lines of production Python plus ~1.26M lines of TypeScript, so parity is delivered in phases. See [`STATUS.md`](STATUS.md) for what works today, [`PARITY.md`](PARITY.md) for the full acceptance checklist and [`PLAN.md`](PLAN.md) for the phased plan.

- Upstream baseline: Hermes Agent **v0.23.6** (`a6d60eda2aa6d0bf59189a79647ca8e35600a141`) — see [`UPSTREAM.md`](UPSTREAM.md)
- Not affiliated with or endorsed by Nous Research.
- License: MIT (same text as upstream, `LICENSE`).

## Build & test

```
go build -o hermes ./cmd/hermes
go test ./...
```

Black-box parity tests compare this binary with the original Python `hermes` using the golden data in `testdata/golden/` (see `PLAN.md` §Verification).

CI definitions live in `ci/` (the publishing token cannot create `.github/workflows`; copy `ci/ci.yml` there to enable GitHub Actions).
