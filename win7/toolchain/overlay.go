// Package toolchain prepares a "go build -overlay" that keeps the Go runtime
// loadable on Windows 7.
//
// Go 1.22+ takes random bytes from bcryptprimitives!ProcessPrng without a
// nil check, and the function is not exported before Windows 8. The overlay
// makes the runtime fall back to advapi32!SystemFunction036 (RtlGenRandom),
// which has the same stdcall(buf, len) -> BYTE shape. The patch is applied to
// a copy of the toolchain source at build time, so a toolchain upgrade cannot
// leave a stale patched file behind: a missing anchor fails the build.
package toolchain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Toolchain is a Go installation the kit may patch with a build overlay.
type Toolchain struct {
	Root    string // GOROOT
	Go      string // the go executable
	Version string // GOVERSION, for example go1.27.0
}

type patch struct {
	rel    string // file under GOROOT/src
	anchor string // exact text that must occur exactly once
	with   string // its replacement
}

var patches = []patch{
	{
		rel: "runtime/os_windows.go",
		anchor: "	bcryptPrimitives := windowsLoadSystemLib(bcryptprimitivesdll[:])\n" +
			"	if bcryptPrimitives == 0 {\n" +
			"		throw(\"bcryptprimitives.dll not found\")\n" +
			"	}\n" +
			"	_ProcessPrng = windowsFindfunc(bcryptPrimitives, []byte(\"ProcessPrng\\000\"))",
		with: "	bcryptPrimitives := windowsLoadSystemLib(bcryptprimitivesdll[:])\n" +
			"	_ProcessPrng = nil\n" +
			"	if bcryptPrimitives != 0 {\n" +
			"		_ProcessPrng = windowsFindfunc(bcryptPrimitives, []byte(\"ProcessPrng\\000\"))\n" +
			"	}\n" +
			"	if _ProcessPrng == nil {\n" +
			"		// Windows 7 has no ProcessPrng. RtlGenRandom (SystemFunction036) has\n" +
			"		// the same stdcall(buf, len) -> BYTE shape, so callers need no change.\n" +
			"		advapi32dll := [...]uint16{'a', 'd', 'v', 'a', 'p', 'i', '3', '2', '.', 'd', 'l', 'l', 0}\n" +
			"		if advapi := windowsLoadSystemLib(advapi32dll[:]); advapi != 0 {\n" +
			"			_ProcessPrng = windowsFindfunc(advapi, []byte(\"SystemFunction036\\000\"))\n" +
			"		}\n" +
			"	}\n" +
			"	if _ProcessPrng == nil {\n" +
			"		throw(\"no system random source: ProcessPrng and SystemFunction036 are missing\")\n" +
			"	}",
	},
	{
		rel: "internal/syscall/windows/zsyscall_windows.go",
		anchor: "func ProcessPrng(buf []byte) (err error) {\n" +
			"	var _p0 *byte\n" +
			"	if len(buf) > 0 {\n" +
			"		_p0 = &buf[0]\n" +
			"	}\n" +
			"	r1, _, e1 := syscall.SyscallN(procProcessPrng.Addr(), uintptr(unsafe.Pointer(_p0)), uintptr(len(buf)))\n" +
			"	if r1 == 0 {\n" +
			"		err = errnoErr(e1)\n" +
			"	}\n" +
			"	return\n" +
			"}",
		with: "var procSystemFunction036 = modadvapi32.NewProc(\"SystemFunction036\")\n" +
			"\n" +
			"func ProcessPrng(buf []byte) (err error) {\n" +
			"	var _p0 *byte\n" +
			"	if len(buf) > 0 {\n" +
			"		_p0 = &buf[0]\n" +
			"	}\n" +
			"	proc := procProcessPrng\n" +
			"	if findErr := proc.Find(); findErr != nil {\n" +
			"		// Windows 7 has no ProcessPrng: RtlGenRandom has the same signature.\n" +
			"		proc = procSystemFunction036\n" +
			"	}\n" +
			"	r1, _, e1 := syscall.SyscallN(proc.Addr(), uintptr(unsafe.Pointer(_p0)), uintptr(len(buf)))\n" +
			"	if r1 == 0 {\n" +
			"		err = errnoErr(e1)\n" +
			"	}\n" +
			"	return\n" +
			"}",
	},
}

