# Utsuri: rules for contributors and coding agents

Utsuri is a local-first anime library and player. Go core, SQLite, libmpv, MyGo. `cmd/utsuri` and `cmd/utsuri-desktop` are the clients of `internal/app`.

Judge behavior by the current source, tests and running app. Change only the files a task needs.

## Read by task

- **Interface**: [design/foundations.md](design/foundations.md), before changing looks, motion or wording. Code and tests are in `internal/desktop`; windows and menus are in `cmd/utsuri-desktop`.
- **Core**: `internal/app` holds the use cases. Below it, `library` scans, `playback` runs a session, `watch` decides what counts as watched, `numbering` tells which Bangumi subject and episode a local episode is, `subtitle` finds subtitle files, `danmaku` finds and filters timed comments, `release` finds published torrents, `download` fetches them. Interfaces are declared by the package that uses them; `store/sqlite` and `playback/mpv` implement them.
- **Licenses and copied source**: [NOTICE](NOTICE).

`docs/` is ignored by Git and holds local decisions, plans and reports. Never force it in, and never refer to it from tracked files. A rule others must follow belongs here, in `design/`, in a test or in a code comment.

## Boundaries (enforced by `internal/archtest`)

- `domain` imports only the standard library.
- `app` is the only entry point for user interfaces. It never imports `store/sqlite` or `playback/mpv`; `cmd` wires them.
- Only `playback/mpv` may touch libmpv or purego. No mpv name, type or property leaks out of it.
- Only `store/sqlite` may import the SQLite driver.
- Only `download` may import the BitTorrent engine.
- Only `desktop`, `desktop/glass` and `cmd/utsuri-desktop` may import MyGo.
- No cgo: everything builds with `CGO_ENABLED=0`.
- Video pixels never travel through Go channels or slices. Video output is configured when the engine is constructed.
- No HTTP server, no global mutable state, no `init` with side effects, no speculative interfaces.

## Invariants

- User media files are read-only. Never write, move, rename or delete them. `download` is the one exception, and only for files it created itself: it never overwrites others, and it deletes finished videos only when the user asks.
- An unreachable or suspiciously empty root is marked offline; its records are kept.
- Manual corrections (`OriginManual`, `MatchManual`) survive every rescan.
- Uncertain parses stay `MatchPending`. Do not guess.
- A series may have several Bangumi subjects, one for each season or part. Only `numbering` turns season-local and continuing episode numbers of the library into subject episodes. A place marked `Doubt` has another reading: nothing irreversible may rest on it.
- Watched state belongs to an episode; exact position belongs to an asset.
- Seeking to the end, failing to open, or switching files never marks anything watched.
- Every backend event carries a generation. Stale generations are ignored.
- Every goroutine has an owner that waits for it. `Close` is idempotent.

## Code

- Go 1.27, `gofmt`, standard library first. A new dependency needs a reason in the commit message; copied source needs an entry in `NOTICE`.
- Identifiers, comments and logs are English. User-facing failures carry a `domain.Code` so that a UI can localize them.
- `context.Context` is the first parameter of anything that blocks. Wrap errors with `%w` or `domain.E`.
- Comments explain why, not what.
- No GPL or AGPL source may be copied: the project is under Apache-2.0 ([LICENSE](LICENSE)).

## Tests

- `go test ./...`, `go test -race ./...`, `go vet ./...` and `gofmt -l .` must be clean.
- Use `t.TempDir()`. Never read the user's media, or mpv and IINA configuration.
- Prefer `testing/synctest` or explicit signals to sleeps.
- Real libmpv tests use the build tag `mpv`: `go test -tags mpv ./...`. They run with null audio and video output and skip nothing silently: a missing library is a failure.
- A passing mock test is not evidence that libmpv works.

- A change that shows needs a check in the running app: `go run ./cmd/utsuri-desktop -data <temporary folder>`.
- `scripts/check.sh` runs all of the above checks, `-q` only the quick ones. `go run ./cmd/utsuri-testlib <new folder>` makes media to try the app with; `testmedia.NewLibrary` gives tests the same.
- Journeys through the desktop with real libmpv are in `cmd/utsuri-desktop/journey_test.go`. A bug found in use gets a regression test.

## Git

- `main` always builds. Work on it directly; use a `feat/<module>` branch only for parallel or experimental work. Conventional Commits. The repository is public: push only when the owner asks, and never commit keys, personal paths or media.
