//go:build windows

package crushtest

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"debug/pe"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/legacyconsole"
)

// templateConfig writes the kit's config template into dir with the
// provider's base URL replaced by baseURL, and returns the config and data
// directories (CRUSH_GLOBAL_CONFIG and CRUSH_GLOBAL_DATA).
func templateConfig(t *testing.T, dir, baseURL string) (configDir, data string) {
	t.Helper()
	tpl, err := os.ReadFile(filepath.Join("..", "kit", "config", "crush.json"))
	if err != nil {
		t.Fatal(err)
	}
	configDir = filepath.Join(dir, "config")
	data = filepath.Join(dir, "data")
	for _, d := range []string{configDir, data} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	content := strings.ReplaceAll(string(tpl), "http://127.0.0.1:8080/v1", baseURL)
	if content == string(tpl) && baseURL != "http://127.0.0.1:8080/v1" {
		t.Fatalf("the template has no base URL to replace")
	}
	if err := os.WriteFile(filepath.Join(configDir, "crush.json"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return configDir, data
}

// origConsole is the console's original screen buffer, opened before Crush
// started: what the user had, and what Crush got as stdout. Owned by the
// os.File it came from; read through, never closed here.
var origConsole legacyconsole.Handle

// crushBinaries returns every Crush executable shipped next to the one
// CRUSHWIN7_E2E_BIN names: the end-to-end tests run against each, so a
// 32-bit binary is checked as thoroughly as the 64-bit one.
func crushBinaries(t *testing.T) []string {
	t.Helper()
	exe := os.Getenv(EnvBin)
	if exe == "" {
		t.Skipf("set %s to the built Crush executable", EnvBin)
	}
	bins, err := filepath.Glob(filepath.Join(filepath.Dir(exe), "crush-*.exe"))
	if err != nil || len(bins) == 0 {
		t.Fatalf("no Crush executables next to %s: %v", exe, err)
	}
	sort.Strings(bins)
	return bins
}

// archName is the subtest name of a Crush executable: its architecture
// column.
func archName(exe string) string {
	base := filepath.Base(exe)
	return strings.TrimSuffix(strings.TrimPrefix(base, "crush-"), ".exe")
}

// startCrush runs the built Crush exe in dir with the kit's configuration:
// on the test's console when onConsole is set, otherwise with stdout and
// stderr captured. It returns the command and its exit channel.
func startCrush(t *testing.T, exe, dir, baseURL string, onConsole bool, args ...string) (*exec.Cmd, chan error, *bytes.Buffer) {
	t.Helper()
	return startCrushMode(t, exe, dir, baseURL, "force", onConsole, args...)
}

// startCrushMode is startCrush with the console mode the program sees:
// "force" for the backend, "off" for the program's own VT path, "" for
// detection.
func startCrushMode(t *testing.T, exe, dir, baseURL, consoleMode string, onConsole bool, args ...string) (*exec.Cmd, chan error, *bytes.Buffer) {
	t.Helper()
	configDir, data := templateConfig(t, dir, baseURL)
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	if consoleMode == "" {
		cmd.Env = append(os.Environ(), "LEGACY_CONSOLE=")
	} else {
		cmd.Env = append(os.Environ(), "LEGACY_CONSOLE="+consoleMode)
	}
	cmd.Env = append(cmd.Env,
		legacyconsole.LogVar+"="+filepath.Join(dir, "legacy-console.log"),
		"CRUSH_GLOBAL_CONFIG="+configDir,
		"CRUSH_GLOBAL_DATA="+data,
		"CRUSH_DISABLE_PROVIDER_AUTO_UPDATE=1",
		"CRUSH_DISABLE_DEFAULT_PROVIDERS=1",
		"CRUSH_DISABLE_METRICS=1",
	)
	var captured bytes.Buffer
	if onConsole {
		// The standard handles are the console itself: go test's own stdout
		// is a pipe, and a terminal program needs a terminal. Each handle
		// belongs to exactly one os.File (its finalizer closes it): a raw
		// Close on the side closed reused handle values of other files.
		in, err := legacyconsole.OpenInput()
		if err != nil {
			t.Fatal(err)
		}
		out, err := legacyconsole.OpenOutput()
		if err != nil {
			t.Fatal(err)
		}
		inFile := os.NewFile(uintptr(in), "CONIN$")
		outFile := os.NewFile(uintptr(out), "CONOUT$")
		origConsole = legacyconsole.Handle(outFile.Fd())
		t.Cleanup(func() { inFile.Close(); outFile.Close() })
		cmd.Stdin = inFile
		cmd.Stdout = outFile
		cmd.Stderr = outFile
	} else {
		cmd.Stdout = &captured
		cmd.Stderr = &captured
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	t.Cleanup(func() {
		if cmd.Process != nil && cmd.ProcessState == nil {
			cmd.Process.Kill()
			<-exited
		}
	})
	return cmd, exited, &captured
}

// waitExit waits for the command to end, failing the test at the deadline.
func waitExit(t *testing.T, cmd *exec.Cmd, exited chan error, timeout time.Duration) error {
	t.Helper()
	select {
	case err := <-exited:
		return err
	case <-time.After(timeout):
		cmd.Process.Kill()
		<-exited
		return fmt.Errorf("still running after %v", timeout)
	}
}

// fakeLLM is an OpenAI-compatible chat completions server that answers
// every request with the same text, the way a local llama.cpp server would.
func fakeLLM(t *testing.T, answer string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		t.Logf("fake llm: %s %s (%d bytes)", r.Method, r.URL.Path, len(body))
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models"):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"object":"list","data":[{"id":"local-model","object":"model","owned_by":"llamacpp"}]}`)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/chat/completions"):
			var req struct {
				Stream bool `json:"stream"`
			}
			_ = json.Unmarshal(body, &req)
			if !req.Stream {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"id":"chatcmpl-fake","object":"chat.completion","created":1,"model":"local-model","choices":[{"index":0,"message":{"role":"assistant","content":%s},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`, quote(answer))
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			chunk := func(delta, finish string) {
				fmt.Fprintf(w, "data: {\"id\":\"chatcmpl-fake\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"local-model\",\"choices\":[{\"index\":0,\"delta\":%s,\"finish_reason\":%s}]}\n\n", delta, finish)
			}
			chunk(`{"role":"assistant"}`, "null")
			chunk(`{"content":`+quote(answer)+`}`, "null")
			chunk(`{}`, `"stop"`)
			fmt.Fprint(w, "data: {\"id\":\"chatcmpl-fake\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"local-model\",\"choices\":[],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5,\"total_tokens\":15}}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		default:
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, "{}")
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// sequenceFragments are pieces of terminal protocol that would show on a
// console that received them untranslated.
var sequenceFragments = []string{"ESC", "[2K", "[0K", "]9;4", "?25l", "?25h", "[?1049", "[2J", "[H"}

func assertCleanScreen(t *testing.T, rows []string, want string) {
	t.Helper()
	if !screenHas(rows, want) {
		dumpScreen(t, rows)
		t.Fatalf("the console does not show %q", want)
	}
	for _, frag := range sequenceFragments {
		if screenHas(rows, frag) {
			dumpScreen(t, rows)
			t.Fatalf("raw terminal protocol %q reached the console", frag)
		}
	}
}

// TestRunAnswersThroughAFakeServer: `crush run` with the kit's llama.cpp
// configuration against a fake OpenAI-compatible server prints the canned
// answer to the console through the legacy stream writer, with no raw
// terminal protocol on the screen; with stdout redirected the answer still
// reaches the redirect.
func TestRunAnswersThroughAFakeServer(t *testing.T) {
	for _, exe := range crushBinaries(t) {
		t.Run(archName(exe), func(t *testing.T) { testRunAnswers(t, exe) })
	}
}

func testRunAnswers(t *testing.T, exe string) {
	const answer = "The canned answer is 42."
	srv := fakeLLM(t, answer)

	t.Run("on the console", func(t *testing.T) {
		ownConsole(t, 100, 30)
		dir := t.TempDir()
		cmd, exited, _ := startCrush(t, exe, dir, srv.URL, true, "run", "-q", "What is the answer?")
		if err := waitExit(t, cmd, exited, 120*time.Second); err != nil {
			t.Fatalf("crush run: %v (exit code %d)", err, cmd.ProcessState.ExitCode())
		}
		if code := cmd.ProcessState.ExitCode(); code != 0 {
			dumpScreen(t, mustScreen(t))
			t.Fatalf("exit code %d, want 0", code)
		}
		rows, _ := legacyconsole.ReadScreen()
		dumpScreen(t, rows)
		assertCleanScreen(t, rows, answer)
	})

	t.Run("redirected", func(t *testing.T) {
		ownConsole(t, 100, 30)
		dir := t.TempDir()
		cmd, exited, out := startCrush(t, exe, dir, srv.URL, false, "run", "-q", "What is the answer?")
		if err := waitExit(t, cmd, exited, 120*time.Second); err != nil {
			t.Fatalf("crush run: %v (exit code %d)", err, cmd.ProcessState.ExitCode())
		}
		captured := out.String()
		hasESC := strings.ContainsRune(captured, 0x1b)
		t.Logf("captured %d bytes, ESC bytes present: %v", len(captured), hasESC)
		if !strings.Contains(captured, answer) {
			t.Fatalf("redirected stdout lacks the answer:\n%s", captured)
		}
		// The color profile of a redirect is NoTTY before Windows 10 and the
		// stream writer leaves redirects alone: plain text, no ESC bytes.
		if hasESC {
			t.Fatalf("ESC sequences in the redirected output: %q", firstESC(captured))
		}
	})
}

// TestLauncherRunsCrush: the shipped crush.cmd picks the executable for the
// architecture, points Crush at the kit's config and data directories and
// passes arguments through.
func TestLauncherRunsCrush(t *testing.T) {
	exe := os.Getenv(EnvBin)
	if exe == "" {
		t.Skipf("set %s to the built Crush executable", EnvBin)
	}
	launcher := filepath.Join(filepath.Dir(exe), "crush.cmd")
	if _, err := os.Stat(launcher); err != nil {
		t.Skipf("no launcher next to the executable: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(exe), "config", "crush.json")); err != nil {
		t.Fatalf("the config template is not shipped next to the executable: %v", err)
	}
	cmd := exec.Command("cmd.exe", "/c", launcher, "--version")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	cmd.Env = append(os.Environ(), "CRUSHWIN7_E2E_KEEP=")
	if err := cmd.Run(); err != nil {
		t.Fatalf("crush.cmd --version: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "crush version") {
		t.Fatalf("crush.cmd --version printed %q", out.String())
	}
	if !strings.HasPrefix(out.String(), "crush version") {
		t.Fatalf("unexpected output before the version: %q", out.String())
	}
	data, err := os.ReadFile(launcher)
	if err != nil {
		t.Fatal(err)
	}
	if left := bytes.ReplaceAll(data, []byte("\r\n"), nil); bytes.Contains(left, []byte("\n")) || bytes.Contains(left, []byte("\r")) {
		t.Fatalf("the launcher has a line without CRLF: %q", data)
	}
}

func mustScreen(t *testing.T) []string {
	t.Helper()
	rows, err := legacyconsole.ReadScreen()
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func firstESC(s string) string {
	i := strings.IndexRune(s, 0x1b)
	if i < 0 {
		return ""
	}
	end := i + 12
	if end > len(s) {
		end = len(s)
	}
	return s[i:end]
}

// manifestEntry is one file line of MANIFEST.txt.
type manifestEntry struct {
	file, arch, pe, sha string
	size                int64
}

// readManifest parses the file table of MANIFEST.txt.
func readManifest(t *testing.T, dist string) []manifestEntry {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dist, "MANIFEST.txt"))
	if err != nil {
		t.Fatalf("MANIFEST.txt: %v", err)
	}
	var entries []manifestEntry
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) != 5 || !strings.HasSuffix(f[0], ".exe") {
			continue
		}
		size, err := strconv.ParseInt(f[2], 10, 64)
		if err != nil {
			t.Fatalf("MANIFEST.txt line %q: %v", line, err)
		}
		entries = append(entries, manifestEntry{file: f[0], arch: f[1], size: size, pe: f[3], sha: f[4]})
	}
	if len(entries) == 0 {
		t.Fatal("MANIFEST.txt lists no executable")
	}
	return entries
}

// TestManifestMatchesArtifacts: every executable MANIFEST.txt lists exists
// in the dist directory, is a PE with subsystem version 6.1 read by the
// standard library's own decoder (not the kit's), has the listed size and
// SHA-256, and starts; the zip exists with a matching .sha256 file and
// holds the shipped set.
func TestManifestMatchesArtifacts(t *testing.T) {
	exe := os.Getenv(EnvBin)
	if exe == "" {
		t.Skipf("set %s to the built Crush executable", EnvBin)
	}
	dist := filepath.Dir(exe)
	entries := readManifest(t, dist)
	seen := map[string]bool{}
	for _, e := range entries {
		seen[e.file] = true
		path := filepath.Join(dist, e.file)
		f, err := pe.Open(path)
		if err != nil {
			t.Fatalf("%s: not a PE: %v", e.file, err)
		}
		var osMajor, osMinor, subMajor, subMinor uint16
		switch h := f.OptionalHeader.(type) {
		case *pe.OptionalHeader64:
			osMajor, osMinor, subMajor, subMinor = h.MajorOperatingSystemVersion, h.MinorOperatingSystemVersion, h.MajorSubsystemVersion, h.MinorSubsystemVersion
		case *pe.OptionalHeader32:
			osMajor, osMinor, subMajor, subMinor = h.MajorOperatingSystemVersion, h.MinorOperatingSystemVersion, h.MajorSubsystemVersion, h.MinorSubsystemVersion
		default:
			t.Fatalf("%s: unknown optional header %T", e.file, f.OptionalHeader)
		}
		f.Close()
		if got := fmt.Sprintf("%d.%d/%d.%d", osMajor, osMinor, subMajor, subMinor); got != "6.1/6.1" || got != e.pe {
			t.Fatalf("%s: PE version fields %s, manifest says %s, want 6.1/6.1", e.file, got, e.pe)
		}
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if st.Size() != e.size {
			t.Fatalf("%s: %d bytes on disk, manifest says %d", e.file, st.Size(), e.size)
		}
		sum := sha256.New()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		sum.Write(data)
		if hex := hex.EncodeToString(sum.Sum(nil)); hex != e.sha {
			t.Fatalf("%s: sha256 %s on disk, manifest says %s", e.file, hex, e.sha)
		}
		// The machine type matches the architecture column.
		if m, err := pe.Open(path); err == nil {
			want := uint16(0x8664)
			if e.arch == "386" {
				want = 0x14c
			}
			if m.Machine != want {
				t.Fatalf("%s: machine %#x, manifest says %s", e.file, m.Machine, e.arch)
			}
			m.Close()
		}
		// Every executable starts and answers.
		args := []string{"--version"}
		if strings.HasPrefix(e.file, "win7probe") {
			args = nil
		}
		cmd := exec.Command(path, args...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", e.file, err, out)
		}
		if strings.HasPrefix(e.file, "crush") && !strings.Contains(string(out), "crush version") {
			t.Fatalf("%s printed %q", e.file, out)
		}
		if strings.HasPrefix(e.file, "win7probe") && !strings.Contains(string(out), "RESULT: 0 failures") {
			t.Fatalf("%s reported a failure:\n%s", e.file, out)
		}
	}
	for _, required := range []string{"crush-amd64.exe", "crush-386.exe", "win7probe-amd64.exe", "win7probe-386.exe"} {
		if !seen[required] {
			t.Errorf("MANIFEST.txt does not list %s", required)
		}
	}
	// The zip: exists, its .sha256 matches, it holds the shipped set.
	zips, _ := filepath.Glob(filepath.Join(filepath.Dir(dist), "crush-*-win7.zip"))
	if len(zips) != 1 {
		t.Fatalf("expected one zip next to %s, found %v", dist, zips)
	}
	sumFile, err := os.ReadFile(zips[0] + ".sha256")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(zips[0])
	sum := sha256.Sum256(data)
	if want := strings.Fields(string(sumFile))[0]; hex.EncodeToString(sum[:]) != want {
		t.Fatalf("zip sha256 %s, .sha256 says %s", hex.EncodeToString(sum[:]), want)
	}
	zr, err := zip.OpenReader(zips[0])
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	inZip := map[string]bool{}
	for _, zf := range zr.File {
		inZip[filepath.Base(zf.Name)] = true
	}
	for _, required := range []string{"crush-amd64.exe", "crush-386.exe", "win7probe-amd64.exe", "win7probe-386.exe", "crush.cmd", "crush.json", "README.txt", "MANIFEST.txt"} {
		if !inZip[required] {
			t.Errorf("the zip lacks %s (has %v)", required, inZip)
		}
	}
}
