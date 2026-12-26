package macapp

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"debug/macho"
	"encoding/binary"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func program(t *testing.T, arch string) []byte {
	t.Helper()
	out := filepath.Join(t.TempDir(), arch)
	src := filepath.Join(t.TempDir(), "main.go")
	os.WriteFile(src, []byte("package main\nfunc main() { println(1) }\n"), 0o644)
	cmd := exec.Command("go", "build", "-o", out, src)
	cmd.Env = append(os.Environ(), "GOOS=darwin", "GOARCH="+arch, "CGO_ENABLED=0")
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, msg)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Go signs Apple silicon programs itself and leaves Intel ones unsigned, so
// the two take different paths through sign.
func TestSignatureCoversTheWholeProgram(t *testing.T) {
	info, resources := []byte("info"), []byte("resources")
	for _, arch := range []string{"amd64", "arm64"} {
		signed, err := sign(program(t, arch), "local.test", info, resources)
		if err != nil {
			t.Fatal(err)
		}
		f, err := macho.NewFile(bytes.NewReader(signed))
		if err != nil {
			t.Fatal(err)
		}
		le, be := binary.LittleEndian, binary.BigEndian
		var at, size uint32
		for _, l := range f.Loads {
			if raw := l.Raw(); le.Uint32(raw) == lcCodeSignature {
				at, size = le.Uint32(raw[8:]), le.Uint32(raw[12:])
			}
		}
		if at == 0 || int(at+size) != len(signed) {
			t.Fatalf("%s: the signature is not at the end of the file", arch)
		}
		if l := f.Segment("__LINKEDIT"); l.Offset+l.Filesz != uint64(len(signed)) || l.Memsz < l.Filesz || l.Memsz%16384 != 0 {
			t.Errorf("%s: __LINKEDIT was not extended properly: %+v", arch, l.SegmentHeader)
		}
		dir := signed[at+be.Uint32(signed[at+16:]):]
		hashes, special, pages := be.Uint32(dir[16:]), int(be.Uint32(dir[24:])), int(be.Uint32(dir[28:]))
		slot := func(n int) []byte { return dir[int(hashes)+n*32:][:32] }
		if special != 3 || pages != (int(at)+4095)/4096 {
			t.Fatalf("%s: %d special slots and %d pages", arch, special, pages)
		}
		for n, body := range map[int][]byte{-1: info, -3: resources} {
			if sum := sha256.Sum256(body); !bytes.Equal(slot(n), sum[:]) {
				t.Errorf("%s: special slot %d is wrong", arch, n)
			}
		}
		for n := range pages {
			if sum := sha256.Sum256(signed[n*4096 : min((n+1)*4096, int(at))]); !bytes.Equal(slot(n), sum[:]) {
				t.Fatalf("%s: page %d is wrong", arch, n)
			}
		}
	}
}

func TestDiskImageHoldsTheVolume(t *testing.T) {
	raw := bytes.Repeat([]byte("a Mac volume...."), 512*512/16*3+32)
	image, err := compress(raw)
	if err != nil {
		t.Fatal(err)
	}
	be := binary.BigEndian
	tail := image[len(image)-512:]
	if string(tail[:4]) != "koly" || be.Uint64(tail[492:])*512 != uint64(len(raw)) {
		t.Fatal("the trailer is wrong")
	}
	z, err := zlib.NewReader(bytes.NewReader(image))
	if err != nil {
		t.Fatal(err)
	}
	if first, _ := io.ReadAll(z); !bytes.Equal(first, raw[:len(first)]) || len(first) != 512*512 {
		t.Error("the first chunk doesn't unpack to the start of the volume")
	}
}

func TestFileTypesAreDropped(t *testing.T) {
	be := binary.BigEndian
	v := make([]byte, 4096*3)
	copy(v[1024:], "H+")
	be.PutUint32(v[1024+40:], 4096)
	be.PutUint32(v[1024+272+16:], 1) // the catalog is the second and third block
	be.PutUint32(v[1024+272+20:], 2)
	be.PutUint16(v[4096+32:], 4096)
	leaf := v[8192:]
	leaf[8] = 0xff
	records := []struct {
		kind uint16
		mark string
	}{{2, "????????"}, {2, "slnkrhap"}, {1, "????????"}}
	be.PutUint16(leaf[10:], uint16(len(records)))
	at := 14
	for i, r := range records {
		be.PutUint16(leaf[4096-2*(i+1):], uint16(at))
		be.PutUint16(leaf[at:], 8)
		be.PutUint16(leaf[at+10:], r.kind)
		copy(leaf[at+10+48:], r.mark)
		at += 10 + 248
	}
	dropFileTypes(v)
	for i, want := range []string{"\x00\x00\x00\x00\x00\x00\x00\x00", "slnkrhap", "????????"} {
		if got := string(leaf[14+258*i+58:][:8]); got != want {
			t.Errorf("record %d: %q, want %q", i, got, want)
		}
	}
	dropFileTypes(nil)
	dropFileTypes(make([]byte, 5000))
}
