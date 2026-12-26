package install

import (
	"archive/zip"
	"bytes"
	"cmp"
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

// Someone who already plays with some of the pack's mods has settings for them
// in the config folder of their usual game. The pack has a folder of its own,
// where every mod would start over, so those settings are copied there. That
// happens once for each mod, when it first comes to the pack. From then on the
// pack's folder has the newer settings.
//
// There is no list of which file belongs to which mod. The names in the usual
// config folder are compared with what the mods say about themselves: their
// ids, and the file names that are written in their code. When several mods
// could own a file, the best match does.

// maxSetting is far more than any settings file needs, and maxTogether than a
// folder of them. What is bigger is something else, such as a cache.
const (
	maxSetting  = 32 << 20
	maxTogether = 64 << 20
)

// jarFile is a mod of the pack, wherever it is by now.
type jarFile struct {
	path string // where it goes in the pack's folder
	read func() ([]byte, error)
}

// brought is what came of bringing settings over.
type brought struct {
	mods    []string // the ids of the mods that had their turn, now or before
	carried int      // how many files and folders of the config folder came along
	left    []string // what couldn't be read or copied, for another try before the game starts
}

// carrySettings brings over the settings of the mods that are new here. A file
// that is there already stays as it is, and the usual game's folder is only
// read. What can't be read or copied is left for the next run, because the mods
// work without it. That ends when the game has started, because the mods then
// have settings of their own. Only the end of ctx is an error.
func carrySettings(ctx context.Context, minecraftDir, gameDir, work string, jars []jarFile, old state) (brought, error) {
	// Installers from before this feature didn't write the ids down.
	// And when nothing could be read, the mods that were started since don't get
	// old settings any more.
	started := playedSince(gameDir)
	unlisted := old.Mods == nil && old.Version != "" || started && slices.Contains(old.Retry, ".")
	had := old.Mods
	if unlisted {
		had = append(slices.Clip(had), modsHere(gameDir, old)...)
	}
	retry := old.Retry
	if started {
		retry = nil
	}
	var fresh, turned []jarFile
	var now, inPack []string
	for _, jar := range jars {
		body, err := jar.read()
		if err != nil {
			continue
		}
		own := readMod(body, false).own
		inPack = append(inPack, own...)
		// A damaged jar can't say what it is, but its name was written down.
		here := unlisted && inPlace(gameDir, jar.path, old) || slices.ContainsFunc(own, func(id string) bool { return slices.Contains(had, id) })
		if here {
			turned = append(turned, jar)
			had = append(slices.Clip(had), own...)
		} else if len(own) > 0 {
			fresh = append(fresh, jar)
			now = append(now, own...)
		}
	}

	c := carrier{ctx: ctx, from: filepath.Join(minecraftDir, "config"), to: filepath.Join(gameDir, "config"), work: work, tops: map[string]bool{}}
	entries, err := os.ReadDir(c.from)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		// The new mods had no turn, so all of it is for the next run.
		if len(fresh) > 0 {
			retry = append(slices.Clip(retry), ".")
		}
		return brought{mods: tidy(had), left: tidy(retry)}, ctx.Err()
	}
	for _, name := range retry {
		if name != "." && filepath.IsLocal(filepath.FromSlash(name)) {
			c.bring(name, func(string, bool) bool { return true })
		}
	}
	if len(entries) > 0 && len(fresh) > 0 {
		o := owners{fresh: readAll(fresh), turned: append(readAll(turned), mod{ids: had}), others: usualMods(minecraftDir, inPack)}
		for _, e := range entries {
			if o.best(o.fresh, e.Name(), e.IsDir()) > 0 {
				c.bring(e.Name(), o.wanted)
			}
		}
	}
	return brought{mods: tidy(append(slices.Clip(had), now...)), carried: len(c.tops), left: tidy(c.left)}, ctx.Err()
}

// playedSince says whether the game was started after the last install. It
// writes this log every time.
func playedSince(gameDir string) bool {
	log, err := os.Stat(filepath.Join(gameDir, "logs", "latest.log"))
	if err != nil {
		return false
	}
	installed, err := os.Stat(statePath(gameDir))
	return err != nil || log.ModTime().After(installed.ModTime())
}

// tidy sorts names. The list is never nil, because that means an installer from
// before this feature.
func tidy(names []string) []string {
	names = append([]string{}, names...)
	slices.Sort(names)
	return slices.Compact(names)
}

// inPlace says whether an earlier installer put this file here. One that was
// cut short wrote down more than it got to.
func inPlace(gameDir, name string, old state) bool {
	if _, listed := old.Files[name]; !listed || !filepath.IsLocal(filepath.FromSlash(name)) {
		return false
	}
	_, err := os.Lstat(filepath.Join(gameDir, filepath.FromSlash(name)))
	return err == nil
}

// modsHere has the ids of the mods that an earlier installer put here, read
// from their jars.
func modsHere(gameDir string, old state) (ids []string) {
	for name := range old.Files {
		if !strings.HasPrefix(name, "mods/") || !inPlace(gameDir, name, old) {
			continue
		}
		if body, err := os.ReadFile(filepath.Join(gameDir, filepath.FromSlash(name))); err == nil {
			ids = append(ids, readMod(body, false).own...)
		}
	}
	return ids
}

