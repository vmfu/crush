# Probe reports from the workplace machine

Two files come back from the workplace Windows 7 machine:

- `probe.txt`: the output of `win7probe-<arch>.exe > probe.txt`, run from
  step 2 of the shipped `README.txt`. It tells whether the machine runs
  the build (last line `RESULT: 0 failures`), what its console accepts,
  and which of the APIs the runtime needs are present.
- `checklist.txt`: the checklist at the end of the shipped `README.txt`,
  filled in, with `legacy-console.log` attached when a screen problem is
  described.

One pair per run; keep older ones with a date suffix.
