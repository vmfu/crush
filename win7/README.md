# Windows 7 kit

Crush for Windows 7: the terminal interface of a VT terminal translated
into the Win32 Console API, built with the Go toolchain the module asks
for, marked loadable by the Windows 7 loader, and shipped as one zip.

## Build

From the repository root, on Windows with Go and git:

```
task win7                 # or: go run ./win7/build
task win7 -- -ref v1.0.0  # another ref of this repository
task win7 -- -e2e=false   # skip the end-to-end tests
```

The output is `win7/dist/<ref>/` and `win7/dist/crush-<version>-win7.zip`
with a `.sha256` beside it: `crush-amd64.exe`, `crush-386.exe`,
`win7probe-amd64.exe`, `win7probe-386.exe`, `crush.cmd`,
`config/crush.json`, `README.txt` and `MANIFEST.txt`.

## What the build guarantees

- The committed tree is exported with `git archive` (nothing uncommitted
  is built), the Go toolchain the module selects is used, and the runtime
  is overlaid so `ProcessPrng` falls back to `SystemFunction036`: Go 1.27
  writes PE version 10.0 and calls a function Windows 7 lacks, while its
  runtime still carries the Windows 7 code paths.
- Every executable has PE version fields 6.1/6.1, read back after the
  fix, is listed in `MANIFEST.txt` with size and SHA-256, and starts.
- The end-to-end tests (`win7/crushtest`) run against the shipped set on
  both binaries: the interface starts in a hidden console, quits on an
  injected Ctrl+C with exit code 0 and restores the console; `crush run`
  against a fake OpenAI-compatible server prints the canned answer with
  no raw terminal protocol; the launcher works; the manifest matches the
  files; the zip matches its `.sha256`.

## How it works

| Part | Role |
|---|---|
| `internal/legacyconsole` | the console backend: ANSI to console calls, console input to key sequences, an alternate screen of its own, detection |
| `internal/cmd`, `internal/format` | the hook-up: the interface takes input, output, size and the ANSI colour profile from the backend when the console needs it |
| `win7/toolchain` | the runtime overlay (`go build -overlay`), applied to a copy of the toolchain; a changed anchor fails the build |
| `win7/fixpe` | lowers and reads the PE version fields |
| `win7/build` | the pipeline |
| `win7/crushtest` | the end-to-end tests |
| `win7/probe` | the report from a Windows 7 machine: OS version, console flags, the APIs the runtime needs, a self-test |
| `win7/kit` | the shipped files: the llama.cpp config template, the launcher, the workplace README |

## Switches

| Variable | Meaning |
|---|---|
| `LEGACY_CONSOLE` | `force` (or `legacy`, `1`, `on`) uses the backend even where VT works; `off` (or `never`, `0`, `modern`) disables it; unset or `auto` detects |
| `LEGACY_CONSOLE_LOG` | a file path: the backend's steps (attach, buffer replacements, restore, errors) |
| `LEGACY_CONSOLE_TRACE` | any value: also every byte stream the writer received, escaped |
| `CRUSH_GLOBAL_CONFIG` | a directory holding `crush.json` (the kit ships `win7/kit/config/crush.json`) |
| `CRUSH_GLOBAL_DATA` | the data directory |

## Documents

[fork-plan.md](docs/fork-plan.md) with its evidence in
[fork-checks.md](docs/fork-checks.md) is the plan this directory came
from; [plan.md](docs/plan.md) and [checks.md](docs/checks.md) are the
earlier kit's plan and evidence; [lessons.md](docs/lessons.md) what the
work taught; [probe/](docs/probe/README.md) the reports from the
workplace machine.

## Status

Verified on Windows 10 with the backend forced: the interface, `crush
run`, both architectures (the 32-bit one under WoW64). Not yet verified
on a real Windows 7: the probe and the checklist in `kit/README.txt`
are for that.
