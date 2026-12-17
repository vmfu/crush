# Checks: what was run for each fork-plan task

Evidence for the ticks in [fork-plan.md](fork-plan.md). Until task 4
moves the documents into the fork's `win7/docs/`, this file lives in the
kit; it moves with them.

## Task 1: clone upstream, branch win7 at v1.0.0

- `git clone https://github.com/charmbracelet/crush F:/Projects/crush-win7-fork`:
  `main` at `fab3133a1 v1.1.0`; `git fetch --tags`; tag `v1.0.0` is the
  annotated tag `d8b018f8a` pointing at commit `4ffa23c99`, the commit the
  kit builds; `git checkout -b win7 v1.0.0`; `git rev-list --count HEAD`
  = 5028 (the full history); `origin` = upstream.
- `go build ./...` on the untouched tree: exit 0, 2 min 60 s cold; the
  working tree clean afterwards (no stray binary).
- Fact noted: upstream `main` is at `v1.1.0` already; the fork's `win7`
  branch starts at `v1.0.0` as decided, and `main` can follow upstream.

## Task 2: commit 1, internal/legacyconsole with build tags and a stub (fork commit 647ae1ccc)

- The kit's package moved into the fork's `internal/legacyconsole/` with
  its tests and the recorded Bubble Tea frame stream; `//go:build windows`
  on the six files that lacked it (bridge, conn, log, reader, screen,
  writer), the package documentation in `doc.go` compiled everywhere,
  and `stub_other.go` for every other system with the same names (`Open`
  returning nil, `StreamOr` returning the fallback, the constants).
- Windows: `go vet` clean; `go test -count=1 ./internal/legacyconsole/`:
  19 pass, 1 skip (the opportunistic conhost test), as in the kit.
- `GOOS=linux GOARCH=amd64` and `GOOS=darwin GOARCH=arm64`: `go vet` and
  `go build` of the package clean.
- The fork's tree carries 164 steering errors of upstream's own
  documentation (broken site links, orphans, root CLA.md); the commit
  declares the exception with `[steering-allow: upstream tree; ...]`.

## Task 3: commit 2, the hook-up (fork commit 9aa25b9fd)

- The kit's patch applied to the fork's three files with the import
  in the import blocks and the fork's own path
  (`github.com/charmbracelet/crush/internal/legacyconsole`); lipgloss's
  writer keeps its forward target and only takes the ANSI profile.
  `internal/cmd/root.go` +31/-3, `internal/cmd/run.go` +4/-3,
  `internal/format/spinner.go` +2/-1.
- `go build ./...`: windows (amd64), linux (amd64, CGO off), darwin
  (arm64, CGO off) all clean; `go vet` of `internal/cmd` and
  `internal/format` clean.
- Upstream tests of the touched packages: `go test -count=1
  ./internal/format/... ./internal/cmd/...`: `internal/cmd` ok (4.6 s),
  `internal/cmd/clientserverrace` ok; `internal/format` has no tests.
- The fork's `crush-amd64.exe` built with a plain `go build` (111.5 MB,
  references `crush/internal/legacyconsole`) ran the kit's end-to-end
  tests: TUI starts and quits with exit code 0 (6.2 s), the fake-server
  run passes on the console and redirected (25 bytes, no ESC), the
  alternate screen leaves nothing after exit.
