// Generates a Windows amd64 COFF resource object (.syso) embedding an .ico file
// as RT_GROUP_ICON (ID 1) and RT_ICON (IDs 1..N) with zero external tools.
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
)

type iconDirEntry struct {
	Width      uint8
	Height     uint8
	ColorCount uint8
	Reserved   uint8
	Planes     uint16
	BitCount   uint16
	BytesInRes uint32
	ImageOff   uint32
}

func align4(v int) int {
	return (v + 3) &^ 3
}

func writeDirHeader(buf *bytes.Buffer, named, idCount uint16) {
	_ = binary.Write(buf, binary.LittleEndian, uint32(0)) // Characteristics
	_ = binary.Write(buf, binary.LittleEndian, uint32(0)) // TimeDateStamp
	_ = binary.Write(buf, binary.LittleEndian, uint16(0)) // MajorVersion
	_ = binary.Write(buf, binary.LittleEndian, uint16(0)) // MinorVersion
	_ = binary.Write(buf, binary.LittleEndian, named)
	_ = binary.Write(buf, binary.LittleEndian, idCount)
}

func writeDirEntry(buf *bytes.Buffer, id, offset uint32, isDir bool) {
	_ = binary.Write(buf, binary.LittleEndian, id)
	if isDir {
		offset |= 0x80000000
	}
	_ = binary.Write(buf, binary.LittleEndian, offset)
}

