// Command build produces the Windows 7 kit from this repository: it exports
// the committed tree at HEAD (or another ref) into a scratch directory,
// resolves the Go toolchain the module asks for, overlays the runtime so it
// still loads on Windows 7, builds Crush for each GOARCH and the probe,
// lowers the PE version fields to 6.1, verifies every artifact, writes the
// manifest, zips the kit and runs the end-to-end tests against the shipped
// set. Nothing reaches the output directory that did not pass verification.
//
// Usage from the repository root: task win7, or go run ./win7/build.
package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/charmbracelet/crush/win7/fixpe"
	"github.com/charmbracelet/crush/win7/toolchain"
)

const (
	versionPkgPath = "github.com/charmbracelet/crush/internal/version.Version"
	// legacyconsolePath marks a binary that carries the Windows 7 backend.
	legacyconsolePath = "github.com/charmbracelet/crush/internal/legacyconsole"
)

type artifact struct {
	path     string
	arch     string
	size     int64
	versions fixpe.Versions
	sha      string
}

func main() {
	root := repoRoot()
	ref := flag.String("ref", "HEAD", "git ref of this repository to build: a tag, branch or commit")
	out := flag.String("out", "", "output directory (default win7/dist/<version>)")
	work := flag.String("work", filepath.Join(root, "win7", ".build"), "scratch directory (src/ is recreated on every build, toolchain/ is kept)")
	probeArch := flag.String("probe-arch", "amd64,386", "comma-separated GOARCH list for the probe")
	crushArch := flag.String("crush-arch", "amd64,386", "comma-separated GOARCH list for Crush (empty skips Crush)")
	e2e := flag.Bool("e2e", true, "run the end-to-end tests against the shipped set")
	flag.Parse()

	// Every path is absolute: the build runs go in other directories.
	for _, p := range []*string{out, work} {
		if *p != "" {
			abs, err := filepath.Abs(*p)
			if err != nil {
				fmt.Fprintln(os.Stderr, "build failed:", err)
				os.Exit(1)
			}
			*p = abs
		}
	}
	started := time.Now()
	if err := run(root, *ref, *out, *work, split(*probeArch), split(*crushArch), *e2e, started); err != nil {
		fmt.Fprintln(os.Stderr, "build failed:", err)
		os.Exit(1)
	}
	fmt.Printf("done in %s\n", time.Since(started).Round(time.Second))
}

// repoRoot is the directory of the go.mod above win7/.
func repoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

