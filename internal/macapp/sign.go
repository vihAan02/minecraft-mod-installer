// Package macapp builds a Mac app and disk image without a Mac.
package macapp

import (
	"bytes"
	"crypto/sha256"
	"debug/macho"
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	lcCodeSignature = 0x1d
	lcSegment64     = 0x19
	pageSize        = 4096

	magicCodeDirectory = 0xfade0c02
	magicRequirements  = 0xfade0c01
	magicCMS           = 0xfade0b01
	magicSuperBlob     = 0xfade0cc0

	flagAdHoc       = 0x2
	flagMainBinary  = 0x1
	codeDirVersion  = 0x20400
	codeDirHeader   = 88
	specialSlots    = 3
	slotRequirement = 2
	slotCMS         = 0x10000
)

// sign gives one Mach-O program an ad-hoc signature that also covers the
// app's Info.plist and resources. Apple silicon refuses to run a program with
// no signature at all. This one names no developer, so it does not stop the
// "could not verify" warning on first open.
func sign(program []byte, identifier string, infoPlist, codeResources []byte) ([]byte, error) {
	le := binary.LittleEndian
	f, err := macho.NewFile(bytes.NewReader(program))
	if err != nil {
		return nil, err
	}
	text, linkedit := f.Segment("__TEXT"), f.Segment("__LINKEDIT")
	if f.Magic != macho.Magic64 || text == nil || linkedit == nil {
		return nil, errors.New("not a 64-bit Mac program")
	}

	commandsEnd := 32 + int(f.Cmdsz)
	linkeditAt, signatureAt := -1, -1
	for at, n := 32, uint32(0); n < f.Ncmd; n++ {
		cmd, size := le.Uint32(program[at:]), int(le.Uint32(program[at+4:]))
		if cmd == lcSegment64 && string(bytes.TrimRight(program[at+8:at+24], "\x00")) == "__LINKEDIT" {
			linkeditAt = at
		}
		if cmd == lcCodeSignature {
			signatureAt = at
		}
		at += size
	}

	var codeEnd int
	out := bytes.Clone(program)
	if signatureAt >= 0 {
		codeEnd = int(le.Uint32(program[signatureAt+8:]))
	} else {
		codeEnd = int(linkedit.Offset + linkedit.Filesz)
		firstSection := len(program)
		for _, s := range f.Sections {
			if s.Offset > 0 && int(s.Offset) < firstSection {
				firstSection = int(s.Offset)
			}
		}
		if commandsEnd+16 > firstSection {
			return nil, errors.New("no room in the program header for a signature")
		}
		signatureAt = commandsEnd
		le.PutUint32(out[16:], f.Ncmd+1)
		le.PutUint32(out[20:], f.Cmdsz+16)
		le.PutUint32(out[signatureAt:], lcCodeSignature)
		le.PutUint32(out[signatureAt+4:], 16)
	}
	if codeEnd > len(program) {
		return nil, errors.New("the program is cut short")
	}
	out = append(out[:codeEnd], make([]byte, align(codeEnd, 16)-codeEnd)...)
	codeEnd = len(out)

	pages := (codeEnd + pageSize - 1) / pageSize
	hashesAt := codeDirHeader + len(identifier) + 1 + specialSlots*sha256.Size
	codeDirLength := hashesAt + pages*sha256.Size
	length := 12 + 3*8 + codeDirLength + 12 + 8
	reserved := align(length, 16)

	le.PutUint32(out[signatureAt+8:], uint32(codeEnd))
	le.PutUint32(out[signatureAt+12:], uint32(reserved))
	linkeditSize := uint64(codeEnd+reserved) - linkedit.Offset
	le.PutUint64(out[linkeditAt+32:], uint64(align(int(linkeditSize), 16384)))
	le.PutUint64(out[linkeditAt+48:], linkeditSize)

	be := binary.BigEndian
	requirements := be.AppendUint32(be.AppendUint32(be.AppendUint32(nil, magicRequirements), 12), 0)

	var b []byte
	u32 := func(values ...uint32) {
		for _, v := range values {
			b = be.AppendUint32(b, v)
		}
	}
	offset := uint32(12 + 3*8)
	u32(magicSuperBlob, uint32(length), 3)
	u32(0, offset)
	u32(slotRequirement, offset+uint32(codeDirLength))
	u32(slotCMS, offset+uint32(codeDirLength)+12)

	u32(magicCodeDirectory, uint32(codeDirLength), codeDirVersion, flagAdHoc)
	u32(uint32(hashesAt), codeDirHeader, specialSlots, uint32(pages), uint32(codeEnd))
	b = append(b, sha256.Size, 2, 0, 12) // hash size, SHA-256, platform, log2 of the page size
	u32(0, 0, 0, 0)                      // spare2, scatterOffset, teamOffset, spare3
	b = be.AppendUint64(b, 0)            // codeLimit64
	b = be.AppendUint64(b, text.Offset)
	b = be.AppendUint64(b, text.Filesz)
	b = be.AppendUint64(b, flagMainBinary)
	b = append(append(b, identifier...), 0)
	for _, covered := range [][]byte{codeResources, requirements, infoPlist} {
		sum := sha256.Sum256(covered)
		b = append(b, sum[:]...)
	}
	for at := 0; at < codeEnd; at += pageSize {
		sum := sha256.Sum256(out[at:min(at+pageSize, codeEnd)])
		b = append(b, sum[:]...)
	}
	b = append(b, requirements...)
	u32(magicCMS, 8)
	if len(b) != length {
		return nil, fmt.Errorf("the signature came out as %d bytes instead of %d", len(b), length)
	}
	return append(append(out, b...), make([]byte, reserved-length)...), nil
}

func align(n, to int) int { return (n + to - 1) / to * to }

// universal joins an Intel and an Apple silicon program into one file.
func universal(programs ...[]byte) ([]byte, error) {
	const alignment = 14
	be := binary.BigEndian
	out := be.AppendUint32(be.AppendUint32(nil, macho.MagicFat), uint32(len(programs)))
	offset := align(8+20*len(programs), 1<<alignment)
	offsets := make([]int, len(programs))
	for i, p := range programs {
		f, err := macho.NewFile(bytes.NewReader(p))
		if err != nil {
			return nil, err
		}
		offsets[i] = offset
		for _, v := range []uint32{uint32(f.Cpu), f.SubCpu, uint32(offset), uint32(len(p)), alignment} {
			out = be.AppendUint32(out, v)
		}
		offset = align(offset+len(p), 1<<alignment)
	}
	for i, p := range programs {
		out = append(append(out, make([]byte, offsets[i]-len(out))...), p...)
	}
	return out, nil
}
