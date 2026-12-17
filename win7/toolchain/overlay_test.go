package toolchain

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func repoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

// testToolchain resolves the kit's own toolchain. The copy out of the module
// cache is cached under build/toolchain, the same place the build uses, so
// the second run costs nothing.
func testToolchain(tb testing.TB) *Toolchain {
	tb.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		tb.Skip("go command not available")
	}
	t, err := Resolve(repoRoot(), filepath.Join(repoRoot(), "win7", ".build", "toolchain"))
	if err != nil {
		tb.Skipf("no toolchain: %v", err)
	}
	return t
}

// TestResolveIgnoresInheritedToolchain: "go run" puts the GOROOT of its own
// toolchain into the environment of the program it runs. Discovery must still
// select the toolchain the kit's go.mod asks for, not the inherited one.
func TestResolveIgnoresInheritedToolchain(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go command not available")
	}
	t.Setenv("GOROOT", filepath.Join(t.TempDir(), "not-a-toolchain"))
	t.Setenv("GOTOOLCHAIN", "local")
	cache := filepath.Join(repoRoot(), "win7", ".build", "toolchain")
	tc, err := Resolve(repoRoot(), cache)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(repoRoot(), "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	var want string
	for _, line := range strings.Split(string(data), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "go" {
			want = "go" + f[1]
		}
	}
	if tc.Version != want {
		t.Fatalf("resolved %s at %s, want %s from go.mod", tc.Version, tc.Root, want)
	}
	if filepath.Dir(tc.Root) != cache {
		t.Fatalf("toolchain root %s is not under %s", tc.Root, cache)
	}
}

func TestAnchorsMatchToolchain(t *testing.T) {
	tc := testToolchain(t)
	for _, p := range patches {
		src, err := os.ReadFile(filepath.Join(tc.Root, "src", filepath.FromSlash(p.rel)))
		if err != nil {
			t.Fatal(err)
		}
		if n := bytes.Count(src, []byte(p.anchor)); n != 1 {
			t.Errorf("%s: anchor found %d times in %s, want 1", p.rel, n, tc.Root)
		}
	}
}

func TestPrepareWritesOverlay(t *testing.T) {
	tc := testToolchain(t)
	work := t.TempDir()
	overlayPath, err := Prepare(tc.Root, work)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(overlayPath)
	if err != nil {
		t.Fatal(err)
	}
	var overlay struct {
		Replace map[string]string `json:"Replace"`
	}
	if err := json.Unmarshal(data, &overlay); err != nil {
		t.Fatal(err)
	}
	if len(overlay.Replace) != len(patches) {
		t.Fatalf("overlay has %d entries, want %d", len(overlay.Replace), len(patches))
	}
	for orig, patched := range overlay.Replace {
		a, err := os.ReadFile(orig)
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(patched)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(a, b) {
			t.Errorf("%s: patched copy is identical to the original", orig)
		}
		if !bytes.Contains(b, []byte("SystemFunction036")) {
			t.Errorf("%s: patched copy lacks the fallback", patched)
		}
	}
}

// TestOverlayReachesRuntime compiles the runtime with and without the overlay
// and compares the export data paths: they must differ, otherwise a build
// would silently use the unpatched runtime. It costs one runtime build and
// runs only when WIN7KIT_OVERLAY_TEST=1 is set.
func TestOverlayReachesRuntime(t *testing.T) {
	if os.Getenv("WIN7KIT_OVERLAY_TEST") == "" {
		t.Skip("set WIN7KIT_OVERLAY_TEST=1 to compile the runtime")
	}
	tc := testToolchain(t)
	overlayPath, err := Prepare(tc.Root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := repoRoot()
	plain, err := tc.ExportPath(dir, "runtime")
	if err != nil {
		t.Fatal(err)
	}
	patched, err := tc.ExportPath(dir, "runtime", "-overlay="+overlayPath)
	if err != nil {
		t.Fatal(err)
	}
	if plain == patched {
		t.Fatalf("overlay did not change the runtime build: %s", plain)
	}
}