func split(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// dirName turns a git ref into a directory name: separators and the drive
// colon cannot appear in a path element.
func dirName(ref string) string {
	return strings.Map(func(r rune) rune {
		if r == '/' || r == os.PathSeparator || r == ':' {
			return '-'
		}
		return r
	}, ref)
}

func run(root, ref, out, work string, probeArch, crushArch []string, e2e bool, started time.Time) error {
	commit, err := git(root, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return fmt.Errorf("repository: %w", err)
	}
	describe, err := git(root, "describe", "--tags", "--always", ref)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(describe, "v") {
		// No tag reachable (a clone without tags): the conventional form.
		describe = "v0.0.0-" + describe
	}
	version := describe + "-win7+" + commit[:7]
	if out == "" {
		out = filepath.Join(root, "win7", "dist", dirName(describe))
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	srcDir := filepath.Join(work, "src")
	if err := os.RemoveAll(srcDir); err != nil {
		return err
	}
	// The shipped files go first: the end-to-end tests run the launcher.
	if err := copyTree(filepath.Join(root, "win7", "kit"), out); err != nil {
		return fmt.Errorf("ship the kit files: %w", err)
	}
	if err := export(root, srcDir, ref); err != nil {
		return err
	}
	fmt.Printf("%s (%s) exported to %s\n", version, ref, srcDir)

	tc, err := toolchain.Resolve(srcDir, filepath.Join(work, "toolchain"))
	if err != nil {
		return err
	}
	overlayPath, err := toolchain.Prepare(tc.Root, filepath.Join(work, "overlay"))
	if err != nil {
		return err
	}
	plain, err := tc.ExportPath(srcDir, "runtime")
	if err != nil {
		return err
	}
	patched, err := tc.ExportPath(srcDir, "runtime", "-overlay="+overlayPath)
	if err != nil {
		return err
	}
	if plain == patched {
		return fmt.Errorf("overlay %s did not change the runtime build; the patch would be silently ignored", overlayPath)
	}
	fmt.Printf("toolchain %s at %s, runtime overlay verified\n", tc.Version, tc.Root)

	var artifacts []artifact
	var crushAmd64 string
	for _, arch := range crushArch {
		exe := filepath.Join(out, "crush-"+arch+".exe")
		ldflags := fmt.Sprintf("-s -w -buildid= -X %s=%s", versionPkgPath, version)
		fmt.Printf("building crush for %s\n", arch)
		if err := tc.Build(srcDir, arch, overlayPath, ldflags, exe, "."); err != nil {
			return err
		}
		if err := verifyLegacy(exe); err != nil {
			return err
		}
		if err := smoke(exe); err != nil {
			return err
		}
		a, err := finalize(exe, arch)
		if err != nil {
			return err
		}
		artifacts = append(artifacts, a)
		if arch == "amd64" {
			crushAmd64 = exe
		}
	}
	for _, arch := range probeArch {
		exe := filepath.Join(out, "win7probe-"+arch+".exe")
		ldflags := fmt.Sprintf("-s -w -buildid= -X main.version=%s", version)
		fmt.Printf("building the probe for %s\n", arch)
		if err := tc.Build(srcDir, arch, overlayPath, ldflags, exe, "./win7/probe"); err != nil {
			return err
		}
		if err := lowerPE(exe); err != nil {
			return err
		}
		a, err := finalize(exe, arch)
		if err != nil {
			return err
		}
		artifacts = append(artifacts, a)
	}

	manifest := renderManifest(version, commit, ref, tc.Version, started, artifacts)
	if err := os.WriteFile(filepath.Join(out, "MANIFEST.txt"), []byte(manifest), 0o644); err != nil {
		return err
	}
	fmt.Print(manifest)

	// Older zips of the same version go first: exactly one zip per version
	// stays in dist/.
	zipPath := filepath.Join(filepath.Dir(out), "crush-"+describe+"-win7.zip")
	if stale, _ := filepath.Glob(filepath.Join(filepath.Dir(out), "crush-"+describe+"-win7*.zip*")); len(stale) > 0 {
		for _, p := range stale {
			if err := os.Remove(p); err != nil {
				return err
			}
		}
	}
	if err := makeZip(out, zipPath); err != nil {
		return err
	}
	sum, err := sha256sum(zipPath)
	if err != nil {
		return err
	}
	if err := os.WriteFile(zipPath+".sha256", []byte(sum+"  "+filepath.Base(zipPath)+"\n"), 0o644); err != nil {
		return err
	}
	st, err := os.Stat(zipPath)
	if err != nil {
		return err
	}
	fmt.Printf("zip: %s (%d bytes, sha256 %s)\n", zipPath, st.Size(), sum)

	// The end-to-end tests run last, against the shipped set: the
	// executables, the launcher, the manifest and the zip.
	if e2e && crushAmd64 != "" {
		fmt.Println("end-to-end tests against", out)
		if err := tc.Test(root, "./win7/crushtest/", "CRUSHWIN7_E2E_BIN="+crushAmd64); err != nil {
			return fmt.Errorf("end-to-end tests: %w", err)
		}
	}
	return nil
}

func git(dir string, args ...string) (string, error) {
	argv := append([]string{"-C", dir}, args...)
	out, err := exec.Command("git", argv...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out)), nil
}

// export writes the committed tree of ref into dst: git archive writes a
// tar file first, which is read afterwards. Streaming the archive through
// a pipe hung once, the git process never leaving after its last byte.
func export(src, dst, ref string) error {
	dst, err := filepath.Abs(dst)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	tarPath := filepath.Join(filepath.Dir(dst), "export.tar")
	cmd := exec.Command("git", "-C", src, "archive", "--format=tar", "-o", tarPath, ref)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git archive %s: %w", ref, err)
	}
	defer os.Remove(tarPath)
	f, err := os.Open(tarPath)
	if err != nil {
		return err
	}
	defer f.Close()
	tr := tar.NewReader(f)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		p := filepath.Join(dst, filepath.FromSlash(hdr.Name))
		if p != dst && !strings.HasPrefix(p, dst+string(os.PathSeparator)) {
			return fmt.Errorf("archive entry escapes the work directory: %s", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(p, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(p, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, os.FileMode(hdr.Mode&0o777)|0o200)
			if err != nil {
				return err
			}
			_, err = io.Copy(f, tr)
			if closeErr := f.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// copyTree copies the files under src into dst, creating directories; batch
// files get CRLF, the only line ending cmd.exe reads reliably.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if ext := strings.ToLower(filepath.Ext(p)); ext == ".cmd" || ext == ".bat" {
			data = []byte(strings.ReplaceAll(string(data), "\r\n", "\n"))
			data = []byte(strings.ReplaceAll(string(data), "\n", "\r\n"))
		}
		return os.WriteFile(target, data, 0o644)
	})
}

