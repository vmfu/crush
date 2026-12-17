// Package legacyconsole is a Win32 Console API backend for terminal
// programs that speak ANSI escape sequences. The Windows 7 console accepts
// neither VT processing nor VT input, so a Writer here turns the sequences
// into console API calls (16 colours, cursor moves, erase, scroll) and a
// Reader turns console input records into xterm key sequences.
//
// The Writer addresses the screen buffer directly: its owner makes the
// buffer the size of the window, so buffer coordinates are screen
// coordinates and nothing scrolls behind the program's back.
package legacyconsole