func buildRsrcCOFF(icoPath string) ([]byte, error) {
	raw, err := os.ReadFile(icoPath)
	if err != nil {
		return nil, err
	}
	if len(raw) < 6 {
		return nil, fmt.Errorf("invalid ico: too short")
	}
	reserved := binary.LittleEndian.Uint16(raw[0:2])
	typ := binary.LittleEndian.Uint16(raw[2:4])
	count := int(binary.LittleEndian.Uint16(raw[4:6]))
	if reserved != 0 || typ != 1 || count <= 0 || len(raw) < 6+count*16 {
		return nil, fmt.Errorf("unsupported ico header (reserved=%d type=%d count=%d)", reserved, typ, count)
	}

	entries := make([]iconDirEntry, count)
	images := make([][]byte, count)
	for i := 0; i < count; i++ {
		off := 6 + i*16
		entries[i] = iconDirEntry{
			Width:      raw[off],
			Height:     raw[off+1],
			ColorCount: raw[off+2],
			Reserved:   raw[off+3],
			Planes:     binary.LittleEndian.Uint16(raw[off+4 : off+6]),
			BitCount:   binary.LittleEndian.Uint16(raw[off+6 : off+8]),
			BytesInRes: binary.LittleEndian.Uint32(raw[off+8 : off+12]),
			ImageOff:   binary.LittleEndian.Uint32(raw[off+12 : off+16]),
		}
		start := int(entries[i].ImageOff)
		end := start + int(entries[i].BytesInRes)
		if start < 0 || end > len(raw) || end <= start {
			return nil, fmt.Errorf("ico entry %d out of bounds", i)
		}
		images[i] = raw[start:end]
	}

	// Build RT_GROUP_ICON payload (6 + count*14 bytes)
	var grp bytes.Buffer
	_ = binary.Write(&grp, binary.LittleEndian, uint16(0))
	_ = binary.Write(&grp, binary.LittleEndian, uint16(1))
	_ = binary.Write(&grp, binary.LittleEndian, uint16(count))
	for i, e := range entries {
		_ = grp.WriteByte(e.Width)
		_ = grp.WriteByte(e.Height)
		_ = grp.WriteByte(e.ColorCount)
		_ = grp.WriteByte(e.Reserved)
		planes := e.Planes
		if planes == 0 {
			planes = 1
		}
		bpp := e.BitCount
		if bpp == 0 {
			bpp = 32
		}
		_ = binary.Write(&grp, binary.LittleEndian, planes)
		_ = binary.Write(&grp, binary.LittleEndian, bpp)
		_ = binary.Write(&grp, binary.LittleEndian, e.BytesInRes)
		_ = binary.Write(&grp, binary.LittleEndian, uint16(i+1))
	}
	grpBytes := grp.Bytes()

	// Layout .rsrc offsets:
	// [Root Dir: 16 + 2*8 = 32]
	// [Type 3 (RT_ICON) Dir: 16 + count*8]
	// [Type 14 (RT_GROUP_ICON) Dir: 16 + 1*8 = 24]
	// [Lang dirs for RT_ICON 1..count: count * 24]
	// [Lang dir for RT_GROUP_ICON 1: 24]
	// [Data entries: (count+1) * 16]
	// [Data blobs aligned to 4 bytes]
	rootOff := 0
	typeIconOff := rootOff + 32
	typeGrpOff := typeIconOff + 16 + count*8
	langIconBase := typeGrpOff + 24
	langGrpOff := langIconBase + count*24
	dataEntryBase := langGrpOff + 24
	blobsStart := align4(dataEntryBase + (count+1)*16)

	blobOffsets := make([]uint32, count+1)
	blobSizes := make([]uint32, count+1)
	cur := blobsStart
	for i := 0; i < count; i++ {
		blobOffsets[i] = uint32(cur)
		blobSizes[i] = uint32(len(images[i]))
		cur = align4(cur + len(images[i]))
	}
	blobOffsets[count] = uint32(cur)
	blobSizes[count] = uint32(len(grpBytes))
	rsrcLen := align4(cur + len(grpBytes))

	var rsrc bytes.Buffer
	rsrc.Grow(rsrcLen)

	// Root dir: types 3 and 14 in ascending order
	writeDirHeader(&rsrc, 0, 2)
	writeDirEntry(&rsrc, 3, uint32(typeIconOff), true)
	writeDirEntry(&rsrc, 14, uint32(typeGrpOff), true)

	// RT_ICON name/id dir
	writeDirHeader(&rsrc, 0, uint16(count))
	for i := 0; i < count; i++ {
		writeDirEntry(&rsrc, uint32(i+1), uint32(langIconBase+i*24), true)
	}

	// RT_GROUP_ICON name/id dir
	writeDirHeader(&rsrc, 0, 1)
	writeDirEntry(&rsrc, 1, uint32(langGrpOff), true)

	// Language dirs (0x0409 US English)
	for i := 0; i < count; i++ {
		writeDirHeader(&rsrc, 0, 1)
		writeDirEntry(&rsrc, 0x0409, uint32(dataEntryBase+i*16), false)
	}
	writeDirHeader(&rsrc, 0, 1)
	writeDirEntry(&rsrc, 0x0409, uint32(dataEntryBase+count*16), false)

	// Data entries + relocations (IMAGE_REL_AMD64_ADDR32NB = 0x0003)
	type coffReloc struct {
		VirtualAddress   uint32
		SymbolTableIndex uint32
		Type             uint16
	}
	relocs := make([]coffReloc, count+1)
	for i := 0; i < count+1; i++ {
		relocs[i] = coffReloc{
			VirtualAddress:   uint32(dataEntryBase + i*16),
			SymbolTableIndex: 0,
			Type:             0x0003,
		}
		_ = binary.Write(&rsrc, binary.LittleEndian, blobOffsets[i])
		_ = binary.Write(&rsrc, binary.LittleEndian, blobSizes[i])
		_ = binary.Write(&rsrc, binary.LittleEndian, uint32(0)) // CodePage
		_ = binary.Write(&rsrc, binary.LittleEndian, uint32(0)) // Reserved
	}

	for rsrc.Len() < blobsStart {
		_ = rsrc.WriteByte(0)
	}
	for i := 0; i < count; i++ {
		_, _ = rsrc.Write(images[i])
		for rsrc.Len()%4 != 0 {
			_ = rsrc.WriteByte(0)
		}
	}
	_, _ = rsrc.Write(grpBytes)
	for rsrc.Len() < rsrcLen {
		_ = rsrc.WriteByte(0)
	}

	// Assemble COFF object
	const sectionOff = 20 + 40
	relocOff := sectionOff + rsrcLen
	symOff := relocOff + (count+1)*10

	var out bytes.Buffer
	// IMAGE_FILE_HEADER (20 bytes)
	_ = binary.Write(&out, binary.LittleEndian, uint16(0x8664)) // IMAGE_FILE_MACHINE_AMD64
	_ = binary.Write(&out, binary.LittleEndian, uint16(1))      // NumberOfSections
	_ = binary.Write(&out, binary.LittleEndian, uint32(0))      // TimeDateStamp
	_ = binary.Write(&out, binary.LittleEndian, uint32(symOff)) // PointerToSymbolTable
	_ = binary.Write(&out, binary.LittleEndian, uint32(1))      // NumberOfSymbols
	_ = binary.Write(&out, binary.LittleEndian, uint16(0))      // SizeOfOptionalHeader
	_ = binary.Write(&out, binary.LittleEndian, uint16(0))      // Characteristics

	// IMAGE_SECTION_HEADER ".rsrc" (40 bytes)
	secName := [8]byte{'.', 'r', 's', 'r', 'c', 0, 0, 0}
	_, _ = out.Write(secName[:])
	_ = binary.Write(&out, binary.LittleEndian, uint32(0))          // VirtualSize
	_ = binary.Write(&out, binary.LittleEndian, uint32(0))          // VirtualAddress
	_ = binary.Write(&out, binary.LittleEndian, uint32(rsrcLen))    // SizeOfRawData
	_ = binary.Write(&out, binary.LittleEndian, uint32(sectionOff)) // PointerToRawData
	_ = binary.Write(&out, binary.LittleEndian, uint32(relocOff))   // PointerToRelocations
	_ = binary.Write(&out, binary.LittleEndian, uint32(0))          // PointerToLinenumbers
	_ = binary.Write(&out, binary.LittleEndian, uint16(count+1))    // NumberOfRelocations
	_ = binary.Write(&out, binary.LittleEndian, uint16(0))          // NumberOfLinenumbers
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x40000040)) // CNT_INITIALIZED_DATA | MEM_READ

	_, _ = out.Write(rsrc.Bytes())
	for _, rel := range relocs {
		_ = binary.Write(&out, binary.LittleEndian, rel.VirtualAddress)
		_ = binary.Write(&out, binary.LittleEndian, rel.SymbolTableIndex)
		_ = binary.Write(&out, binary.LittleEndian, rel.Type)
	}

	// IMAGE_SYMBOL (18 bytes) for .rsrc section
	_, _ = out.Write(secName[:])
	_ = binary.Write(&out, binary.LittleEndian, uint32(0)) // Value
	_ = binary.Write(&out, binary.LittleEndian, int16(1))  // SectionNumber (1-based)
	_ = binary.Write(&out, binary.LittleEndian, uint16(0)) // Type
	_ = out.WriteByte(3)                                   // StorageClass = IMAGE_SYM_CLASS_STATIC
	_ = out.WriteByte(0)                                   // NumberOfAuxSymbols

	// Empty COFF string table (4 bytes)
	_ = binary.Write(&out, binary.LittleEndian, uint32(4))

	return out.Bytes(), nil
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintf(os.Stderr, "usage: %s <input.ico> <output.syso>\n", os.Args[0])
		os.Exit(2)
	}
	coff, err := buildRsrcCOFF(os.Args[1])
	if err != nil {
		fmt.Fprintf(os.Stderr, "gen_syso failed: %v\n", err)
		os.Exit(1)
	}
	if err := os.WriteFile(os.Args[2], coff, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "write failed: %v\n", err)
		os.Exit(1)
	}
}
