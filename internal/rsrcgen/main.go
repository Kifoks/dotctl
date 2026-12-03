// Command rsrcgen builds the Windows resource object that embeds
// cmd/dotctl/dotctl.manifest into the executable.
//
// It exists so the build has no dependency on a separate resource compiler:
// dotctl needs a manifest declaring longPathAware and asInvoker, and the Go
// linker supports .rsrc sections directly. The generated file is a COFF object
// (amd64 or arm64) with one section containing the RT_MANIFEST resource.
//
// Usage:
//
//	go run ./internal/rsrcgen -manifest cmd/dotctl/dotctl.manifest \
//	    -arch amd64 -o cmd/dotctl/rsrc_windows_amd64.syso
package main

import (
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"os"
)

const (
	machineAMD64 = 0x8664
	machineARM64 = 0xAA64

	relAMD64ADDR32NB = 0x0003
	relARM64ADDR32NB = 0x0002

	scnCntInitializedData = 0x00000040
	scnMemRead            = 0x40000000

	symClassStatic = 3
)

// Resource layout, relative to the start of the .rsrc section:
//
//	0   root directory (16 bytes) + one ID entry (8)
//	24  type directory for RT_MANIFEST (16) + one ID entry (8)
//	48  IMAGE_RESOURCE_DATA_ENTRY (16) for resource id 1
//	72  manifest bytes
const (
	rootDirOffset        = 0
	typeDirOffset        = 24
	dataEntryOffset      = 48
	manifestOffset       = 72
	dataEntry            = 16
	directoryHeader      = 16
	directoryEntry       = 8
	resourceTypeManifest = 24
)

func main() {
	manifestPath := flag.String("manifest", "", "path to the application manifest XML")
	arch := flag.String("arch", "amd64", "target architecture: amd64 or arm64")
	out := flag.String("o", "", "output .syso path")
	flag.Parse()

	if *manifestPath == "" || *out == "" {
		_, _ = fmt.Fprintln(os.Stderr, "usage: rsrcgen -manifest FILE -arch amd64|arm64 -o OUTPUT")
		os.Exit(2)
	}
	manifest, err := os.ReadFile(*manifestPath)
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "rsrcgen: read manifest: %v\n", err)
		os.Exit(1)
	}
	obj, err := buildObject(manifest, *arch)
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "rsrcgen: %v\n", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*out, obj, 0o644); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "rsrcgen: write %s: %v\n", *out, err)
		os.Exit(1)
	}
}

