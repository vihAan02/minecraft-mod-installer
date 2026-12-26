package macapp

import (
	"bytes"
	"compress/zlib"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"os"
	"os/exec"
	"path/filepath"
)

// Tools are the two Linux programs the disk image needs.
var Tools = []string{"xorriso", "fsck.hfsplus"}

// WriteDMG packs everything in dir into a disk image a Mac opens on a double
// click.
func WriteDMG(dir, volume, to string) error {
	work, err := os.MkdirTemp("", "dmg-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	// xorriso can put a Mac file system inside a CD image. The Mac part stands
	// on its own, so it is cut out and the CD part is dropped.
	cd := filepath.Join(work, "cd.iso")
	if out, err := exec.Command("xorriso", "-as", "mkisofs", "-quiet", "-hfsplus", "-r", "-V", volume, "-o", cd, dir).CombinedOutput(); err != nil {
		return fmt.Errorf("xorriso: %w\n%s", err, out)
	}
	disk, err := os.ReadFile(cd)
	if err != nil {
		return err
	}
	raw, err := macPartition(disk)
	if err != nil {
		return err
	}

	dropFileTypes(raw)

	// xorriso leaves one block marked wrongly. Apple's own checker, which
	// hfsprogs carries, repairs it, and a second pass proves the result.
	part := filepath.Join(work, "volume.hfs")
	if err := os.WriteFile(part, raw, 0o644); err != nil {
		return err
	}
	for range 2 {
		exec.Command("fsck.hfsplus", "-f", "-y", part).Run()
	}
	if raw, err = os.ReadFile(part); err != nil {
		return err
	}
	raw = trimVolume(raw)
	if err := os.WriteFile(part, raw, 0o644); err != nil {
		return err
	}
	if out, err := exec.Command("fsck.hfsplus", "-f", "-n", part).CombinedOutput(); err != nil || !bytes.Contains(out, []byte("appears to be OK")) {
		return fmt.Errorf("the Mac file system failed its check: %v\n%s", err, out)
	}
	image, err := compress(raw)
	if err != nil {
		return err
	}
	return os.WriteFile(to, image, 0o644)
}

// macPartition finds the Apple_HFS entry in the disk's partition map.
func macPartition(disk []byte) ([]byte, error) {
	be := binary.BigEndian
	for block := 1; block < 64 && (block+1)*512 <= len(disk); block++ {
		entry := disk[block*512:]
		if string(entry[:2]) != "PM" {
			break
		}
		if string(bytes.TrimRight(entry[48:80], "\x00")) == "Apple_HFS" {
			start, size := int(be.Uint32(entry[8:]))*512, int(be.Uint32(entry[12:]))*512
			if start+size > len(disk) {
				break
			}
			return disk[start : start+size], nil
		}
	}
	return nil, fmt.Errorf("xorriso made no Mac partition")
}

// dropFileTypes clears the old kind of file type, "????", that xorriso writes
// beside every file. A signed app may not have one: macOS then finds the
// signature faulty, although every file is as it was signed.
func dropFileTypes(volume []byte) {
	const header, catalog = 1024, 1024 + 272
	be := binary.BigEndian
	if len(volume) < header+512 || string(volume[header:header+2]) != "H+" {
		return
	}
	block := int(be.Uint32(volume[header+40:]))
	for extent := range 8 {
		at := catalog + 16 + 8*extent
		start, size := int(be.Uint32(volume[at:]))*block, int(be.Uint32(volume[at+4:]))*block
		if size == 0 || start+size > len(volume) {
			return
		}
		tree := volume[start : start+size]
		if extent == 0 && len(tree) < 512 {
			return
		}
		// The first node says how big each one is.
		nodeSize := int(be.Uint16(volume[int(be.Uint32(volume[catalog+16:]))*block+32:]))
		if nodeSize < 512 {
			return
		}
		for ; len(tree) >= nodeSize; tree = tree[nodeSize:] {
			node := tree[:nodeSize]
			if node[8] != 0xff { // only leaves list files
				continue
			}
			for i := range int(be.Uint16(node[10:])) {
				slot := nodeSize - 2*(i+1)
				if slot < 14 {
					break
				}
				record := int(be.Uint16(node[slot:]))
				if record+2 > nodeSize {
					break
				}
				record += 2 + int(be.Uint16(node[record:])) // past the name
				record += record % 2
				if record+56 > nodeSize || be.Uint16(node[record:]) != 2 { // 2 is a file
					continue
				}
				if kind := node[record+48 : record+56]; string(kind) == "????????" {
					clear(kind)
				}
			}
		}
	}
}

// trimVolume drops the padding xorriso leaves after the end of the volume.
func trimVolume(part []byte) []byte {
	const header = 1024
	if len(part) < 2*header || string(part[header:header+2]) != "H+" {
		return part
	}
	be := binary.BigEndian
	end := int(be.Uint32(part[header+40:])) * int(be.Uint32(part[header+44:]))
	if end < 2*header || end > len(part) || string(part[end-header:end-header+2]) != "H+" {
		return part
	}
	return part[:end]
}

// compress wraps a raw volume in Apple's compressed disk image format, UDZO.
func compress(raw []byte) ([]byte, error) {
	const sector, chunk = 512, 512 * 512
	be := binary.BigEndian
	if len(raw)%sector != 0 {
		return nil, fmt.Errorf("the volume is not a whole number of sectors")
	}
	sectors := uint64(len(raw) / sector)

	var data bytes.Buffer
	var chunks []byte
	count := uint32(0)
	add := func(kind uint32, first, n, offset, length uint64) {
		chunks = be.AppendUint32(be.AppendUint32(chunks, kind), 0)
		for _, v := range []uint64{first, n, offset, length} {
			chunks = be.AppendUint64(chunks, v)
		}
		count++
	}
	for at := 0; at < len(raw); at += chunk {
		piece := raw[at:min(at+chunk, len(raw))]
		start := data.Len()
		z, _ := zlib.NewWriterLevel(&data, zlib.BestCompression)
		z.Write(piece)
		if err := z.Close(); err != nil {
			return nil, err
		}
		kind := uint32(0x80000005)
		if data.Len()-start >= len(piece) {
			data.Truncate(start)
			data.Write(piece)
			kind = 1
		}
		add(kind, uint64(at/sector), uint64(len(piece)/sector), uint64(start), uint64(data.Len()-start))
	}
	add(0xffffffff, sectors, 0, uint64(data.Len()), 0)

	checksum := func(b []byte, sum uint32) []byte {
		b = be.AppendUint32(be.AppendUint32(be.AppendUint32(b, 2), 32), sum)
		return append(b, make([]byte, 124)...)
	}
	rawSum := crc32.ChecksumIEEE(raw)
	table := be.AppendUint32([]byte("mish"), 1)
	for _, v := range []uint64{0, sectors, 0} {
		table = be.AppendUint64(table, v)
	}
	table = be.AppendUint32(be.AppendUint32(table, chunk/sector+8), 0)
	table = append(table, make([]byte, 24)...)
	table = checksum(table, rawSum)
	table = append(be.AppendUint32(table, count), chunks...)

	plist := fmt.Sprintf(blockPlist, base64.StdEncoding.EncodeToString(table))

	id := make([]byte, 16)
	rand.Read(id)
	tail := be.AppendUint32(be.AppendUint32(be.AppendUint32([]byte("koly"), 4), 512), 1)
	for _, v := range []uint64{0, 0, uint64(data.Len()), 0, 0} {
		tail = be.AppendUint64(tail, v)
	}
	tail = append(be.AppendUint32(be.AppendUint32(tail, 1), 1), id...)
	tail = checksum(tail, crc32.ChecksumIEEE(data.Bytes()))
	tail = be.AppendUint64(be.AppendUint64(tail, uint64(data.Len())), uint64(len(plist)))
	tail = append(tail, make([]byte, 120)...)
	tail = checksum(tail, crc32.ChecksumIEEE(be.AppendUint32(nil, rawSum)))
	tail = be.AppendUint64(be.AppendUint32(tail, 1), sectors)
	tail = append(tail, make([]byte, 12)...)
	if len(tail) != 512 {
		return nil, fmt.Errorf("the disk image trailer came out as %d bytes", len(tail))
	}
	return append(append(data.Bytes(), plist...), tail...), nil
}

const blockPlist = plistHead + `<dict>
	<key>resource-fork</key>
	<dict>
		<key>blkx</key>
		<array>
			<dict>
				<key>Attributes</key>
				<string>0x0050</string>
				<key>CFName</key>
				<string>whole disk (Apple_HFS : 0)</string>
				<key>Data</key>
				<data>%s</data>
				<key>ID</key>
				<string>0</string>
				<key>Name</key>
				<string>whole disk (Apple_HFS : 0)</string>
			</dict>
		</array>
	</dict>
</dict>
</plist>
`
