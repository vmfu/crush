# Checks: what was run for each fork-plan task

Evidence for the ticks in [fork-plan.md](fork-plan.md). The file lives
in the kit and in the fork's `win7/docs/`, kept identical until task 7
retires the kit.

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
  `internal/cmd/root.go` +28/-3, `internal/cmd/run.go` +4/-3,
  `internal/format/spinner.go` +2/-1 (`git show --numstat`).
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

## Task 4: commit 3, win7/ tooling and files (fork commit 2d687a138)

- `win7/` holds the pipeline (`build`), the runtime overlay
  (`toolchain`), the PE fix (`fixpe`), the end-to-end tests
  (`crushtest`), the probe (`probe`), the shipped files (`kit`) and the
  documents (`docs`); `task win7` runs `go run ./win7/build` with the
  default experiments; `win7/.build` and `win7/dist` are ignored by
  git. The build exports the fork's own committed tree; patches and the
  module wiring are gone; a Crush without the backend's import path is
  refused.
- In the fork, `go run ./win7/build`: overlay verified, both Crush
  architectures and both probes built, PE 6.1/6.1, the manifest, the
  zip (69.5 MB), the end-to-end suite green on both binaries,
  `done in 1m41s`.
- The check from a clean clone (`git clone --branch win7` into a scratch
  directory, `task win7` with go-task 3.55.0): `overlay verified`, the
  suite green on both binaries (TUI 386 6.0 s, amd64 5.8 s), the zip
  with its `.sha256`, `done in 1m30s`, the clone still clean, both
  executables printing `v1.0.0-3-g2d687a138-win7+2d687a1`.
- Findings of this task: building inside the repository stamped VCS
  information into the binary, Go turned it into the pseudo-version
  `v1.0.1-0.20261217173648-...`, and Crush prefers the build info's
  version over the ldflags' one, which made the interface show "This is
  a development version" and swallow the first Ctrl+C in the clean-clone
  run; the build now passes `-buildvcs=false`. The F: disk ran full
  during the builds (69 MB free); the scratch of the kit and the old
  snapshot build were removed and the build's work directory moved to C:
  for the checks (`-work`), the default stays under `win7/.build`.

## Task 5: lint (fork commit ec7f3f778)

- `.golangci.yml` excludes `win7/` from the linters
  (`linters.exclusions.paths`); the formatter still formats it.
- golangci-lint 2.16.0 built with go1.27.4 (installed into a scratch
  GOBIN: the pre-installed 2.10.1 was built with go1.26 and refuses a
  go 1.27.4 module); `env -u GOEXPERIMENT golangci-lint run
  --path-mode=abs --config=.golangci.yml --timeout=10m` over the whole
  repository: `0 issues`. The first run found four, all in
  `internal/legacyconsole` (gofumpt's table layout, `exec.Command`
  without a context in a test, an empty branch, staticcheck's
  tagged-switch quickfix); fixed, tests still green on Windows.
- `golangci-lint fmt --diff`: clean after gofumpt formatted
  `win7/probe/main.go`; `scripts/check_log_capitalization.sh`: clean.
- `go vet ./...`: one finding in upstream's own code
  (`internal/csync/maps.go:166`, a lock passed by value), identical at
  the tag (`git diff v1.0.0 -- internal/csync` is empty); vet is clean
  for every package the fork touches, and for the backend under
  `GOOS=linux` and `GOOS=darwin`.

## Task 6: push to GitHub, README section (fork commits f342d0500, f22a23637, 5b806d7d5)

- The fork `vmfu/crush` existed already (with the operator's
  `feat/muse-mode` and `main`); the clone's remotes are `origin` =
  `vmfu/crush`, `upstream` = `charmbracelet/crush`; only `win7` was
  pushed. `README.md` gained a "Windows 7" section pointing at
  `win7/README.md`.
- First check from a GitHub clone hung for an hour: `git archive`,
  streamed through a pipe, never exited after its last byte and the
  build waited on it. The build now writes the archive to a file and
  reads it afterwards (commit f22a23637). A second cosmetic fix
  (5b806d7d5): a clone without tags names the kit `v0.0.0-<hash>-win7`.
- The check, from a fresh `git clone --branch win7
  https://github.com/vmfu/crush.git` (head f22a23637): `task win7` with
  go-task 3.55.0: export in seconds, overlay verified, the four
  executables at PE 6.1/6.1 in `MANIFEST.txt` (both Crush print
  `f22a2363-win7+f22a236`, the version before the cosmetic fix), the
  end-to-end suite green on both binaries (TUI 386 5.7 s, amd64
  5.7 s), `crush-f22a2363-win7.zip` with its `.sha256`, `done in
  1m11s`, the clone clean afterwards. The version fallback was then
  exercised in the same clone at 5b806d7d5: `v0.0.0-5b806d7d-win7`.
## Task 6: the final head built from GitHub

- The final head dd1906b2b (13 commits over `v1.0.0`: four code, one
  README, two build fixes, six docs) was then built the same way from a
  fresh `git clone --branch win7` (a clone without tags, so the
  `v0.0.0-<hash>` version is the shipped path): `task win7` reported the
  overlay verified, the four executables at PE 6.1/6.1 in
  `MANIFEST.txt`, both Crush printing `v0.0.0-dd1906b2-win7+dd1906b`,
  the end-to-end suite green on both binaries (TUI 386 5.7 s, amd64
  5.7 s: the pre-release form of the version does not disturb the first
  Ctrl+C), `crush-v0.0.0-dd1906b2-win7.zip` with its `.sha256`
  (f0c5a0ad...), `done in 1m14s`, the clone clean.
- An earlier detached run of the tree at f342d0500 on a slow evening
  disk took 10 min 37 s, almost all of it the toolchain copy; the work
  directory keeps that copy, so a second build in the same clone is
  warm.

## Task 7: the kit retired

- `git grep -n "crush-win7/" -- win7 README.md` in the fork: no code,
  Taskfile or README reference; the two hits are the grep command's own
  line in this file and one historical mention of the kit's old import
  path `crush-win7/legacyconsole` in `checks.md` (task 6 of the first
  plan), kept as evidence; the kit's folder path is gone from the plan.
- The kit repository keeps its history and the validated zip
  `dist/crush-v1.0.0-win7.zip`; its README says it is retired and where
  the work lives. No further commits.
- The probe and the checklist from the workplace machine are expected in
  the fork's `win7/docs/probe/`; the watches of the waiting kit goal
  point there, and its plan and evidence are recorded in the fork's
  `win7/docs/plan.md` and `checks.md` from now on (identical copies of
  the kit's until the retirement).