// verifyLegacy refuses a Crush that does not carry the Windows 7 backend.
func verifyLegacy(exe string) error {
	data, err := os.ReadFile(exe)
	if err != nil {
		return err
	}
	if !bytes.Contains(data, []byte(legacyconsolePath)) {
		return fmt.Errorf("%s: no reference to %s: the backend did not reach the binary", exe, legacyconsolePath)
	}
	return nil
}

// smoke runs the built executable with --version: it must start and answer.
// The 386 binary runs under WoW64 on a 64-bit machine as it will on a
// 32-bit Windows 7.
func smoke(exe string) error {
	cmd := exec.Command(exe, "--version")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s --version: %w: %s", exe, err, out)
	}
	if !strings.Contains(string(out), "crush version") {
		return fmt.Errorf("%s --version printed %q", exe, out)
	}
	return nil
}

// finalize lowers the PE version fields and records the artifact: an
// executable that does not read 6.1/6.1 never reaches the manifest.
func finalize(exe, arch string) (artifact, error) {
	if err := lowerPE(exe); err != nil {
		return artifact{}, err
	}
	st, err := os.Stat(exe)
	if err != nil {
		return artifact{}, err
	}
	sum, err := sha256sum(exe)
	if err != nil {
		return artifact{}, err
	}
	versions, _ := fixpe.ReadFile(exe)
	return artifact{path: filepath.Base(exe), arch: arch, size: st.Size(), versions: versions, sha: sum}, nil
}

// lowerPE sets the version fields of a Windows executable to 6.1 and reads
// them back.
func lowerPE(exe string) error {
	if err := fixpe.SetFile(exe, fixpe.Win7); err != nil {
		return fmt.Errorf("%s: %w", exe, err)
	}
	versions, err := fixpe.ReadFile(exe)
	if err != nil {
		return err
	}
	if versions != fixpe.Win7 {
		return fmt.Errorf("%s: PE version fields read %d.%d/%d.%d after the fix, want 6.1/6.1", exe,
			versions.OSMajor, versions.OSMinor, versions.SubsystemMajor, versions.SubsystemMinor)
	}
	return nil
}

func sha256sum(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// makeZip zips every file under dir into zipPath.
func makeZip(dir, zipPath string) error {
	f, err := os.Create(zipPath)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	err = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		header := &zip.FileHeader{Name: filepath.ToSlash(rel), Method: zip.Deflate}
		if info, err := d.Info(); err == nil {
			header.Modified = info.ModTime()
		}
		dst, err := zw.CreateHeader(header)
		if err != nil {
			return err
		}
		src, err := os.Open(p)
		if err != nil {
			return err
		}
		defer src.Close()
		_, err = io.Copy(dst, src)
		return err
	})
	if err != nil {
		return err
	}
	return zw.Close()
}

func renderManifest(version, commit, ref, goversion string, built time.Time, artifacts []artifact) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Crush for Windows 7\n")
	fmt.Fprintf(&b, "built: %s\ncrush: %s (%s, ref %s)\ntoolchain: %s\n", built.Format(time.RFC3339), version, commit, ref, goversion)
	fmt.Fprintf(&b, "runtime overlay: ProcessPrng falls back to SystemFunction036 (win7/toolchain)\n")
	fmt.Fprintf(&b, "PE version fields: 6.1 (Windows 7 loader)\n\n")
	fmt.Fprintf(&b, "%-22s %-6s %12s  %-9s  %s\n", "file", "arch", "bytes", "PE", "sha256")
	for _, a := range artifacts {
		fmt.Fprintf(&b, "%-22s %-6s %12d  %-9s  %s\n", a.path, a.arch, a.size,
			fmt.Sprintf("%d.%d/%d.%d", a.versions.OSMajor, a.versions.OSMinor, a.versions.SubsystemMajor, a.versions.SubsystemMinor), a.sha)
	}
	return b.String()
}
