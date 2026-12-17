Crush for Windows 7 (offline, local llama.cpp)
==============================================

What is in this folder
----------------------
  crush-amd64.exe          Crush v1.0.0 for 64-bit Windows 7
  crush-386.exe            Crush v1.0.0 for 32-bit Windows 7
  win7probe-amd64.exe      Checks the machine before the first run (64-bit)
  win7probe-386.exe        Same for 32-bit Windows
  crush.cmd                The launcher: always start Crush through it
  config\crush.json        The model provider: the llama.cpp server
  MANIFEST.txt             Sizes, SHA-256 and the Windows version of each file
  README.txt               This file

Before the first run
--------------------
1. Nothing on this machine needs the internet. Crush is told so by the
   launcher (no catalog updates, no telemetry, no LSP setup).

2. Run the probe that matches the Windows (64-bit: win7probe-amd64.exe):
       win7probe-amd64.exe > probe.txt
   Keep probe.txt: it tells whether the machine runs this build and what
   its console can do. If the last line is not "RESULT: 0 failures",
   send probe.txt back before going on.

3. Tell Crush where llama.cpp is. Start the llama.cpp server, then look up
   the model name it serves:
       curl http://127.0.0.1:8080/v1/models
   (curl.exe is part of Windows 7 SP1 or newer; otherwise use the name
   from the server's start-up output.) Edit config\crush.json: the two
   "base_url" values (if the server is not on port 8080) and the three
   "local-model" values (the model name). Leave "type" as "openai-compat".

Running
-------
  Interactive (the full interface):
       crush.cmd
  One question from a script:
       crush.cmd run -q "What is 2+2?"
  In the interface: Ctrl+C on an empty input quits. Everything else is
  standard Crush; the help is at https://github.com/charmbracelet/crush
  (print it once while online).

What is different from Crush on Windows 10
------------------------------------------
- Colours are the console's 16 colours (mapped from the palette).
- No mouse, no images, no bracketed paste.
- The interface uses its own screen; after quitting, the console is as
  it was (plus Crush's exit banner).
- If something looks wrong on the screen, set a diagnostic log and repeat:
       set LEGACY_CONSOLE_LOG=%CD%\legacy-console.log
       set LEGACY_CONSOLE_TRACE=1
       crush.cmd
  The log shows what the console backend did; the trace shows every byte
  the interface sent.

Checklist to bring back
-----------------------
  [ ] Windows version (right-click Computer, Properties): ____________
  [ ] 64-bit or 32-bit: ______            probe.txt attached: [ ]
  [ ] crush.cmd --version prints: ___________________________________
  [ ] crush.cmd starts the interface (logo, input box):       [ ]
  [ ] A question gets an answer from llama.cpp:               [ ]
  [ ] Ctrl+C returns to the prompt, console restored:         [ ]
  [ ] Screen problems (describe, attach legacy-console.log): ___________
  [ ] Colours, Cyrillic, box drawing look right:              [ ]
