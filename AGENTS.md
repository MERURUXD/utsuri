# Utsuri: rules for contributors and coding agents

Utsuri is a local-first anime library and player. Go core, SQLite, libmpv, MyGo. `cmd/utsuri` and `cmd/utsuri-desktop` are the clients of `internal/app`.

## Boundaries (enforced by `internal/archtest`)

- `domain` imports only the standard library.
- `app` is the only entry point for user interfaces. It never imports `store/sqlite` or `playback/mpv`; `cmd` wires them.
- Only `playback/mpv` may touch libmpv or purego. No mpv name, type or property leaks out of it.
- Only `store/sqlite` may import the SQLite driver.
- Only `desktop`, `desktop/glass` and `cmd/utsuri-desktop` may import MyGo.
- No cgo: everything builds with `CGO_ENABLED=0`.
- Video pixels never travel through Go channels or slices. Video output is configured when the engine is constructed.
- No HTTP server, no global mutable state, no `init` with side effects, no speculative interfaces.

## Invariants

- User media files are read-only. Never write, move, rename or delete them.
- An unreachable or suspiciously empty root is marked offline; its records are kept.
- Manual corrections (`OriginManual`, `MatchManual`) survive every rescan.
- Uncertain parses stay `MatchPending`. Do not guess.
- Watched state belongs to an episode; exact position belongs to an asset.
- Seeking to the end, failing to open, or switching files never marks anything watched.
- Every backend event carries a generation. Stale generations are ignored.
- Every goroutine has an owner that waits for it. `Close` is idempotent.

## Code

- Go 1.27, `gofmt`, standard library first. A new dependency needs a reason in `docs/dependencies.md`.
- Identifiers, comments and logs are English. User-facing failures carry a `domain.Code` so that a UI can localize them.
- `context.Context` is the first parameter of anything that blocks. Wrap errors with `%w` or `domain.E`.
- Comments explain why, not what.
- No GPL source may be copied; the project license is undecided.

## Tests

- `go test ./...`, `go test -race ./...`, `go vet ./...` and `gofmt -l .` must be clean.
- Use `t.TempDir()`. Never read the user's media, or mpv and IINA configuration.
- Prefer `testing/synctest` or explicit signals to sleeps.
- Real libmpv tests use the build tag `mpv`: `go test -tags mpv ./...`. They run with null audio and video output and skip nothing silently: a missing library is a failure.
- A passing mock test is not evidence that libmpv works.

## Git

- `main` always builds. Branches are `feat/<module>`. Conventional Commits. Never push.