// buildObject returns a COFF object with a single .rsrc section.
func buildObject(manifest []byte, arch string) ([]byte, error) {
	if len(manifest) == 0 {
		return nil, errors.New("manifest is empty")
	}
	var machine, relType uint16
	switch arch {
	case "amd64":
		machine, relType = machineAMD64, relAMD64ADDR32NB
	case "arm64":
		machine, relType = machineARM64, relARM64ADDR32NB
	default:
		return nil, fmt.Errorf("unsupported architecture %q (want amd64 or arm64)", arch)
	}

	data := buildResourceSection(manifest)
	for len(data)%4 != 0 {
		data = append(data, 0)
	}

	const (
		fileHeaderSize    = 20
		sectionHeaderSize = 40
		relocSize         = 10
		symbolSize        = 18
		auxSize           = 18
	)
	sectionDataOff := fileHeaderSize + sectionHeaderSize
	relocOff := sectionDataOff + len(data)
	symbolOff := relocOff + relocSize
	stringTable := []byte{4, 0, 0, 0} // only the length field

	obj := make([]byte, 0, symbolOff+2*(symbolSize)+auxSize+len(stringTable))

	// COFF file header.
	h := make([]byte, fileHeaderSize)
	binary.LittleEndian.PutUint16(h[0:], machine)
	binary.LittleEndian.PutUint16(h[2:], 1) // NumberOfSections
	binary.LittleEndian.PutUint32(h[4:], 0) // TimeDateStamp
	binary.LittleEndian.PutUint32(h[8:], uint32(symbolOff))
	binary.LittleEndian.PutUint32(h[12:], 2) // NumberOfSymbols: section + aux
	binary.LittleEndian.PutUint16(h[16:], 0) // SizeOfOptionalHeader
	binary.LittleEndian.PutUint16(h[18:], 0) // Characteristics
	obj = append(obj, h...)

	// Section header.
	sh := make([]byte, sectionHeaderSize)
	copy(sh[0:8], ".rsrc\x00\x00\x00")
	binary.LittleEndian.PutUint32(sh[8:], 0)                       // VirtualSize
	binary.LittleEndian.PutUint32(sh[12:], 0)                      // VirtualAddress
	binary.LittleEndian.PutUint32(sh[16:], uint32(len(data)))      // SizeOfRawData
	binary.LittleEndian.PutUint32(sh[20:], uint32(sectionDataOff)) // PointerToRawData
	binary.LittleEndian.PutUint32(sh[24:], uint32(relocOff))       // PointerToRelocations
	binary.LittleEndian.PutUint32(sh[28:], 0)                      // PointerToLinenumbers
	binary.LittleEndian.PutUint16(sh[32:], 1)                      // NumberOfRelocations
	binary.LittleEndian.PutUint16(sh[34:], 0)                      // NumberOfLinenumbers
	binary.LittleEndian.PutUint32(sh[36:], scnCntInitializedData|scnMemRead)
	obj = append(obj, sh...)

	// Section data.
	obj = append(obj, data...)

	// One relocation at the data entry's OffsetToData field. The field holds
	// the manifest's offset within the section; the Go linker adds the section
	// RVA because the relocation is R_PEIMAGEOFF (ADDR32NB).
	reloc := make([]byte, relocSize)
	binary.LittleEndian.PutUint32(reloc[0:], dataEntryOffset)
	binary.LittleEndian.PutUint32(reloc[4:], 0) // symbol index 0: the section
	binary.LittleEndian.PutUint16(reloc[8:], relType)
	obj = append(obj, reloc...)

	// Section symbol with one section-definition aux record.
	sym := make([]byte, symbolSize)
	copy(sym[0:8], ".rsrc\x00\x00\x00")
	binary.LittleEndian.PutUint32(sym[8:], 0)  // Value
	binary.LittleEndian.PutUint16(sym[12:], 1) // SectionNumber
	binary.LittleEndian.PutUint16(sym[14:], 0) // Type
	sym[16] = symClassStatic
	sym[17] = 1 // NumberOfAuxSymbols
	obj = append(obj, sym...)

	aux := make([]byte, auxSize)
	binary.LittleEndian.PutUint32(aux[0:], uint32(len(data))) // Length
	binary.LittleEndian.PutUint16(aux[4:], 1)                 // NumberOfRelocations
	binary.LittleEndian.PutUint16(aux[6:], 0)                 // NumberOfLinenumbers
	// CheckSum (4), Number (2), Selection (1), unused (3) stay zero.
	obj = append(obj, aux...)

	obj = append(obj, stringTable...)
	return obj, nil
}

// buildResourceSection lays out the RT_MANIFEST resource tree.
func buildResourceSection(manifest []byte) []byte {
	buf := make([]byte, manifestOffset)
	putDir := func(off int, named, ids uint16) {
		binary.LittleEndian.PutUint16(buf[off+12:], named)
		binary.LittleEndian.PutUint16(buf[off+14:], ids)
	}
	putDir(rootDirOffset, 0, 1)
	// Root entry: type RT_MANIFEST -> subdirectory at typeDirOffset.
	binary.LittleEndian.PutUint32(buf[rootDirOffset+directoryHeader:], resourceTypeManifest)
	binary.LittleEndian.PutUint32(buf[rootDirOffset+directoryHeader+4:], 0x80000000|typeDirOffset)

	putDir(typeDirOffset, 0, 1)
	// Type entry: resource id 1 -> data entry at dataEntryOffset.
	binary.LittleEndian.PutUint32(buf[typeDirOffset+directoryHeader:], 1)
	binary.LittleEndian.PutUint32(buf[typeDirOffset+directoryHeader+4:], 0x80000000|dataEntryOffset)

	// IMAGE_RESOURCE_DATA_ENTRY: OffsetToData is relocated; its initial value
	// is the addend the linker applies.
	binary.LittleEndian.PutUint32(buf[dataEntryOffset:], manifestOffset)
	binary.LittleEndian.PutUint32(buf[dataEntryOffset+4:], uint32(len(manifest)))
	binary.LittleEndian.PutUint32(buf[dataEntryOffset+8:], 0)  // CodePage
	binary.LittleEndian.PutUint32(buf[dataEntryOffset+12:], 0) // Reserved
	return append(buf, manifest...)
}