// usualMods are the mods of the usual game that the pack doesn't have.
func usualMods(minecraftDir string, inPack []string) (mods []mod) {
	files, _ := os.ReadDir(filepath.Join(minecraftDir, "mods"))
	for _, file := range files {
		if !strings.EqualFold(filepath.Ext(file.Name()), ".jar") {
			continue
		}
		z, err := zip.OpenReader(filepath.Join(minecraftDir, "mods", file.Name()))
		if err != nil {
			continue
		}
		own, _ := about(&z.Reader)
		z.Close()
		if !slices.ContainsFunc(own, func(id string) bool { return slices.Contains(inPack, id) }) {
			mods = append(mods, mod{ids: own})
		}
	}
	return mods
}

// owners are the mods that a file in the config folder can belong to.
type owners struct {
	fresh  []mod // new in the pack, so they get their settings now
	turned []mod // had their turn, so what is theirs stays away
	others []mod // only in the usual game
}

func (owners) best(mods []mod, name string, folder bool) (best int) {
	for _, m := range mods {
		best = max(best, m.claim(name, folder))
	}
	return best
}

// wanted says whether a file belongs to a mod that is new. In a folder that
// mods share, the first name in its path that they don't have in common says
// whose it is.
func (o owners) wanted(name string, folder bool) bool {
	parts := strings.Split(name, "/")
	isFolder := func(i int) bool { return folder || i < len(parts)-1 }
	mine := o.best(o.fresh, parts[0], isFolder(0))
	if mine == 0 || o.best(o.others, parts[0], isFolder(0)) > mine {
		return false
	}
	if o.best(o.turned, parts[0], isFolder(0)) < mine {
		return true
	}
	for i, part := range parts[1:] {
		mine, theirs := 0, 0
		for _, m := range o.fresh {
			if m.claim(parts[0], true) > 0 {
				mine = max(mine, m.claimInside(part, isFolder(i+1)))
			}
		}
		for _, m := range o.turned {
			theirs = max(theirs, m.claimInside(part, isFolder(i+1)))
		}
		if mine != theirs {
			return mine > theirs
		}
	}
	return false
}

// carrier copies settings, one file at a time. Each is put together elsewhere
// first, so that a run that is cut short never leaves half of one.
type carrier struct {
	ctx            context.Context
	from, to, work string
	tops           map[string]bool // what came along, by its name in the config folder
	left           []string
}

// bring copies what is wanted of a file or a folder and isn't there yet.
func (c *carrier) bring(top string, wanted func(name string, folder bool) bool) {
	type file struct {
		name string
		info fs.FileInfo
	}
	var files []file
	_ = filepath.WalkDir(filepath.Join(c.from, filepath.FromSlash(top)), func(full string, d fs.DirEntry, err error) error {
		if c.ctx.Err() != nil {
			return c.ctx.Err()
		}
		rel, relErr := filepath.Rel(c.from, full)
		name := filepath.ToSlash(rel)
		if relErr != nil || errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		var info fs.FileInfo
		if err == nil {
			if !d.Type().IsRegular() {
				return nil
			}
			info, err = d.Info()
		}
		if !wanted(name, d != nil && d.IsDir()) {
			return nil
		}
		if err != nil {
			c.left = append(c.left, name)
			return nil
		}
		if _, err := os.Lstat(filepath.Join(c.to, rel)); err != nil && info.Size() <= maxSetting {
			files = append(files, file{name, info})
		}
		return nil
	})
	// If it's too much, the big ones stay behind.
	slices.SortStableFunc(files, func(a, b file) int { return cmp.Compare(a.info.Size(), b.info.Size()) })
	together := int64(0)
	for _, f := range files {
		if together += f.info.Size(); together > maxTogether || c.ctx.Err() != nil {
			return
		}
		if c.copy(filepath.FromSlash(f.name), f.info.Mode().Perm()|0o600) != nil {
			c.left = append(c.left, f.name)
			continue
		}
		first, _, _ := strings.Cut(f.name, "/")
		c.tops[first] = true
	}
}

func (c *carrier) copy(name string, mode fs.FileMode) error {
	body, err := os.ReadFile(filepath.Join(c.from, name))
	if err != nil {
		return err
	}
	tmp, target := filepath.Join(c.work, "setting.tmp"), filepath.Join(c.to, name)
	defer os.Remove(tmp)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(tmp, body, mode); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}

// mod is what a jar says about itself, and about the jars inside it.
type mod struct {
	own []string // its id, and the ids it had before or stands in for
	ids []string // those, and the ids of the jars inside it

	// The texts in its code that could name its settings, in small letters. A
	// folder's name can be any word, also the id of another mod that this one
	// looks out for. So it only counts between quotes, in a class that has to
	// do with the config folder.
	files   map[string]bool
	folders map[string]bool // right in the config folder
	parts   map[string]bool // anywhere in a path

	room int // how many more bytes of jars inside it are read
}

