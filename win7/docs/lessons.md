# Lessons from the build

Short, checked statements; the stories behind them are in the commits and
in [checks.md](checks.md) and [fork-checks.md](fork-checks.md).

## Console

- **Never resize the user's console buffer.** Shrinking the active screen
  buffer can destroy it in conhost (seen on a fresh console within its first
  moments; every handle then answers `ERROR_PIPE_NOT_CONNECTED`, 233, for
  seconds, new handles included). An alternate screen is a screen buffer of
  its own, made active; the user's buffer is only read.
- **A writer handed to a long-lived consumer must not capture a closable
  handle.** Bubble Tea keeps the `io.Writer` from `tea.WithOutput` for the
  life of the program; when the buffer behind it is replaced, the handle is
  swapped inside a shared connection object, and the test takes the writer
  before the replacement and writes after it.
- **A recovery path for an intermittent fault needs a deterministic seam.**
  The broken-buffer branches of `Sync` are driven by tests through the
  `brokenCheck` predicate with a closed handle standing in for conhost's
  error; the test that tries to provoke the real fault is a supplement
  that skips, never the evidence.
- **An evidence file names what a test checks, not what the design says.**
  "Cursor at the origin" became a claim only once an assertion read the
  cursor back; the critic found the gap by reading the test, not the prose.
- **Test fixtures must not shrink the active buffer either.** A scenario
  gets a fresh screen buffer, sized before it is made active; the console
  window is shrunk to its minimum so private buffers of any size pass the
  "buffer not smaller than window" rule.
- **A console handle belongs to exactly one os.File.** os.NewFile
  registers a finalizer that closes the handle; a second, raw Close on
  the side let the finalizer later close whatever the system had reused
  that handle value for ("The handle is invalid" on an unrelated file or
  pipe, one run in three).

## Process

- **Verify the artifact, not the step's exit code.** `git apply` inside
  the kit's repository returned success without touching the export; the
  first end-to-end run passed against an unpatched binary on the native
  VT path. The build now searches the binary for the backend's path.
- **A blocked commit blocks the whole command.** The commit gate rejects
  the entire bash call that contains `git commit`, edits included, so the
  edits never ran and the evidence file lagged the code. Edits go in a
  command of their own; the commit follows only after a clean
  `steering_check`.
- **Read the program's own configuration keys before using them.**
  `CRUSH_GLOBAL_CONFIG` names a directory with `crush.json` inside, and
  provider type `openai` means the Responses API while llama.cpp serves
  chat completions (`openai-compat`).
- **The design text changes with the code.** The plan kept "`openai` type
  provider" after the template had become `openai-compat`; a reader
  following the plan would have shipped the wrong type.
- **A number in the evidence carries its source, and the source is the
  command that produces it.** "Within 6 s" was one run's observation next
  to a test bound of 60 s; "+31/-3" was a `--stat` column, not the
  insertions (`--numstat` says +28/-3). A test covers the whole claim
  (every line CRLF, not one).
- **A sentence that describes a state changes with the state.** "Until
  task 4 moves the documents" stayed after task 4 had moved them.
- **Building inside a repository stamps VCS information into the binary.**
  Go turns it into a pseudo-version and a program may prefer it over the
  ldflags (Crush does); a reproducible build passes `-buildvcs=false`.
## Builds

- **The final HEAD is built end to end, with the tests, before it is
  called done.** A one-line version change after the checked build made
  the tagless clone's version string (the shipped path) one the tests
  had never run; a version form is a code path.
- **A full disk fails a build late and in strange places.** Two toolchain
  copies and scratch exports filled the last gigabytes; the build's work
  directory is a flag, and the checks ran from C:.
