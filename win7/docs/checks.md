# Checks: what was run for each plan task

Evidence for the ticks in [plan.md](plan.md), one section per finished
task. Numbers come from the runs named in each section. What the work
taught is in [lessons.md](lessons.md).

## Task 1: kit (commits 1172a10, ca820c2, a86c841, 31f15a4)

- `go test ./...` green: `internal/fixpe` (synthetic PE32 and PE32+ images
  cross-checked with `debug/pe`, the running test binary), `internal/
  toolchain` (anchors found exactly once in the toolchain source, overlay
  written, the runtime's export data differs with the overlay, discovery
  ignores an inherited GOROOT).
- Build of `v1.0.0`: toolchain go1.27.4 copied out of the module cache,
  "runtime overlay verified", `dist/v1.0.0/`: `crush-amd64.exe` 111.4 MB,
  `win7probe-amd64.exe` 2.8 MB, `win7probe-386.exe` 2.6 MB, all PE 6.1/6.1
  in the manifest and in an independent `debug/pe` reader.
- Both probes run on the development machine with `RESULT: 0 failures`;
  `crush-amd64.exe --version` prints `v1.0.0-win7+4ffa23c`.

## Task 3: legacyconsole writer (commit f41c8a8)

Nine tests on private screen buffers of a console the test process owns
(`go test -v ./legacyconsole/`, 9 PASS, 0 SKIP):

- styled text with attributes read back per cell (bold red, reverse, blue
  background, console cursor position);
- pending wrap: a full line keeps its last cell through `ESC[K`; the next
  character starts the next line; a cursor move clears the state;
- erase display and line (modes 0, 1, 2), line feed on the last row,
  reverse index, insert and delete lines, delete, insert and erase
  characters;
- a scroll region scrolls alone; autowrap off overwrites the last column;
- a rune split across two `Write` calls comes out whole; wide cells take
  two columns (cursor at column 11 after six Cyrillic letters, a space and
  two CJK characters);
- 256-colour and true colour sequences map to the 16 console colours;
- private modes and OSC (alt screen, cursor visibility, title) are
  harmless;
- a replay of the recorded Bubble Tea v2.2.0 frame stream
  (`legacyconsole/testdata/bubbletea-v2.2.0-frames.bin`, 2276 bytes) ends
  with the expected 14 rows and attributes, including the scroll of a
  22-line view and the closing `ESC[J`;
- every kernel32 procedure used by the package resolves by name.

## Task 4: legacyconsole reader (commit 7167d07)

- `TestEncodeKeySequences`: 49 table records decoded to the expected xterm
  sequences (letters, Shift, Cyrillic, Enter, Tab, Backspace, arrows and
  the navigation keys with Shift/Ctrl/Alt, F1 to F12, Ctrl combinations,
  Alt prefix, AltGr, Ctrl+Break, key up, repeat count, dead key), plus
  surrogate pairs joined and a lone half turned into U+FFFD.
- `TestReaderConsoleInput`: records written into the real console input
  buffer with `WriteConsoleInputW` come out of `Read` as
  `a\r\x1b[A\x1bgbbb\x1b[3~😀`; a buffer size record arrives on the
  size channel; the input mode has line, echo and processed input off and
  window input on.
- `TestReaderCloseUnblocksRead`: a `Read` blocked on the console returns
  `io.EOF` within 3 s of `Close`; the input mode is restored to the
  previous value.
- Five consecutive runs of the reader tests: `ok`.

## Task 5: detection, env override, screen save and restore (commits 4141ad7, 6237be5)

- `TestDetectAndOverride`: `LEGACY_CONSOLE` forces legacy (`force`,
  `legacy`, `1`, `on`, `true`) or modern (`off`, `never`, `0`, `modern`);
  unset or `auto` follows `SupportsVT`, which tries the two `SetConsoleMode`
  calls Bubble Tea makes and restores both modes (checked).