// readMod reads a jar, and its code too when that is needed.
func readMod(jar []byte, code bool) mod {
	m := mod{room: 256 << 20}
	if code {
		m.files, m.folders, m.parts = map[string]bool{}, map[string]bool{}, map[string]bool{}
	}
	m.add(jar, 0)
	return m
}

func readAll(jars []jarFile) (mods []mod) {
	for _, jar := range jars {
		if body, err := jar.read(); err == nil {
			mods = append(mods, readMod(body, true))
		}
	}
	return mods
}

func (m *mod) add(jar []byte, depth int) {
	z, err := zip.NewReader(bytes.NewReader(jar), int64(len(jar)))
	if err != nil {
		return
	}
	if m.files != nil {
		m.addCode(z)
	}
	ids, jars := about(z)
	if depth == 0 {
		m.own = ids
	}
	m.ids = append(m.ids, ids...)
	if depth == 4 {
		return
	}
	for _, name := range jars {
		b := inside(z, name)
		if m.room -= len(b); m.room < 0 {
			return
		}
		m.add(b, depth+1)
	}
}

// about reads a mod's ids and the names of the jars inside it. Each is read by
// itself, so that a mistake in one doesn't hide the others.
func about(z *zip.Reader) (ids, jars []string) {
	// Fabric allows line breaks inside a text, and Go doesn't. Everywhere else
	// they mean the same as a space.
	b := bytes.Map(func(r rune) rune {
		if r < ' ' {
			return ' '
		}
		return r
	}, bytes.TrimPrefix(inside(z, "fabric.mod.json"), []byte("\xef\xbb\xbf")))
	var all map[string]json.RawMessage
	var id string
	if json.Unmarshal(b, &all) != nil || json.Unmarshal(all["id"], &id) != nil || id == "" {
		return nil, nil
	}
	var provides []string
	_ = json.Unmarshal(all["provides"], &provides)
	ids = slices.DeleteFunc(append([]string{id}, provides...), func(id string) bool { return id == "" })
	var list []json.RawMessage
	_ = json.Unmarshal(all["jars"], &list)
	for _, one := range list {
		var j struct{ File string }
		if json.Unmarshal(one, &j) == nil {
			jars = append(jars, j.File)
		}
	}
	return ids, jars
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

// claim says how well a name in the config folder fits the mod. 0 is not at
// all, 1 is a name in its code, and more is an id: the longer, the better.
func (m mod) claim(name string, folder bool) int {
	name = strings.ToLower(name)
	return m.byID(name, m.files[name] || folder && m.folders[name])
}

// claimInside is claim for a name further down in a folder.
func (m mod) claimInside(name string, folder bool) int {
	name = strings.ToLower(name)
	return m.byID(name, m.parts[name] || !folder && m.files[name])
}

func (m mod) byID(name string, inCode bool) (best int) {
	if inCode {
		best = 1
	}
	for _, id := range m.ids {
		best = max(best, startsWithID(name, strings.ToLower(id)))
	}
	return best
}

// startsWithID says how many letters and digits of an id a name starts with, if
// it's all of them and the name then ends or goes on with something else:
// sodium-options.json is Sodium's, and sodiumdynamiclights.toml isn't. A number
// can follow, as in fallingleaves2.json. An id of one letter is too little to go
// by.
func startsWithID(name, id string) int {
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
			return 0
		}
		at++
		letters++
	}
	rest := strings.TrimLeft(name[at:], "0123456789")
	if letters < 2 || rest != "" && word(rest[0]) {
		return 0
	}
	return letters
}

func (m *mod) addCode(z *zip.Reader) {
	for _, f := range z.File {
		if !strings.HasSuffix(f.Name, ".class") {
			continue
		}
		all, quoted := classTexts(inside(z, f.Name))
		config := false
		for i, s := range all {
			config = config || aboutConfig(s, quoted[i])
		}
		for i, s := range all {
			// Java marks the gaps in a text that is put together from pieces.
			for piece := range strings.FieldsFuncSeq(s, func(r rune) bool { return r == 1 || r == 2 }) {
				m.addText(piece, config && quoted[i])
			}
		}
	}
}

// aboutConfig says whether a text shows that a class has to do with the config
// folder: a call that asks for it, or its name between quotes.
func aboutConfig(s string, quoted bool) bool {
	if strings.HasPrefix(s, "getConfigDir") {
		return true
	}
	s = strings.Trim(s, "\x01\x02./\\")
	return quoted && (s == "config" || strings.HasPrefix(s, "config/") || strings.HasPrefix(s, "config\x01"))
}

func (m *mod) addText(s string, folder bool) {
	if len(s) > 200 {
		return
	}
	s = strings.ToLower(strings.ReplaceAll(s, `\`, "/"))
	if _, after, ok := strings.Cut(s, "config/"); ok {
		s = after
	}
	if folder {
		parts := strings.Split(strings.TrimPrefix(s, "/"), "/")
		m.folders[parts[0]] = true
		for _, part := range parts {
			m.parts[part] = true
		}
	}
	if last := path.Base(s); path.Ext(last) != "" {
		m.files[last] = true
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
