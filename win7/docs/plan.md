# Plan: Crush on Windows 7, offline, local llama.cpp

## Header

- Definition of done: the kit zip built from Crush `v1.0.0` (tag, commit
  `4ffa23c`) runs the interactive Crush TUI on the workplace Windows 7
  machine and one prompt is answered end to end by the local llama.cpp
  server; the probe report from that machine is stored under `docs/probe/`.
- Metric: plan tasks whose check passed on real data (target: all).
- Artifact kinds that count: code, tests, docs, dist (built kit), probe
  (report from the workplace).
- Does not count: chat, research without a file, builds without a check.
- Streak threshold: 3 turns without a declared kind.
- Review cadence: critic after tasks 5, 7 and 9, once per plan state.

## Facts the design rests on

- Go 1.27 writes PE subsystem version 10.0; Windows 7 (6.1) rejects it at
  load. Go 1.26.x writes 6.1; the runtime syscall tables of 1.26.6 and 1.27.0
  are identical and 1.27 still has "Running on Windows 7" code paths.
- The runtime calls `bcryptprimitives!ProcessPrng` unconditionally; it is
  absent before Windows 8. `crypto/rand` uses the same function through
  `internal/syscall/windows`.
- Bubble Tea aborts when VT console modes are rejected (`tty_windows.go`,
  `initInput` returns the `SetConsoleMode` error): v2.1.0 at the October
  snapshot, v2.2.0 in `v1.0.0`, v2.4.1 on `main`. `charmbracelet/x/term`
  v0.2.2 `MakeRaw` sets `ENABLE_VIRTUAL_TERMINAL_INPUT`.
- `tea.WithInput`, `tea.WithOutput`, `tea.WithWindowSize`, `WithColorProfile`
  exist; a non-`*os.File` input or output skips all console-mode calls, and
  the renderer then takes its size from `WindowSizeMsg` only.
- colorprofile returns `NoTTY` before Windows 10, so non-TUI output is
  already plain; the TUI must force `ANSI` and translate it.
- Offline switches: `disable_provider_auto_update`, `auto_lsp: false`,
  `CRUSH_DISABLE_PROVIDER_AUTO_UPDATE`, `CRUSH_DISABLE_METRICS`,
  `CRUSH_GLOBAL_CONFIG`, `CRUSH_GLOBAL_DATA`.
- `v1.0.0` (tag, commit `4ffa23c`) requires Go 1.27.4. The kit copies that
  toolchain out of the module cache, because `go build -overlay` refuses
  files beneath GOMODCACHE; the overlay anchors matched 1.27.4 unchanged.
- Hook-up sites in `v1.0.0`: `internal/cmd/root.go:194` (`tea.NewProgram`),
  `internal/cmd/run.go:179` (`RunNonInteractive` on stdout) and `:374`
  (progress bar ANSI on stderr), `internal/format/spinner.go:58`.
  `internal/dirid/dirid_windows.go` falls back from `FileIdInfo` to the
  64-bit file index, so it is Windows 7 safe.

## Design

- Toolchain: Go 1.27 as the repository requires, PE header lowered to 6.1
  after linking. Alternative, Go 1.26.6: needs lowered go.mod copies of two
  dependencies, `GOEXPERIMENT=jsonv2` and source edits for generic methods,
  for an identical runtime. Rejected.
- Runtime overlay: `ProcessPrng` falls back to `SystemFunction036` in
  `runtime` and `internal/syscall/windows`; harmless on Windows 8 and later.
  Alternative, header fix only: crashes at startup if the function is
  missing. Rejected.
- Console: an in-process legacy backend (package `legacyconsole`): ANSI to
  Win32 Console API writer with 16 colours, `ReadConsoleInputW` to xterm key
  sequences, buffer-size events to `tea.WindowSizeMsg`, alternate screen by
  saving and restoring the buffer. Alternative, an external terminal
  (ConEmu, mintty): `SetConsoleMode` with VT flags still fails on Windows 7
  conhost. Rejected.
- Hook-up in Crush by patch, not fork: `internal/cmd/root.go` adds the four
  tea options in legacy mode; `internal/cmd/run.go` and
  `internal/format/spinner.go` wrap stdout and stderr with the same writer.
- Config for llama.cpp as an `openai-compat` type provider (chat
  completions) on 127.0.0.1: in Crush v1.0.0 the `openai` type means the
  Responses API, which llama.cpp does not serve.

## Tasks (one per turn, each with its check)

Evidence for every tick: [checks.md](checks.md).

1. [x] Kit: build pipeline, overlay, fixpe, probe. Check: `go test ./...`
   green; `dist/*` headers read 6.1; the overlay verified; the probe runs.
2. [ ] Operator runs the probe on the workplace machine. Check: report under
   `docs/probe/`; open decisions closed from its lines.
3. [x] `legacyconsole`: writer. Check: styled frames written into a private
   screen buffer, text and attributes read back.
4. [x] `legacyconsole`: reader. Check: `INPUT_RECORD`s injected with
   `WriteConsoleInputW`, decoded sequences compared.
5. [x] `legacyconsole`: detection, env override, screen save and restore.
   Check: tests restore the buffer, cursor and mode exactly.
6. [x] Crush hook-up patch. Check: crush builds with the patch; in a hidden
   console the TUI starts, receives an injected quit key and exits 0.
7. [x] llama.cpp config template, launcher. Check: `crush run` against a
   fake OpenAI-compatible server returns the canned answer; stdout has no
   ESC bytes.
8. [x] Build both architectures, zip, workplace README. Check: MANIFEST
   lists every executable at 6.1 with sha256.
9. [ ] Operator tests on the workplace machine with the checklist. Check:
   the checklist comes back filled.

## Open decisions

- Bitness of the workplace Windows 7 (both architectures are built until
  known).
- llama.cpp address, port and model id for the template (placeholders until
  the operator supplies them).

## Decided

- 2026-12-17: the target ref is the stable release `v1.0.0`; `cmd/build`
  builds it by default into `dist/v1.0.0`. The operator's Muse branch is not
  part of the kit.
- Follow-up: the work becomes a fork of Crush with ordinary commits, see
  [fork-plan.md](fork-plan.md) (its own plan and goal).