- `TestScreenSaveRestore`, with and without scrollback: a console prepared
  with text and attributes, a cursor, a text attribute, a mode and a title;
  after `Attach` the screen is the window size, blank, cursor at the origin
  (asserted); after drawing, retitling and `Restore` a full snapshot (every
  cell and attribute, size, window, cursor, attribute, mode, title) is
  deep-equal to the one before.
- `TestScreenSyncFollowsTheWindow`: a shrunk window is followed on `Sync`
  (20x4, changed), a second `Sync` reports no change, a grown one reports
  25x5, an oversized buffer is trimmed without a repaint request.
- `TestScreenReplacesItsBuffer`: a Writer taken before the buffer is
  replaced writes into the new one (the handle is swapped inside the shared
  conn); `Restore` leaves the user's console unchanged.
- `TestScreenSyncReplacesABrokenBuffer`, both branches deterministic
  (`brokenCheck` seam with a closed handle, `beforeResize` seam): dead at
  the probe, replaced in the last known size 30x6; dead before the resize,
  replaced in the window just read, 20x4; both repaint, answer `Info`,
  take the Writer's text, and `Restore` cleanly.
- `TestIsBroken`: only `ERROR_PIPE_NOT_CONNECTED` (233), wrapped or not.
- `TestScreenSyncReplacesABufferConhostBreaks` tries to provoke the real
  break; it skipped in every run here (the opportunistic twin of the
  deterministic test).
- `go test -count=1 -v ./legacyconsole/` at 6237be5: 18 pass, 1 skip.

The finding behind the design is the first lesson in
[lessons.md](lessons.md).

## Task 6: Crush hook-up patch

- `patches/0001-legacy-console.patch` (113 lines) on `v1.0.0`:
  `internal/cmd/root.go` builds the tea options, calls
  `legacyconsole.Open`, and in legacy mode adds `WithInput`, `WithOutput`,
  `WithWindowSize`, `WithColorProfile(ANSI)`, sets lipgloss's writer to
  the ANSI profile and forwards `Resizes` as `WindowSizeMsg`;
  `internal/cmd/run.go` sends non-interactive output and the progress bar
  through `legacyconsole.StreamOr`; `internal/format/spinner.go` likewise.
- The build applies it in a git repository of the export's own, wires the
  kit module in with `go mod edit`, builds, and refuses a binary without
  the string `crush-win7/legacyconsole` inside (`verifyPatched`).
- `go run ./cmd/build` with the end-to-end tests on: `done in 19s` and `28s` in two warm runs
  (warm), crush-amd64.exe 111 MB, PE 6.1/6.1.
- `TestTUIStartsAndQuitsInAHiddentConsole` (`internal/crushtest`, run by
  the build with `CRUSHWIN7_E2E_BIN`): the test process owns a hidden
  100x30 console; crush starts in it with `LEGACY_CONSOLE=force`, the
  kit's `kit/config/crush.json` (llama.cpp provider) and isolated config
  and data directories; the screen shows the Crush frame ("Charm™",
  "Would you like to initialize this project?"); an injected Ctrl+C ends
  the process with exit code 0; afterwards the user's own buffer shows
  the exit banner ("Thanks for using Crush") and no dialog; the backend's
  log (`LEGACY_CONSOLE_LOG`) records attach, the active alternate buffer
  and `restore: done, err <nil>`. The test's bounds are 60 s for the
  screen and 5 s plus 10 s for the exit; the whole test took 5.7 s and
  5.9 s in the last two builds.
- `TestAlternateScreenAcrossProcesses`: a child's alternate screen
  leaves nothing on the console after its exit, restored or not.
- The stretched letter in the logo ("█▀▀▀▀▀▀▀▀▄") is Crush's own
  `logo.go` ("stretch a random letterform on each render"), not the
  translation.

## Task 6: findings

- `git apply` inside the kit's repository printed
  "applied" without touching the export (paths resolved against the kit);
  the first e2e therefore ran against an unpatched binary that took
  Bubble Tea's native VT path; the build now refuses such a binary.
