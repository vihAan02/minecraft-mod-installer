package install

import (
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"strings"

	"modpackinstaller/pack"
)

// The game keeps its multiplayer list in servers.dat, in Minecraft's own
// binary format, NBT. Only the pack's own line is changed here. Everything
// else is carried over byte for byte.

const (
	tagByte     = 1
	tagString   = 8
	tagList     = 9
	tagCompound = 10
)

type nbtField struct {
	name  string
	kind  byte
	value any // nbtFields, nbtList, string, or the raw bytes of anything else
}

type nbtFields []nbtField

type nbtList struct {
	kind  byte
	items []any
}

func (c nbtFields) find(name string) int {
	for i, f := range c {
		if f.name == name {
			return i
		}
	}
	return -1
}

func (c nbtFields) text(name string) string {
	if i := c.find(name); i >= 0 {
		s, _ := c[i].value.(string)
		return s
	}
	return ""
}

func (c nbtFields) set(name string, kind byte, value any) nbtFields {
	if i := c.find(name); i >= 0 {
		c[i].kind, c[i].value = kind, value
		return c
	}
	return append(c, nbtField{name, kind, value})
}

var errNBT = errors.New("servers.dat can't be read")

type nbtReader struct{ b []byte }

func (r *nbtReader) take(n int) []byte {
	if n < 0 || n > len(r.b) {
		panic(errNBT)
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

func (r *nbtReader) text() string { return string(r.take(int(binary.BigEndian.Uint16(r.take(2))))) }

func (r *nbtReader) value(kind byte, depth int) any {
	if depth > 64 {
		panic(errNBT)
	}
	array := func(each int64) []byte {
		all := r.b
		n := int64(binary.BigEndian.Uint32(r.take(4)))
		if n*each > int64(len(r.b)) {
			panic(errNBT)
		}
		r.take(int(n * each))
		return all[:4+n*each]
	}
	switch kind {
	case tagByte:
		return r.take(1)
	case 2:
		return r.take(2)
	case 3, 5:
		return r.take(4)
	case 4, 6:
		return r.take(8)
	case 7:
		return array(1)
	case 11:
		return array(4)
	case 12:
		return array(8)
	case tagString:
		return r.text()
	case tagList:
		l := nbtList{kind: r.take(1)[0]}
		n := int32(binary.BigEndian.Uint32(r.take(4)))
		if n > 0 && l.kind == 0 || int64(n) > int64(len(r.b)) {
			panic(errNBT)
		}
		for range n {
			l.items = append(l.items, r.value(l.kind, depth+1))
		}
		return l
	case tagCompound:
		c := nbtFields{}
		for {
			kind := r.take(1)[0]
			if kind == 0 {
				return c
			}
			name := r.text()
			c = append(c, nbtField{name, kind, r.value(kind, depth+1)})
		}
	}
	panic(errNBT)
}

func readNBT(b []byte) (root nbtFields, err error) {
	defer func() {
		if recover() != nil {
			err = errNBT
		}
	}()
	r := &nbtReader{b}
	if r.take(1)[0] != tagCompound {
		return nil, errNBT
	}
	r.text() // the root's name, which is always empty
	return r.value(tagCompound, 0).(nbtFields), nil
}

func appendText(b []byte, s string) []byte {
	return append(binary.BigEndian.AppendUint16(b, uint16(len(s))), s...)
}

func appendNBT(b []byte, v any) []byte {
	switch v := v.(type) {
	case []byte:
		return append(b, v...)
	case string:
		return appendText(b, v)
	case nbtList:
		b = binary.BigEndian.AppendUint32(append(b, v.kind), uint32(len(v.items)))
		for _, item := range v.items {
			b = appendNBT(b, item)
		}
	case nbtFields:
		for _, f := range v {
			b = appendNBT(appendText(append(b, f.kind), f.name), f.value)
		}
		return append(b, 0)
	}
	return b
}

// withServer puts the pack's server in a multiplayer list, or corrects the
// line that is there. before is the address an earlier version of the pack
// used, so a move to another address doesn't leave a dead line behind.
func withServer(list []byte, s pack.Server, before string) ([]byte, error) {
	root := nbtFields{}
	if len(list) > 0 {
		var err error
		if root, err = readNBT(list); err != nil {
			return nil, err
		}
	}
	servers := nbtList{kind: tagCompound}
	if i := root.find("servers"); i >= 0 {
		old, ok := root[i].value.(nbtList)
		if !ok || len(old.items) > 0 && old.kind != tagCompound {
			return nil, errNBT
		}
		servers.items = old.items
	}
	ours := -1
	for _, address := range []string{s.Address, before} {
		for i, item := range servers.items {
			if ours < 0 && address != "" && strings.EqualFold(item.(nbtFields).text("ip"), address) {
				ours = i
			}
		}
	}
	line := nbtFields{}
	if ours >= 0 {
		line = servers.items[ours].(nbtFields)
	}
	line = line.set("name", tagString, s.Name).set("ip", tagString, s.Address).set("hidden", tagByte, []byte{0})
	if ours >= 0 {
		servers.items[ours] = line
	} else {
		servers.items = append([]any{line}, servers.items...)
	}
	root = root.set("servers", tagList, servers)
	return appendNBT([]byte{tagCompound, 0, 0}, root), nil
}

// addServer updates servers.dat. A list the game itself couldn't read either
// is left alone: Play joins the server without it.
func addServer(file string, s pack.Server, before string) error {
	if s.Address == "" {
		return nil
	}
	list, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	updated, err := withServer(list, s, before)
	if err != nil || string(updated) == string(list) {
		return nil
	}
	return writeFileAtomic(file, updated, 0o644)
}
