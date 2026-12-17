# Plan: the fork of Crush for Windows 7

## Header

- Definition of done: one repository on GitHub with Crush's full history
  and a `win7` branch on tag `v1.0.0` where the Windows 7 support is
  ordinary commits; a clean clone builds the kit with `task win7` into the
  same zip (both architectures, probes, launcher, template, README) with
  the same guarantees (runtime overlay verified, PE 6.1/6.1, end-to-end
  tests on both binaries); Crush still builds for macOS and Linux; the
  kit repository is retired.
- Metric: tasks whose check passed (target: all).
- Artifacts that count: code, tests, docs, dist (the zip built from the
  fork).
- Does not count: chat, a clone without a check.
- Streak threshold: 3 turns without a declared kind.
- Review cadence: critic after tasks 4 and 6.

## Facts

- Today's kit (15 commits when this plan was written) is a sidecar: it
  exports Crush `v1.0.0` with `git archive`, applies a 113-line patch,
  wires its module in, builds with an overlaid Go 1.27.4 toolchain, lowers
  the PE version to 6.1, runs the end-to-end suite on both binaries and
  zips the result. The Crush repository itself is never modified.
- Upstream `charmbracelet/crush`: 5028 commits up to `v1.0.0`, 63 MB of
  history, module path `github.com/charmbracelet/crush`, `.golangci.yml`,
  `Taskfile.yaml`, `.goreleaser.yml`. `gh` is logged in as `vmfu`.
- The kit's `legacyconsole` package compiles on Windows only (six files
  without build tags); the hook-up imports it unconditionally. A fork of
  a cross-platform tool must compile on macOS and Linux: the package
  needs build tags and a stub for other systems.
- The operator's `F:/Projects/Crush/crush` is their Muse branch on an
  October snapshot, 819 commits behind main: not a base for the fork.

## Design

- Repository shape: **one repository, the fork itself, with the tooling
  under `win7/`** (recommended). Alternative, kit plus the fork as a
  submodule: two repositories to clone and push, and the patches would
  still exist. Alternative, keep export plus patch: rejected, that is what
  a fork replaces.
- History: **full clone of upstream, branch `win7` from tag `v1.0.0`**
  (recommended). Alternative, a squashed snapshot: no upstream merges.
- GitHub: **a true fork of `charmbracelet/crush`** (branch `win7`)
  (recommended): identical history, `git fetch upstream` works, and the
  optional legacy backend can become a pull request later. Alternative, a
  standalone `vmfu/crush-win7`: clearer name, no fork network.
- Module path unchanged (`github.com/charmbracelet/crush`): a rename
  would touch every import and every upstream merge.
- Three commits on `win7`, each buildable: (1) `internal/legacyconsole`
  with `//go:build windows` on the Windows files and a stub for other
  systems exposing the same names; (2) the hook-up (legacy mode only, no
  behaviour change on modern Windows); (3) `win7/`: the toolchain overlay,
  the PE fix, the build, the end-to-end tests, the kit files, the docs.
- Build: `task win7` runs `go run ./win7/build`, which exports the fork's
  own `HEAD` (or `-ref`) into a scratch tree and keeps every guarantee of
  today's build. Upstream's `task build` and goreleaser stay untouched.
- Upstream tracking: `main` follows upstream; `win7` merges release tags;
  conflicts will sit in the three touched areas.
- Lint: upstream's `.golangci.yml` keeps covering `internal/`;
  `win7/` is excluded from it and checked with `go vet`.

## Layout of the fork

```
<fork>/                      upstream tree, module github.com/charmbracelet/crush
  internal/legacyconsole/    the console backend (Windows files + other stub)
  win7/
    README.md                how to build, switches, what differs
    docs/                    plan, checks, lessons, probe reports
    build/  toolchain/  fixpe/  crushtest/
    kit/                     config/crush.json, crush.cmd, README.txt
Taskfile.yaml                task win7
```

## Tasks (one per turn, each with its check)

Evidence for every tick: [fork-checks.md](fork-checks.md).

1. [x] Clone upstream into `F:/Projects/crush-win7-fork` (full history),
   branch `win7` at `v1.0.0`. Check: `git log -1` is the tag's commit;
   `go build ./...` passes untouched.
2. [x] Commit 1: `internal/legacyconsole` with build tags and the stub
   (fork `647ae1ccc`). Check: `go test ./internal/legacyconsole/` green
   on Windows; `GOOS=linux` and `GOOS=darwin` compile and vet the package
   (its importers follow in task 3).
3. [x] Commit 2: the hook-up (fork `9aa25b9fd`). Check: `go build ./...`
   for windows, linux, darwin; upstream tests of the touched packages
   green; the end-to-end TUI and run tests green against a build of the
   fork.
4. [x] Commit 3: `win7/` tooling and files; the build reads the fork
   itself, no patches, no module wiring (fork `2d687a138`). Check: from a
   clean clone `task win7` reports the overlay verified, PE 6.1/6.1 for
   all four executables, the end-to-end suite green on both binaries, the
   zip with its `.sha256`.
5. [x] Lint: `.golangci.yml` excludes `win7/`; `go vet ./...` clean for
   the fork's packages, one finding in upstream's own code (fork
   `ec7f3f778`). Check: the lint run's output for
   `internal/legacyconsole`: 0 issues over the whole repository.
6. [x] Push to GitHub, `README.md` gets a Windows 7 section (fork
   `f342d0500`, `f22a23637`, `5b806d7d5`). Check: a clone from GitHub
   into a scratch directory passes task 4's check.
7. [x] Retire the kit: its remaining role (the active goal's probe and
   checklist files) moves to the fork's `win7/docs/probe/`; the kit
   repository is archived. Check: nothing in the fork references the kit
   path; the watches of the active goal point at the fork.

## Open decisions

- Folder: `F:/Projects/crush-win7-fork` (recommended; the kit stays where
  it is until task 7).
- GitHub: true fork `vmfu/crush`, branch `win7` (recommended) or the
  standalone `vmfu/crush-win7`.
- Lint scope as above (recommended) or lint `win7/` too.
- A pull request to upstream for commits 1 and 2: later, optional.

## Relation to the running goal

The fork is a second plan with its own goal. The running goal keeps
waiting for the probe and the checklist from the workplace; the fork does
not change the shipped zip's sources, only where they live. Once task 6
is done, the workplace kit is rebuilt from the fork.