- `CRUSH_GLOBAL_CONFIG` is a directory holding `crush.json`, not a file.
- Device control strings (the Kitty graphics query) are skipped by the
  Writer instead of printed.
- On exit Crush prints its banner (logo and thanks) to stdout, the user's
  buffer: that text on the console after the TUI is the restored console,
  not a leaked alternate screen.

## Task 7: config template and launcher

- `kit/config/crush.json`: provider `llamacpp` of type `openai-compat`
  (chat completions, what llama.cpp serves; type `openai` in Crush v1.0.0
  means the Responses API, which the fake server saw first) at
  `http://127.0.0.1:8080/v1`, model `local-model` with a 8192 context,
  selected as both the large and the small model; provider auto-update
  and LSP setup off. Address and model are placeholders until the
  operator names them.
- `kit/crush.cmd`: config and data directories next to the script, the
  offline switches, the executable by architecture (`crush-amd64.exe`
  on 64-bit Windows, `crush-386.exe` otherwise), arguments and exit code
  passed through. The build ships `kit/` next to the executables and
  writes batch files with CRLF.
- `TestRunAnswersThroughAFakeServer` (`internal/crushtest`): a fake
  OpenAI-compatible server in the test (`net/http/httptest`) answers
  `POST /chat/completions` with the canned text as SSE chunks;
  `crush run -q "What is the answer?"` with the template pointing at it
  exits 0 (the test's bound is 120 s; the two subtests took 0.35 s and
  0.28 s in the last build); on the console the screen shows "The canned
  answer is 42." and none of the raw protocol fragments listed in the
  test; with stdout redirected the captured output is the 25 bytes of
  the answer with no ESC byte.
- `TestStreamProbe` (`legacyconsole`): the stream writer engages only
  when the process's stdout is the console, never for a pipe or a file.
- `TestLauncherRunsCrush`: `crush.cmd --version` prints the version with
  nothing before it; the template sits next to the executable; every
  line of the shipped launcher ends in CRLF.

## Task 8: both architectures, zip, workplace README

- The default build now makes `crush-amd64.exe` (111.5 MB) and
  `crush-386.exe` (104.5 MB) plus the two probes; each is smoke-tested
  with `--version` (the 386 one under WoW64 here, as on a 32-bit
  Windows 7) before the manifest is written.
- `kit/README.txt` (shipped in the zip): what the folder holds, the
  probe first, the llama.cpp address and model to edit, how to start,
  what differs from Windows 10, the diagnostic log, and the checklist
  to bring back.
- The build zips the dist directory into `dist/crush-v1.0.0-win7.zip`
  (69.4 MB in the first build) with a `.sha256` beside it, then runs the
  end-to-end suite against the shipped set.
- `TestManifestMatchesArtifacts` (`internal/crushtest`): every
  executable MANIFEST.txt lists is opened with the standard library's
  `debug/pe` (not the kit's own reader): OS and subsystem version
  6.1/6.1 as the manifest says, the listed size and SHA-256, the machine
  type of its architecture column; each starts (`--version` for Crush,
  the report with `RESULT: 0 failures` for the probes); all four
  executables are listed; the one zip next to the dist directory matches
  its `.sha256` and holds the executables, the launcher, the template,
  the README and the manifest.
- The end-to-end tests run against every `crush-*.exe` shipped, so the
  32-bit binary is checked like the 64-bit one (under WoW64 here):
  `TestTUIStartsAndQuitsInAHiddentConsole/386` (5.9 s) and
  `TestRunAnswersThroughAFakeServer/386` pass with the same assertions.
## Task 8: flakes traced and fixed

- A stale zip of the same
  version under the earlier name lay next to the new one; the test
  demands exactly one zip per version, so the build removes such zips
  before writing its own.
- A double close of console handles in the tests: a raw `Close` plus
  the finalizer of an `os.File` over the same handle closed whatever
  the system had reused the handle value for ("The handle is invalid"
  on an unrelated file or pipe, two runs in five). Each handle now
  belongs to exactly one `os.File`.
- After the fixes: six suite runs in a row and the full build green.
