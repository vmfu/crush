// Package fixpe inspects and lowers the Windows version fields of PE
// executables.
//
// Go 1.27 links every Windows binary with subsystem version 10.0, which the
// Windows 7 loader rejects before main starts. The runtime itself still runs
// on Windows 7 (see the toolchain overlay), so after linking the four version
// fields are set to 6.1. Nothing else in the image changes.
package fixpe

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

// Versions holds the four Windows version fields of the PE optional header.
type Versions struct {
	OSMajor        uint16
	OSMinor        uint16
	SubsystemMajor uint16
	SubsystemMinor uint16
}

// Win7 is the highest version the Windows 7 loader accepts.
var Win7 = Versions{6, 1, 6, 1}

var ErrNotPE = errors.New("not a PE executable")

const (
	pe32Magic     = 0x10b
	pe32PlusMagic = 0x20b
	headerRead    = 1 << 16
)

// fieldOffsets returns the offsets of MajorOperatingSystemVersion and
// MajorSubsystemVersion inside the optional header. PE32 has BaseOfData
// where PE32+ has the upper half of ImageBase, so both layouts agree here.
func fieldOffsets() (osOff, subOff int) {
	return 40, 48
}

func optionalHeader(b []byte) (off int, isPE32Plus bool, err error) {
	if len(b) < 0x40 || !bytes.Equal(b[:2], []byte("MZ")) {
		return 0, false, ErrNotPE
	}
	pe := int(binary.LittleEndian.Uint32(b[0x3c:]))
	if pe < 0 || pe+26 > len(b) || !bytes.Equal(b[pe:pe+4], []byte("PE\x00\x00")) {
		return 0, false, ErrNotPE
	}
	off = pe + 24
	switch binary.LittleEndian.Uint16(b[off:]) {
	case pe32PlusMagic:
		return off, true, nil
	case pe32Magic:
		return off, false, nil
	}
	return 0, false, fmt.Errorf("%w: unknown optional header magic", ErrNotPE)
}

func readHead(r io.ReaderAt) ([]byte, error) {
	head := make([]byte, headerRead)
	n, err := r.ReadAt(head, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return head[:n], nil
}

// Machine returns the PE machine type: 0x8664 is amd64, 0x14c is i386.
func Machine(r io.ReaderAt) (uint16, error) {
	head, err := readHead(r)
	if err != nil {
		return 0, err
	}
	off, _, err := optionalHeader(head)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint16(head[off-20:]), nil
}

// Read returns the version fields of a PE image.
func Read(r io.ReaderAt) (Versions, error) {
	head, err := readHead(r)
	if err != nil {
		return Versions{}, err
	}
	off, _, err := optionalHeader(head)
	if err != nil {
		return Versions{}, err
	}
	osOff, subOff := fieldOffsets()
	if off+subOff+4 > len(head) {
		return Versions{}, ErrNotPE
	}
	get := func(o int) uint16 { return binary.LittleEndian.Uint16(head[off+o:]) }
	return Versions{get(osOff), get(osOff + 2), get(subOff), get(subOff + 2)}, nil
}

// ReadFile returns the version fields of the PE file at path.
func ReadFile(path string) (Versions, error) {
	f, err := os.Open(path)
	if err != nil {
		return Versions{}, err
	}
	defer f.Close()
	return Read(f)
}

// SetFile writes the version fields into the PE file at path in place.
func SetFile(path string, v Versions) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()

	head, err := readHead(f)
	if err != nil {
		return err
	}
	off, _, err := optionalHeader(head)
	if err != nil {
		return err
	}
	osOff, subOff := fieldOffsets()
	if off+subOff+4 > len(head) {
		return ErrNotPE
	}
	for _, w := range []struct {
		off int
		val uint16
	}{
		{off + osOff, v.OSMajor},
		{off + osOff + 2, v.OSMinor},
		{off + subOff, v.SubsystemMajor},
		{off + subOff + 2, v.SubsystemMinor},
	} {
		var b [2]byte
		binary.LittleEndian.PutUint16(b[:], w.val)
		if _, err := f.WriteAt(b[:], int64(w.off)); err != nil {
			return err
		}
	}
	return f.Sync()
}
