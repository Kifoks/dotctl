//go:build windows

package main

import (
	"debug/pe"
	"encoding/binary"
	"os"
	"strings"
	"testing"
)

// TestEmbeddedManifest proves the .rsrc section produced by internal/rsrcgen
// survived linking and carries an RT_MANIFEST resource with the long-path and
// asInvoker declarations. The test binary itself includes the same .syso.
func TestEmbeddedManifest(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f, err := pe.Open(exe)
	if err != nil {
		t.Fatalf("open test binary: %v", err)
	}
	defer f.Close()

	var rsrc *pe.Section
	for _, s := range f.Sections {
		if s.Name == ".rsrc" {
			rsrc = s
			break
		}
	}
	if rsrc == nil {
		t.Fatal("test binary has no .rsrc section; the .syso was not linked")
	}
	data, err := rsrc.Data()
	if err != nil {
		t.Fatal(err)
	}

	manifest, ok := findManifest(data, rsrc.VirtualAddress)
	if !ok {
		t.Fatal("RT_MANIFEST resource not found")
	}
	for _, want := range []string{"longPathAware", "asInvoker"} {
		if !strings.Contains(string(manifest), want) {
			t.Errorf("manifest does not contain %q:\n%s", want, manifest)
		}
	}
}

// findManifest walks the three-level resource tree (type -> id -> data entry)
// and returns the manifest bytes.
func findManifest(section []byte, sectionRVA uint32) ([]byte, bool) {
	typeDir, ok := resourceSubdir(section, 0, 24) // RT_MANIFEST
	if !ok {
		return nil, false
	}
	dataEntryOff, ok := resourceSubdir(section, typeDir, 1)
	if !ok {
		return nil, false
	}
	if dataEntryOff+16 > len(section) {
		return nil, false
	}
	rva := binary.LittleEndian.Uint32(section[dataEntryOff:])
	size := binary.LittleEndian.Uint32(section[dataEntryOff+4:])
	if rva < sectionRVA {
		return nil, false
	}
	off := int(rva - sectionRVA)
	if off < 0 || off+int(size) > len(section) {
		return nil, false
	}
	return section[off : off+int(size)], true
}

// resourceSubdir returns the offset of the entry with the given id inside the
// directory at dirOff, expecting it to point at another directory.
func resourceSubdir(section []byte, dirOff int, id uint32) (int, bool) {
	if dirOff+16 > len(section) {
		return 0, false
	}
	named := int(binary.LittleEndian.Uint16(section[dirOff+12:]))
	ids := int(binary.LittleEndian.Uint16(section[dirOff+14:]))
	for i := 0; i < named+ids; i++ {
		off := dirOff + 16 + i*8
		if off+8 > len(section) {
			return 0, false
		}
		name := binary.LittleEndian.Uint32(section[off:])
		value := binary.LittleEndian.Uint32(section[off+4:])
		if name == id && value&0x80000000 != 0 {
			return int(value & 0x7fffffff), true
		}
	}
	return 0, false
}
