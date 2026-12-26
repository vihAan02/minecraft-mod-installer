package install

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Mods keep their settings in the config folder of the game. The pack has a
// game folder of its own, so without help every mod would start over there,
// also one that the friend has used and set up for years. When a mod comes to
// the pack's folder for the first time, its settings from the usual game come
// along. That has to be before the game's first start, because a mod writes
// fresh settings then, and some turn older files into newer ones.
//
// Nothing says which mod a settings file belongs to. So the names in the
// config folder are compared with what the mods say about themselves: their
// ids, and the file names that are written in their code.

// maxSetting is far more than any settings file needs. What is bigger is
// something else, such as a cache.
const maxSetting = 32 << 20

// jarFile is a mod of the pack, wherever it is by now.
type jarFile struct {
	path string // its name in the pack
	read func() ([]byte, error)
}

// carrySettings brings over the settings of the mods that are new here, and
// says which mods have had their turn, new and old. A setting that is there
// already stays as it is, and the usual game's folder is only read. What can't
// be read is left out, because the mods work without it.
func carrySettings(minecraftDir, gameDir, work string, jars []jarFile, old state) (ids []string, carried int, err error) {
	from, to := filepath.Join(minecraftDir, "config"), filepath.Join(gameDir, "config")
	var left []fs.DirEntry
	entries, _ := os.ReadDir(from)
	for _, e := range entries {
		if _, err := os.Lstat(filepath.Join(to, e.Name())); errors.Is(err, fs.ErrNotExist) {
			left = append(left, e)
		}
	}
	ids = slices.Clone(old.Mods)
	for _, jar := range jars {
		body, err := jar.read()
		if err != nil {
			continue
		}
		m := readMod(body)
		if len(m.ids) == 0 {
			continue
		}
		// Installers before this one didn't write the ids down.
		_, there := old.Files[jar.path]
		here := slices.Contains(old.Mods, m.ids[0]) || old.Version != "" && old.Mods == nil && there
		ids = append(ids, m.ids[0])
		if here || len(left) == 0 {
			continue
		}
		var rest []fs.DirEntry
		texts := m.texts()
		for _, e := range left {
			if !m.owns(e.Name()) && !texts.name(e.Name(), e.IsDir()) {
				rest = append(rest, e)
				continue
			}
			ok, err := carry(filepath.Join(from, e.Name()), filepath.Join(to, e.Name()), work)
			if err != nil {
				return nil, carried, err
			}
			if ok {
				carried++
			}
		}
		left = rest
	}
	slices.Sort(ids)
	return slices.Compact(ids), carried, nil
}

// carry copies a file or a folder. It's put together beside its place first,
// so that a run that is cut short never leaves half of a mod's settings.
func carry(from, to, work string) (bool, error) {
	tmp, err := os.MkdirTemp(work, "download-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(tmp)
	fresh, any := filepath.Join(tmp, "new"), false
	err = filepath.WalkDir(from, func(name string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > maxSetting {
			return nil
		}
		body, err := os.ReadFile(name)
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(from, name)
		if err != nil {
			return err
		}
		file := filepath.Join(fresh, rel)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return err
		}
		any = true
		return os.WriteFile(file, body, info.Mode().Perm()|0o600)
	})
	if err != nil || !any {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return false, err
	}
	return true, os.Rename(fresh, to)
}

// mod is what a jar says about itself, and about the jars inside it.
type mod struct {
	ids  []string // its own first
	jars []*zip.Reader
}

func readMod(jar []byte) mod {
	var m mod
	m.add(jar, 0)
	return m
}

func (m *mod) add(jar []byte, depth int) {
	z, err := zip.NewReader(bytes.NewReader(jar), int64(len(jar)))
	if err != nil {
		return
	}
	m.jars = append(m.jars, z)
	var about struct {
		ID       string
		Provides []string
		Jars     []struct{ File string }
	}
	if b := inside(z, "fabric.mod.json"); json.Unmarshal(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), &about) != nil || about.ID == "" {
		return
	}
	m.ids = append(append(m.ids, about.ID), about.Provides...)
	if depth < 4 {
		for _, j := range about.Jars {
			m.add(inside(z, j.File), depth+1)
		}
	}
}

func inside(z *zip.Reader, name string) []byte {
	f, err := z.Open(name)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, 64<<20))
	return b
}

// owns says whether a name starts with one of the mod's ids and then ends or
// goes on with something that isn't a letter or a digit: sodium-options.json
// is Sodium's, and sodiumdynamiclights.toml isn't.
func (m mod) owns(name string) bool {
	return slices.ContainsFunc(m.ids, func(id string) bool { return startsWithID(strings.ToLower(name), strings.ToLower(id)) })
}

func startsWithID(name, id string) bool {
	word := func(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' }
	at, letters := 0, 0
	for i := range len(id) {
		if !word(id[i]) {
			continue // my-mod, my_mod and mymod are all the same here
		}
		for at < len(name) && at > 0 && (name[at] == '-' || name[at] == '_' || name[at] == ' ') {
			at++
		}
		if at == len(name) || name[at] != id[i] {
			return false
		}
		at++
		letters++
	}
	return letters > 1 && (at == len(name) || !word(name[at]))
}

// texts are the texts in a mod's code that could name its settings.
type texts struct{ files, folders map[string]bool }

func (t texts) name(entry string, folder bool) bool {
	entry = strings.ToLower(entry)
	return t.files[entry] || folder && t.folders[entry]
}

func (m mod) texts() texts {
	t := texts{map[string]bool{}, map[string]bool{}}
	for _, z := range m.jars {
		for _, f := range z.File {
			if strings.HasSuffix(f.Name, ".class") {
				eachText(inside(z, f.Name), t.add)
			}
		}
	}
	return t
}

func (t texts) add(s string) {
	if len(s) > 200 {
		return
	}
	s = strings.ToLower(strings.ReplaceAll(s, `\`, "/"))
	if _, after, ok := strings.Cut(s, "config/"); ok {
		s = after
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(s, "/"), "/")
	t.folders[first] = true
	if last := path.Base(s); path.Ext(last) != "" {
		t.files[last] = true
	}
}

// eachText goes through the texts in a compiled class. They are in a list at
// its start, where every entry begins with its kind.
func eachText(class []byte, f func(string)) {
	if len(class) < 10 || binary.BigEndian.Uint32(class) != 0xcafebabe {
		return
	}
	n, at := int(binary.BigEndian.Uint16(class[8:])), 10
	for i := 1; i < n && at+3 <= len(class); i++ {
		switch class[at] {
		case 1:
			end := at + 3 + int(binary.BigEndian.Uint16(class[at+1:]))
			if end > len(class) {
				return
			}
			f(string(class[at+3 : end]))
			at = end
		case 7, 8, 16, 19, 20:
			at += 3
		case 15:
			at += 4
		case 3, 4, 9, 10, 11, 12, 17, 18:
			at += 5
		case 5, 6: // these two count double
			at += 9
			i++
		default:
			return
		}
	}
}
