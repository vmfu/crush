package fixpe

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// syntheticPE builds a small but complete PE image (headers and one section)
// whose version fields read 10.0/10.0, so that debug/pe can parse it too:
// the standard library is the ground truth for the field offsets.
func syntheticPE(tb testing.TB, magic uint16) []byte {
	tb.Helper()
	const (
		peOff     = 0x80
		optOff    = peOff + 24
		optSize   = 240 // PE32+; PE32 uses 224 and the section follows earlier
		sectOff64 = optOff + optSize
		sectOff32 = optOff + 224
	)
	b := make([]byte, 1024)
	copy(b, "MZ")
	binary.LittleEndian.PutUint32(b[0x3c:], peOff)
	copy(b[peOff:], "PE\x00\x00")
	machine := uint16(0x14c)
	sizeOpt := uint16(224)
	sectOff := sectOff32
	if magic == pe32PlusMagic {
		machine, sizeOpt, sectOff = 0x8664, optSize, sectOff64
	}
	binary.LittleEndian.PutUint16(b[peOff+4:], machine)  // Machine
	binary.LittleEndian.PutUint16(b[peOff+6:], 1)        // NumberOfSections
	binary.LittleEndian.PutUint16(b[peOff+20:], sizeOpt) // SizeOfOptionalHeader
	binary.LittleEndian.PutUint16(b[peOff+22:], 0x22)    // Characteristics: EXECUTABLE_IMAGE | LARGE_ADDRESS_AWARE
	binary.LittleEndian.PutUint16(b[optOff:], magic)
	binary.LittleEndian.PutUint32(b[optOff+20:], 0x1000) // BaseOfCode
	binary.LittleEndian.PutUint32(b[optOff+56:], 0x2000) // SizeOfImage
	binary.LittleEndian.PutUint32(b[optOff+60:], 0x200)  // SizeOfHeaders
	binary.LittleEndian.PutUint16(b[optOff+68:], 3)      // Subsystem: CUI
	numRvaOff := 92                                      // NumberOfRvaAndSizes: 16 empty data directories follow
	if magic == pe32PlusMagic {
		numRvaOff = 108
	}
	binary.LittleEndian.PutUint32(b[optOff+numRvaOff:], 16)
	osOff, subOff := fieldOffsets()
	for _, o := range []int{optOff + osOff, optOff + subOff} {
		binary.LittleEndian.PutUint16(b[o:], 10)
	}
	// One section header at the end of the optional header.
	copy(b[sectOff:], ".text")
	binary.LittleEndian.PutUint32(b[sectOff+8:], 0x1000)  // VirtualSize
	binary.LittleEndian.PutUint32(b[sectOff+12:], 0x1000) // VirtualAddress
	binary.LittleEndian.PutUint32(b[sectOff+16:], 0x200)  // SizeOfRawData
	binary.LittleEndian.PutUint32(b[sectOff+20:], 0x200)  // PointerToRawData
	return b
}

func debugPEVersions(tb testing.TB, path string) Versions {
	tb.Helper()
	f, err := pe.Open(path)
	if err != nil {
		tb.Fatalf("debug/pe cannot parse the synthetic image: %v", err)
	}
	defer f.Close()
	switch h := f.OptionalHeader.(type) {
	case *pe.OptionalHeader64:
		return Versions{h.MajorOperatingSystemVersion, h.MinorOperatingSystemVersion, h.MajorSubsystemVersion, h.MinorSubsystemVersion}
	case *pe.OptionalHeader32:
		return Versions{h.MajorOperatingSystemVersion, h.MinorOperatingSystemVersion, h.MajorSubsystemVersion, h.MinorSubsystemVersion}
	}
	tb.Fatalf("unexpected optional header type %T", f.OptionalHeader)
	return Versions{}
}

func TestRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name  string
		magic uint16
	}{{"pe32plus", pe32PlusMagic}, {"pe32", pe32Magic}} {
		t.Run(tc.name, func(t *testing.T) {
			img := syntheticPE(t, tc.magic)
			path := filepath.Join(t.TempDir(), "app.exe")
			if err := os.WriteFile(path, img, 0o644); err != nil {
				t.Fatal(err)
			}
			if got, want := debugPEVersions(t, path), (Versions{10, 0, 10, 0}); got != want {
				t.Fatalf("debug/pe reads %v before the fix, want %v", got, want)
			}
			got, err := ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != (Versions{10, 0, 10, 0}) {
				t.Fatalf("read %v, want 10.0/10.0", got)
			}
			wantMachine := uint16(0x14c)
			if tc.magic == pe32PlusMagic {
				wantMachine = 0x8664
			}
			if machine, err := Machine(bytes.NewReader(img)); err != nil || machine != wantMachine {
				t.Fatalf("machine = %#x, %v", machine, err)
			}
			if err := SetFile(path, Win7); err != nil {
				t.Fatal(err)
			}
			if got, err = ReadFile(path); err != nil || got != Win7 {
				t.Fatalf("after SetFile read %v, %v; want %v", got, err, Win7)
			}
			if got := debugPEVersions(t, path); got != Win7 {
				t.Fatalf("debug/pe reads %v after the fix, want %v", got, Win7)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			osOff, subOff := fieldOffsets()
			optOff := int(binary.LittleEndian.Uint32(img[0x3c:])) + 24
			for i := range img {
				inFields := (i >= optOff+osOff && i < optOff+osOff+4) || (i >= optOff+subOff && i < optOff+subOff+4)
				if !inFields && after[i] != img[i] {
					t.Fatalf("byte %d changed outside the version fields", i)
				}
			}
		})
	}
}

// TestAgainstTestBinary cross-checks the offsets on the running test binary.
func TestAgainstTestBinary(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	got, err := ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if want := debugPEVersions(t, self); got != want {
		t.Fatalf("fixpe reads %v, debug/pe reads %v", got, want)
	}
}

func TestRejectsNonPE(t *testing.T) {
	if _, err := Read(bytes.NewReader([]byte("not a program at all, definitely not"))); !errors.Is(err, ErrNotPE) {
		t.Fatalf("err = %v, want ErrNotPE", err)
	}
	img := syntheticPE(t, pe32PlusMagic)
	optOff := int(binary.LittleEndian.Uint32(img[0x3c:])) + 24
	binary.LittleEndian.PutUint16(img[optOff:], 0x999)
	if _, err := Read(bytes.NewReader(img)); !errors.Is(err, ErrNotPE) {
		t.Fatalf("err = %v, want ErrNotPE for unknown magic", err)
	}
}