// Resolve returns the toolchain the module in dir selects. A toolchain the
// go command downloaded on demand lives below GOMODCACHE, where
// "go build -overlay" refuses replacements ("Files beneath GOMODCACHE must
// not be replaced"), so it is copied once into cacheDir/<version> and used
// from there. An installed toolchain is used in place.
func Resolve(dir, cacheDir string) (*Toolchain, error) {
	root, err := goEnv(dir, "GOROOT")
	if err != nil {
		return nil, err
	}
	modcache, err := goEnv(dir, "GOMODCACHE")
	if err != nil {
		return nil, err
	}
	version, err := goEnv(dir, "GOVERSION")
	if err != nil {
		return nil, err
	}
	t := &Toolchain{Root: root, Go: filepath.Join(root, "bin", "go.exe"), Version: version}
	if under(root, modcache) {
		t.Root = filepath.Join(cacheDir, version)
		t.Go = filepath.Join(t.Root, "bin", "go.exe")
		if err := moduleBoundary(cacheDir); err != nil {
			return nil, err
		}
		copied, err := copyTree(root, t.Root)
		if err != nil {
			return nil, fmt.Errorf("copy toolchain %s out of the module cache: %w", version, err)
		}
		if copied {
			fmt.Printf("toolchain %s copied to %s\n", version, t.Root)
		}
	}
	// From here on the toolchain reports about itself through its own binary
	// with GOTOOLCHAIN=local, so a stale GOROOT or GOTOOLCHAIN in the
	// environment cannot divert the build to another installation.
	if v, err := t.env("GOVERSION"); err != nil {
		return nil, err
	} else {
		t.Version = v
	}
	return t, nil
}

// moduleBoundary drops a go.mod into a work directory so that "go vet ./..."
// and "go test ./..." of the kit do not walk into the Go sources copied
// there (overlay copies, a whole toolchain).
func moduleBoundary(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, "go.mod")
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	const boundary = `module work

go 1.27.0
`
	return os.WriteFile(path, []byte(boundary), 0o644)
}

// under reports whether path is inside dir.
func under(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	rel = strings.ToLower(rel)
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel)
}

// copyTree copies src to dst file by file. It does nothing when dst already
// holds the same VERSION and a go executable. Module cache files are
// read-only; the copies are made writable. It reports whether anything was
// copied.
func copyTree(src, dst string) (bool, error) {
	srcVersion, err := os.ReadFile(filepath.Join(src, "VERSION"))
	if err != nil {
		return false, err
	}
	dstVersion, dstErr := os.ReadFile(filepath.Join(dst, "VERSION"))
	goExists, _ := os.Stat(filepath.Join(dst, "bin", "go.exe"))
	if dstErr == nil && goExists != nil && bytes.Equal(srcVersion, dstVersion) {
		return false, nil
	}
	err = filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, info.Mode().Perm()|0o200)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		if closeErr := out.Close(); err == nil {
			err = closeErr
		}
		return err
	})
	return err == nil, err
}

// goEnv asks the go command on PATH for the given variables inside dir.
func goEnv(dir string, names ...string) (string, error) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		return "", fmt.Errorf("go command not found: %w", err)
	}
	t := &Toolchain{Go: goBin}
	return t.run(dir, nil, append([]string{"env"}, names...)...)
}

