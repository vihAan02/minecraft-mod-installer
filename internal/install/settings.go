package install

import (
	"archive/zip"
	"bytes"
	"context"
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

// maxSetting is far more than any settings file needs, and maxTogether than a
// folder of them. What is bigger is something else, such as a cache.
const (
	maxSetting  = 32 << 20
	maxTogether = 64 << 20
)

// jarFile is a mod of the pack, wherever it is by now.
type jarFile struct {
	path string // its name in the pack
	read func() ([]byte, error)
}

// carrySettings brings over the settings of the mods that are new here, and
// says which mods have had their turn, new and old. A setting that is there
// already stays as it is, and the usual game's folder is only read. What can't
// be read or copied is left out, because the mods work without it. Only the
// end of ctx is an error.
func carrySettings(ctx context.Context, minecraftDir, gameDir, work string, jars []jarFile, old state) (ids []string, carried int, err error) {
	from, to := filepath.Join(minecraftDir, "config"), filepath.Join(gameDir, "config")
	var left []fs.DirEntry
	entries, _ := os.ReadDir(from)
	for _, e := range entries {
		if _, err := os.Lstat(filepath.Join(to, e.Name())); errors.Is(err, fs.ErrNotExist) {
			left = append(left, e)
		}
	}
	// Installers from before this feature didn't write the ids down.
	had, unlisted := old.Mods, old.Mods == nil && old.Version != ""
	if unlisted {
		had = modsHere(gameDir, old)
	}
	ids = slices.Clone(had)
	for _, jar := range jars {
		body, err := jar.read()
		if err != nil {
			continue
		}
		m := readMod(body)
		ids = append(ids, m.own...)
		// A damaged jar can't say what it is, but its name was written down.
		_, there := old.Files[jar.path]
		here := unlisted && there || slices.ContainsFunc(m.own, func(id string) bool { return slices.Contains(had, id) })
		if len(m.own) == 0 || here || len(left) == 0 {
			continue
		}
		var rest []fs.DirEntry
		texts := m.texts()
		for _, e := range left {
			if !m.owns(e.Name()) && !texts.name(e.Name(), e.IsDir()) {
				rest = append(rest, e)
			} else if carry(ctx, filepath.Join(from, e.Name()), filepath.Join(to, e.Name()), work) {
				carried++
			}
			if ctx.Err() != nil {
				return nil, carried, ctx.Err()
			}
		}
		left = rest
	}
	slices.Sort(ids)
	return slices.Compact(ids), carried, nil
}

// modsHere has the ids of the mods that an earlier installer put here, read
// from their jars.
func modsHere(gameDir string, old state) (ids []string) {
	for name := range old.Files {
		if !strings.HasPrefix(name, "mods/") || !filepath.IsLocal(filepath.FromSlash(name)) {
			continue
		}
		if body, err := os.ReadFile(filepath.Join(gameDir, filepath.FromSlash(name))); err == nil {
			ids = append(ids, readMod(body).own...)
		}
	}
	return ids
}

// carry copies a file or a folder, and says whether it did. It's put together
// beside its place first, so that a run that is cut short never leaves half of
// a mod's settings.
func carry(ctx context.Context, from, to, work string) bool {
	tmp, err := os.MkdirTemp(work, "download-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(tmp)
	fresh, together := filepath.Join(tmp, "new"), int64(0)
	err = filepath.WalkDir(from, func(name string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > maxSetting {
			return nil
		}
		if together += info.Size(); together > maxTogether {
			return errors.New("this is more than settings")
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
		return os.WriteFile(file, body, info.Mode().Perm()|0o600)
	})
	if err != nil || os.MkdirAll(filepath.Dir(to), 0o755) != nil {
		return false
	}
	return os.Rename(fresh, to) == nil // there's nothing to rename when nothing was copied
}

// mod is what a jar says about itself, and about the jars inside it.
type mod struct {
	own  []string // its id, and the ids it had before or stands in for
	ids  []string // those, and the ids of the jars inside it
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
	ids := append([]string{about.ID}, about.Provides...)
	if depth == 0 {
		m.own = ids
	}
	m.ids = append(m.ids, ids...)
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

// texts are the texts in a mod's code that could name its settings. A folder's
// name can be any word, also the id of another mod that this one looks out for.
// So it only counts between quotes, in a class that has to do with the config
// folder.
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
				all, quoted := classTexts(inside(z, f.Name))
				config := slices.ContainsFunc(all, aboutConfig)
				for i, s := range all {
					t.add(s, config && quoted[i])
				}
			}
		}
	}
	return t
}

func aboutConfig(s string) bool {
	return s == "config" || strings.HasPrefix(s, "getConfigDir") || strings.HasPrefix(strings.TrimPrefix(s, "./"), "config/")
}

func (t texts) add(s string, folder bool) {
	if len(s) > 200 {
		return
	}
	s = strings.ToLower(strings.ReplaceAll(s, `\`, "/"))
	if _, after, ok := strings.Cut(s, "config/"); ok {
		s = after
	}
	if first, _, _ := strings.Cut(strings.TrimPrefix(s, "/"), "/"); folder {
		t.folders[first] = true
	}
	if last := path.Base(s); path.Ext(last) != "" {
		t.files[last] = true
	}
}

// classTexts are the texts in a compiled class, and which of them stood between
// quotes in its code. The others are names of its parts, or in its annotations.
// They are in a list at its start, where every entry begins with its kind.
func classTexts(class []byte) (all []string, quoted []bool) {
	if len(class) < 10 || binary.BigEndian.Uint32(class) != 0xcafebabe {
		return nil, nil
	}
	n, at := int(binary.BigEndian.Uint16(class[8:])), 10
	all, quoted = make([]string, n), make([]bool, n)
	for i := 1; i < n && at+3 <= len(class); i++ {
		switch class[at] {
		case 1:
			end := at + 3 + int(binary.BigEndian.Uint16(class[at+1:]))
			if end > len(class) {
				return all, quoted
			}
			all[i] = string(class[at+3 : end])
			at = end
		case 8: // says which text is between quotes
			if text := int(binary.BigEndian.Uint16(class[at+1:])); text < n {
				quoted[text] = true
			}
			at += 3
		case 7, 16, 19, 20:
			at += 3
		case 15:
			at += 4
		case 3, 4, 9, 10, 11, 12, 17, 18:
			at += 5
		case 5, 6: // these two count double
			at += 9
			i++
		default:
			return all, quoted
		}
	}
	return all, quoted
}