func (t *Toolchain) command(dir string, extraEnv []string, args ...string) *exec.Cmd {
	cmd := exec.Command(t.Go, args...)
	cmd.Dir = dir
	// A GOROOT or GOTOOLCHAIN inherited from the parent (go run sets GOROOT of
	// its own toolchain) would override the choice made here, so both are
	// removed before the toolchain's own values go in.
	env := make([]string, 0, len(os.Environ())+2)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GOROOT=") || strings.HasPrefix(kv, "GOTOOLCHAIN=") {
			continue
		}
		env = append(env, kv)
	}
	if t.Root != "" {
		env = append(env, "GOROOT="+t.Root, "GOTOOLCHAIN=local")
	} else {
		// Discovery: let the go command select the toolchain the module asks for.
		env = append(env, "GOTOOLCHAIN=auto")
	}
	cmd.Env = append(env, extraEnv...)
	return cmd
}

func (t *Toolchain) run(dir string, extraEnv []string, args ...string) (string, error) {
	cmd := t.command(dir, extraEnv, args...)
	// Only stdout is the answer: a toolchain download notice ("go: downloading
	// go1.27.4") goes to stderr and must not become part of a version or path.
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go %s in %s: %w\n%s%s", strings.Join(args, " "), dir, err, out, stderr.String())
	}
	return strings.TrimSpace(string(out)), nil
}

func (t *Toolchain) env(name string) (string, error) {
	return t.run("", nil, "env", name)
}

// Build runs "go build" for windows/goarch with the overlay and the given
// ldflags, writing target to exe.
func (t *Toolchain) Build(dir, goarch, overlayPath, ldflags, exe, target string) error {
	// VCS stamping stays off: Go derives a pseudo-version from it and
	// programs such as Crush prefer that over the version the ldflags set.
	cmd := t.command(dir, []string{"CGO_ENABLED=0", "GOOS=windows", "GOARCH=" + goarch},
		"build", "-trimpath", "-buildvcs=false", "-overlay", overlayPath, "-ldflags", ldflags, "-o", exe, target)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// Test runs "go test -count=1 -v" of pkg inside dir with extra environment.
func (t *Toolchain) Test(dir, pkg string, extraEnv ...string) error {
	cmd := t.command(dir, extraEnv, "test", "-count=1", "-v", pkg)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// ExportPath returns the path of the compiled export data of package pkg as
// built with the given extra go command arguments. Two different paths mean
// the build of pkg differs, which is how the build verifies that the overlay
// really reached the runtime.
func (t *Toolchain) ExportPath(dir, pkg string, args ...string) (string, error) {
	argv := append([]string{"list", "-export", "-f", "{{.Export}}"}, args...)
	argv = append(argv, pkg)
	return t.run(dir, nil, argv...)
}

// Prepare writes the patched copies into workDir and returns the path of the
// overlay JSON to pass to "go build -overlay".
func Prepare(goroot, workDir string) (string, error) {
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return "", err
	}
	if err := moduleBoundary(workDir); err != nil {
		return "", err
	}
	replace := map[string]string{}
	for _, p := range patches {
		orig := filepath.Join(goroot, "src", filepath.FromSlash(p.rel))
		src, err := os.ReadFile(orig)
		if err != nil {
			return "", err
		}
		if n := bytes.Count(src, []byte(p.anchor)); n != 1 {
			return "", fmt.Errorf("%s: anchor found %d times, expected exactly 1; the toolchain at %s changed, update the overlay patch", p.rel, n, goroot)
		}
		dst := filepath.Join(workDir, filepath.Base(p.rel))
		if err := os.WriteFile(dst, bytes.Replace(src, []byte(p.anchor), []byte(p.with), 1), 0o644); err != nil {
			return "", err
		}
		replace[filepath.Clean(orig)] = filepath.Clean(dst)
	}
	data, err := json.MarshalIndent(map[string]map[string]string{"Replace": replace}, "", "  ")
	if err != nil {
		return "", err
	}
	overlayPath := filepath.Join(workDir, "overlay.json")
	return overlayPath, os.WriteFile(overlayPath, data, 0o644)
}
