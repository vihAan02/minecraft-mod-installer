package install

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// class is the start of a compiled class with these texts in it, all of them
// between quotes except the ones that end in ().
func class(texts ...string) string {
	b := []byte{0xca, 0xfe, 0xba, 0xbe, 0, 0, 0, 65}
	b = binary.BigEndian.AppendUint16(b, uint16(2*len(texts)+3))
	b = append(b, 5, 0, 0, 0, 0, 0, 0, 0, 9) // a long number, which counts double
	for i, s := range texts {
		name, isName := strings.CutSuffix(s, "()")
		if b = append(b, 8, 0, byte(2*i+4)); isName {
			b[len(b)-3] = 7
		}
		b = binary.BigEndian.AppendUint16(append(b, 1), uint16(len(name)))
		b = append(b, name...)
	}
	return string(b)
}

func modJar(t *testing.T, about string, files map[string]string) string {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	files = maps.Clone(files)
	if files == nil {
		files = map[string]string{}
	}
	files["fabric.mod.json"] = about
	for _, name := range slices.Sorted(maps.Keys(files)) {
		w, err := z.Create(name)
		if err == nil {
			_, err = w.Write([]byte(files[name]))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestSettingsComeAlong(t *testing.T) {
	s, dir := newSite(t), newMinecraft(t)
	usual := map[string]string{
		"zoomer.json":             "by id",
		"Zoomer-Client.toml":      "id in capitals and more behind it",
		"zoomers.json":            "another mod",
		"my_map/keys/one.txt":     "nested",
		"my_map/two.txt":          "nested too",
		"odd name.cfg":            "only the code says so",
		"shared/deep/a.txt":       "a folder that the code names",
		"library.json":            "a mod inside the mod",
		"oldname.txt":             "an earlier name of the mod",
		"not-in-the-pack.json":    "x",
		"not-in-the-pack/all.txt": "x",
		"shipped.toml":            "the friend's",
	}
	for name, body := range usual {
		put(t, filepath.Join(dir, "config", name), body)
	}
	before := snapshot(t, dir)
	mods := map[string]string{
		"a.jar": modJar(t, `{"id":"zoomer","jars":[{"file":"inside/l.jar"}]}`, map[string]string{"inside/l.jar": modJar(t, `{"id":"library"}`, nil)}),
		"b.jar": modJar(t, "\ufeff"+`{"id":"my-map","provides":["oldname"]}`, map[string]string{"x/Y.class": class("hello", "Odd Name.cfg", "config/shared/deep")}),
		"c.jar": modJar(t, `{"id":"shipped"}`, map[string]string{"x/Broken.class": "\xca\xfe\xba\xbe\x00\x00\x00\x41\xff\xff\x01\xff\xff"}),
		"d.jar": "not even a jar",
	}
	p := s.pack("1", "0.20.1", mods, fstest.MapFS{
		"config/shipped.toml": {Data: []byte("the pack's")},
		"config/other.toml":   {Data: []byte("the pack's")},
	})
	res, err := run(p, dir)
	if err != nil {
		t.Fatal(err)
	}
	got := snapshot(t, filepath.Join(GameDir(dir, p), "config"))
	want := maps.Clone(usual)
	for _, name := range []string{"zoomers.json", "not-in-the-pack.json", "not-in-the-pack/all.txt"} {
		delete(want, name)
	}
	want["other.toml"] = "the pack's"
	if !maps.Equal(got, want) {
		t.Errorf("the pack has the settings\n%v\nwant\n%v", got, want)
	}
	if res.Settings != 8 {
		t.Errorf("%d settings were counted, want 8", res.Settings)
	}
	after := snapshot(t, dir)
	for name, body := range before {
		if strings.HasPrefix(name, "config/") && after[name] != body {
			t.Errorf("%s changed in the usual game", name)
		}
	}
}

func TestSettingsComeAlongOnce(t *testing.T) {
	s, dir := newSite(t), newMinecraft(t)
	one, two := modJar(t, `{"id":"one"}`, nil), modJar(t, `{"id":"two"}`, nil)
	usual := func(name string) string { return filepath.Join(dir, "config", name) }
	put(t, usual("one.json"), "old one")
	put(t, usual("two.json"), "old two")
	first := s.pack("1", "0.20.1", map[string]string{"one.jar": one}, nil)
	here := func(name string) string { return filepath.Join(GameDir(dir, first), "config", name) }
	if _, err := run(first, dir); err != nil {
		t.Fatal(err)
	}
	if get(t, here("one.json")) != "old one" || get(t, here("two.json")) != "<missing>" {
		t.Fatal("the first install brought over the wrong settings")
	}

	// From here on the pack's folder has the newer settings, also where a mod
	// has given its file another name since.
	if err := os.Remove(here("one.json")); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(GameDir(dir, first), "mods", "one.jar"), "damaged")
	if res, err := run(first, dir); err != nil || res.Downloaded != 1 || res.Settings != 0 || get(t, here("one.json")) != "<missing>" {
		t.Fatalf("a repair brought the old settings back: %+v %v", res, err)
	}

	// A mod that joins the pack later gets its turn then.
	second := s.pack("2", "0.20.1", map[string]string{"one-2.jar": modJar(t, `{"id":"one","version":"2"}`, nil), "two.jar": two}, nil)
	if res, err := run(second, dir); err != nil || res.Settings != 1 || get(t, here("one.json")) != "<missing>" || get(t, here("two.json")) != "old two" {
		t.Fatalf("an update handled the settings wrongly: %+v %v", res, err)
	}

	// Leaving the pack and coming back doesn't count as new.
	if _, err := run(s.pack("3", "0.20.1", map[string]string{"one-3.jar": modJar(t, `{"id":"one","version":"3"}`, nil)}, nil), dir); err != nil {
		t.Fatal(err)
	}
	os.Remove(here("two.json"))
	if res, err := run(second, dir); err != nil || res.Settings != 0 {
		t.Fatalf("a mod that came back got its old settings: %+v %v", res, err)
	}
}

func TestSettingsAfterAnOlderInstaller(t *testing.T) {
	s, dir := newSite(t), newMinecraft(t)
	one := modJar(t, `{"id":"one"}`, nil)
	p := s.pack("1", "0.20.1", map[string]string{"one.jar": one}, nil)
	if _, err := run(p, dir); err != nil {
		t.Fatal(err)
	}
	game := GameDir(dir, p)
	old := readState(game)
	old.Mods = nil
	if err := old.write(game); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(dir, "config", "one.json"), "old")
	put(t, filepath.Join(dir, "config", "two.json"), "old")
	next := s.pack("2", "0.20.1", map[string]string{"one.jar": one, "two.jar": modJar(t, `{"id":"two"}`, nil)}, nil)
	if _, err := run(next, dir); err != nil {
		t.Fatal(err)
	}
	if got := snapshot(t, filepath.Join(game, "config")); !maps.Equal(got, map[string]string{"two.json": "old"}) {
		t.Errorf("the update brought over %v", got)
	}
}

// Most jars have the mod's version in their name, so it changes with an update.
func TestSettingsAfterAnOlderInstallerAndAnUpdate(t *testing.T) {
	s, dir := newSite(t), newMinecraft(t)
	p := s.pack("1", "0.20.1", map[string]string{"one-1.jar": modJar(t, `{"id":"one"}`, nil)}, nil)
	if _, err := run(p, dir); err != nil {
		t.Fatal(err)
	}
	game := GameDir(dir, p)
	old := readState(game)
	old.Mods = nil
	if err := old.write(game); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(dir, "config", "one.json"), "old")
	next := s.pack("2", "0.20.1", map[string]string{"one-2.jar": modJar(t, `{"id":"one","version":"2"}`, nil)}, nil)
	if res, err := run(next, dir); err != nil || res.Settings != 0 {
		t.Fatalf("a mod that was here got old settings: %+v %v", res, err)
	}
	// And a mod with a new id says which one it had.
	put(t, filepath.Join(dir, "config", "uno.json"), "old")
	third := s.pack("3", "0.20.1", map[string]string{"uno.jar": modJar(t, `{"id":"uno","provides":["one"]}`, nil)}, nil)
	if res, err := run(third, dir); err != nil || res.Settings != 0 {
		t.Fatalf("a mod with a new id got old settings: %+v %v", res, err)
	}
}

// The older installer's mods can be damaged, or never have been started.
func TestSettingsAfterAnOlderInstallerWentWrong(t *testing.T) {
	for version, want := range map[string]int{"1": 0, "": 1} {
		s, dir := newSite(t), newMinecraft(t)
		p := s.pack("1", "0.20.1", map[string]string{"one.jar": modJar(t, `{"id":"one"}`, nil)}, nil)
		if _, err := run(p, dir); err != nil {
			t.Fatal(err)
		}
		game := GameDir(dir, p)
		old := readState(game)
		old.Mods, old.Version = nil, version
		if err := old.write(game); err != nil {
			t.Fatal(err)
		}
		if version != "" {
			put(t, filepath.Join(game, "mods", "one.jar"), "damaged")
		}
		put(t, filepath.Join(dir, "config", "one.json"), "old")
		if res, err := run(p, dir); err != nil || res.Settings != want {
			t.Errorf("after version %q: %+v %v, want %d settings", version, res, err, want)
		}
	}
}

// Mods look out for other mods, so their code has those names in it too.
func TestSettingsOfModsThatAreOnlyNamed(t *testing.T) {
	s, dir := newSite(t), newMinecraft(t)
	config := filepath.Join(dir, "config")
	put(t, filepath.Join(config, "worldedit", "schematics", "house.schem"), "x")
	put(t, filepath.Join(config, "create", "b.txt"), "x")
	put(t, filepath.Join(config, "unusual", "a.txt"), "mine")
	p := s.pack("1", "0.20.1", map[string]string{"one.jar": modJar(t, `{"id":"one"}`, map[string]string{
		"x/Others.class": class("isModLoaded", "worldedit"),
		"x/Config.class": class("getConfigDir()", "create()", "unusual"),
		"x/Field.class":  class("config()", "worldedit"), // something else that is called config
	})}, nil)
	if _, err := run(p, dir); err != nil {
		t.Fatal(err)
	}
	if got := snapshot(t, filepath.Join(GameDir(dir, p), "config")); !maps.Equal(got, map[string]string{"unusual/a.txt": "mine"}) {
		t.Errorf("the pack got %v", got)
	}
}

// The mods work without their old settings, so nothing about them may stop an
// install.
func TestSettingsThatCantBeCopied(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a link")
	}
	s, dir := newSite(t), newMinecraft(t)
	put(t, filepath.Join(dir, "config", "one.json"), "old")
	p := s.pack("1", "0.20.1", map[string]string{"one.jar": modJar(t, `{"id":"one"}`, nil)}, nil)
	game := GameDir(dir, p)
	if err := os.MkdirAll(game, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "nowhere", "at-all"), filepath.Join(game, "config")); err != nil {
		t.Fatal(err)
	}
	if res, err := run(p, dir); err != nil || res.Settings != 0 {
		t.Fatalf("the install stopped: %+v %v", res, err)
	}
	if !Intact(dir, p) {
		t.Error("the mods aren't in place")
	}
}

func TestSettingsStopWhenTheWindowCloses(t *testing.T) {
	dir, game, work := t.TempDir(), t.TempDir(), t.TempDir()
	put(t, filepath.Join(dir, "config", "one.json"), "old")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	jar := modJar(t, `{"id":"one"}`, nil)
	jars := []jarFile{{"mods/one.jar", func() ([]byte, error) { return []byte(jar), nil }}}
	if got, err := carrySettings(ctx, dir, game, work, jars, state{}); !errors.Is(err, context.Canceled) || got.carried != 0 {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestSettingsAreNeverReplaced(t *testing.T) {
	s, dir := newSite(t), newMinecraft(t)
	put(t, filepath.Join(dir, "config", "one.json"), "old")
	put(t, filepath.Join(dir, "config", "one", "a.txt"), "old")
	p := s.pack("1", "0.20.1", map[string]string{"one.jar": modJar(t, `{"id":"one"}`, nil)}, nil)
	config := filepath.Join(GameDir(dir, p), "config")
	put(t, filepath.Join(config, "one.json"), "new")
	put(t, filepath.Join(config, "one", "b.txt"), "new")
	if _, err := run(p, dir); err != nil {
		t.Fatal(err)
	}
	if got := snapshot(t, config); !maps.Equal(got, map[string]string{"one.json": "new", "one/a.txt": "old", "one/b.txt": "new"}) {
		t.Errorf("settings that were there became %v", got)
	}
}

func TestSettingsThatStayBehind(t *testing.T) {
	s, dir := newSite(t), newMinecraft(t)
	config := filepath.Join(dir, "config")
	put(t, filepath.Join(config, "one.json"), "fine")
	put(t, filepath.Join(config, "one-cache.bin"), "")
	if err := os.Truncate(filepath.Join(config, "one-cache.bin"), maxSetting+1); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(config, "one", "d"), "small")
	for _, name := range []string{"a", "b", "c"} { // each is fine, but not all of them
		put(t, filepath.Join(config, "one", name), "")
		if err := os.Truncate(filepath.Join(config, "one", name), maxTogether/2-1); err != nil {
			t.Fatal(err)
		}
	}
	if runtime.GOOS != "windows" {
		put(t, filepath.Join(dir, "secret.txt"), "elsewhere")
		if err := os.Symlink(filepath.Join(dir, "secret.txt"), filepath.Join(config, "one-link.txt")); err != nil {
			t.Fatal(err)
		}
	}
	p := s.pack("1", "0.20.1", map[string]string{"one.jar": modJar(t, `{"id":"one"}`, nil)}, nil)
	if _, err := run(p, dir); err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(snapshot(t, filepath.Join(GameDir(dir, p), "config")))); !slices.Equal(got, []string{"one.json", "one/a", "one/d"}) {
		t.Errorf("the pack got %v", got)
	}
}

// What couldn't be copied gets another try, and nothing else does.
func TestSettingsAreTriedAgain(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs files that can't be read")
	}
	s, dir := newSite(t), newMinecraft(t)
	usual := filepath.Join(dir, "config")
	for _, name := range []string{"one.json", "one/a.txt", "one/b.txt", "one/deep/c.txt"} {
		put(t, filepath.Join(usual, name), "mine")
	}
	locked := []string{"one.json", "one/b.txt", "one/deep"}
	for _, name := range locked {
		if err := os.Chmod(filepath.Join(usual, name), 0); err != nil {
			t.Fatal(err)
		}
	}
	unlock := func() {
		for _, name := range locked {
			os.Chmod(filepath.Join(usual, name), 0o755)
		}
	}
	defer unlock()
	p := s.pack("1", "0.20.1", map[string]string{"one.jar": modJar(t, `{"id":"one"}`, nil)}, nil)
	here := filepath.Join(GameDir(dir, p), "config")
	// Having played before this install doesn't count.
	log, before := filepath.Join(GameDir(dir, p), "logs", "latest.log"), time.Now().Add(-time.Hour)
	put(t, log, "")
	if err := os.Chtimes(log, before, before); err != nil {
		t.Fatal(err)
	}
	res, err := run(p, dir)
	if got := snapshot(t, here); err != nil || res.Unsettled != 3 || !maps.Equal(got, map[string]string{"one/a.txt": "mine"}) {
		t.Fatalf("first run: %+v %v, the pack got %v", res, err, got)
	}
	unlock()
	os.Remove(filepath.Join(here, "one", "a.txt")) // this one had its turn
	put(t, filepath.Join(here, "one", "b.txt"), "new")
	res, err = run(p, dir)
	want := map[string]string{"one.json": "mine", "one/b.txt": "new", "one/deep/c.txt": "mine"}
	if got := snapshot(t, here); err != nil || res.Unsettled != 0 || !maps.Equal(got, want) {
		t.Fatalf("second run: %+v %v, the pack got %v", res, err, got)
	}
	if left := readState(GameDir(dir, p)).Retry; len(left) != 0 {
		t.Errorf("%v is still to do", left)
	}
}

// Once the friend has played, the mods have newer settings, maybe under other
// names. The old ones would get in their way.
func TestSettingsAreNotTriedAgainAfterPlaying(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs files that can't be read")
	}
	for _, locked := range []string{"config", "config/one.txt"} {
		s, dir := newSite(t), newMinecraft(t)
		put(t, filepath.Join(dir, "config", "one.txt"), "old")
		put(t, filepath.Join(dir, "config", "two.txt"), "mine")
		one := modJar(t, `{"id":"one"}`, nil)
		first := s.pack("1", "0.20.1", map[string]string{"one.jar": one}, nil)
		os.Chmod(filepath.Join(dir, locked), 0)
		res, err := run(first, dir)
		os.Chmod(filepath.Join(dir, locked), 0o755)
		if err != nil || res.Unsettled != 1 {
			t.Fatalf("%s: %+v %v", locked, res, err)
		}
		game := GameDir(dir, first)
		log := filepath.Join(game, "logs", "latest.log")
		put(t, log, "")
		later := time.Now().Add(time.Minute)
		if err := os.Chtimes(log, later, later); err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(game, "config", "onedir", "one.txt"), "new")
		next := s.pack("2", "0.20.1", map[string]string{"one.jar": one, "two.jar": modJar(t, `{"id":"two"}`, nil)}, nil)
		res, err = run(next, dir)
		want := map[string]string{"onedir/one.txt": "new", "two.txt": "mine"}
		if got := snapshot(t, filepath.Join(game, "config")); err != nil || res.Unsettled != 0 || !maps.Equal(got, want) {
			t.Errorf("%s: %+v %v, the pack got %v", locked, res, err, got)
		}
	}
}

func TestSettingsFolderThatCantBeRead(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder that can't be read")
	}
	s, dir := newSite(t), newMinecraft(t)
	usual := filepath.Join(dir, "config")
	put(t, filepath.Join(usual, "one.json"), "mine")
	put(t, filepath.Join(usual, "two.json"), "of another mod")
	os.Chmod(usual, 0)
	defer os.Chmod(usual, 0o755)
	p := s.pack("1", "0.20.1", map[string]string{"one.jar": modJar(t, `{"id":"one"}`, nil)}, nil)
	if res, err := run(p, dir); err != nil || res.Unsettled != 1 || res.Settings != 0 {
		t.Fatalf("first run: %+v %v", res, err)
	}
	os.Chmod(usual, 0o755)
	res, err := run(p, dir)
	if got := snapshot(t, filepath.Join(GameDir(dir, p), "config")); err != nil || res.Unsettled != 0 || !maps.Equal(got, map[string]string{"one.json": "mine"}) {
		t.Errorf("second run: %+v %v, the pack got %v", res, err, got)
	}
	// With no new mod there is nothing to bring, so nothing is missing.
	os.Chmod(usual, 0)
	if res, err := run(p, dir); err != nil || res.Unsettled != 0 {
		t.Errorf("third run: %+v %v", res, err)
	}
}

// A mod that joins later gets what is its own, and nothing that belongs to a
// mod that has had its turn.
func TestSettingsOfAModThatJoinsLater(t *testing.T) {
	s, dir := newSite(t), newMinecraft(t)
	mine := map[string]string{
		"one.txt":           "one moved this to a new file since",
		"one-extra.json":    "two's by id",
		"shared/small.txt":  "one's",
		"shared/big/a.txt":  "two's",
		"shared/common.txt": "of both",
	}
	first := s.pack("1", "0.20.1", map[string]string{"one.jar": modJar(t, `{"id":"one"}`, map[string]string{
		"x/C.class": class("getConfigDir()", "shared/small.txt", "common.txt", "one-extra.json"),
	})}, nil)
	if _, err := run(first, dir); err != nil {
		t.Fatal(err)
	}
	here := filepath.Join(GameDir(dir, first), "config")
	put(t, filepath.Join(here, "shared", "new.txt"), "from playing")
	for name, body := range mine {
		put(t, filepath.Join(dir, "config", name), body)
	}
	one := modJar(t, `{"id":"one"}`, map[string]string{"x/C.class": class("getConfigDir()", "shared/small.txt", "common.txt", "one-extra.json")})
	two := modJar(t, `{"id":"one-extra"}`, map[string]string{"x/C.class": class("getConfigDir()", "shared/big", "common.txt", "one.txt")})
	if _, err := run(s.pack("2", "0.20.1", map[string]string{"one.jar": one, "two.jar": two}, nil), dir); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"shared/new.txt": "from playing", "one-extra.json": mine["one-extra.json"], "shared/big/a.txt": mine["shared/big/a.txt"]}
	if got := snapshot(t, here); !maps.Equal(got, want) {
		t.Errorf("the pack got\n%v\nwant\n%v", got, want)
	}
}

// The usual game can have mods that the pack doesn't, and theirs is theirs.
func TestSettingsOfModsThatThePackDoesntHave(t *testing.T) {
	s, dir := newSite(t), newMinecraft(t)
	for _, name := range []string{"one-lights.toml", "one-options.json", "map/a.txt", "lib.json"} {
		put(t, filepath.Join(dir, "config", name), "x")
	}
	put(t, filepath.Join(dir, "mods", "lights.jar"), modJar(t, `{"id":"onelights"}`, nil))
	put(t, filepath.Join(dir, "mods", "map.JAR"), modJar(t, `{"id":"map"}`, nil))
	put(t, filepath.Join(dir, "mods", "lib.jar"), modJar(t, `{"id":"lib"}`, nil))
	put(t, filepath.Join(dir, "mods", "one.jar"), modJar(t, `{"id":"one","provides":["one-options"]}`, nil))
	put(t, filepath.Join(dir, "mods", "broken.jar"), "x")
	p := s.pack("1", "0.20.1", map[string]string{"one.jar": modJar(t, `{"id":"one","jars":[{"file":"l.jar"}]}`, map[string]string{
		"l.jar":     modJar(t, `{"id":"lib"}`, nil),
		"x/C.class": class("getConfigDir()", "map"),
	})}, nil)
	if _, err := run(p, dir); err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(snapshot(t, filepath.Join(GameDir(dir, p), "config")))); !slices.Equal(got, []string{"lib.json", "one-options.json"}) {
		t.Errorf("the pack got %v", got)
	}
}

// Fabric takes line breaks inside a text, and other mistakes too.
func TestSettingsOfModsWithOddities(t *testing.T) {
	s, dir := newSite(t), newMinecraft(t)
	names := []string{"breaks.json", "types.json", "types-inner.json", "OddName.cfg", "oddfolder/a.txt"}
	for _, name := range names {
		put(t, filepath.Join(dir, "config", name), "x")
	}
	p := s.pack("1", "0.20.1", map[string]string{
		"a.jar": modJar(t, "{\"id\":\"breaks\",\"description\":\"two\nlines\"}", nil),
		"b.jar": modJar(t, `{"id":"types","provides":"x","jars":[7,{"file":"i.jar"}]}`, map[string]string{"i.jar": modJar(t, `{"id":"types-inner"}`, nil)}),
		"c.jar": modJar(t, `{"id":"pieces"}`, map[string]string{
			"x/A.class": class("config\x01OddName.cfg"),
			"x/B.class": class("getConfigDir()", "\x01/oddfolder/\x01"),
		}),
	}, nil)
	if _, err := run(p, dir); err != nil {
		t.Fatal(err)
	}
	slices.Sort(names)
	if got := slices.Sorted(maps.Keys(snapshot(t, filepath.Join(GameDir(dir, p), "config")))); !slices.Equal(got, names) {
		t.Errorf("the pack got %v", got)
	}
}

// Version 2 wrote down the new mods before it put them in place.
func TestSettingsAfterAnOlderUpdateThatWasCutShort(t *testing.T) {
	s, dir := newSite(t), newMinecraft(t)
	one, two := modJar(t, `{"id":"one"}`, nil), modJar(t, `{"id":"two"}`, nil)
	first := s.pack("1", "0.20.1", map[string]string{"one.jar": one}, nil)
	if _, err := run(first, dir); err != nil {
		t.Fatal(err)
	}
	game := GameDir(dir, first)
	old := readState(game)
	old.Mods = nil
	old.Files["mods/two.jar"] = hashBytes([]byte(two))
	if err := old.write(game); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(dir, "config", "one.json"), "old")
	put(t, filepath.Join(dir, "config", "two.json"), "mine")
	if _, err := run(s.pack("2", "0.20.1", map[string]string{"one.jar": one, "two.jar": two}, nil), dir); err != nil {
		t.Fatal(err)
	}
	if got := snapshot(t, filepath.Join(game, "config")); !maps.Equal(got, map[string]string{"two.json": "mine"}) {
		t.Errorf("the pack got %v", got)
	}
}

// A jar can list the same big jar again and again.
func TestReadModStopsAtTooMuch(t *testing.T) {
	big := modJar(t, `{"id":"in"}`, map[string]string{"pad.bin": strings.Repeat("\x00", 1<<20)})
	jar := modJar(t, `{"id":"out","jars":[`+strings.Repeat(`{"file":"in.jar"},`, 20)+`{"file":"in.jar"}]}`, map[string]string{"in.jar": big})
	m := mod{room: 3*len(big) + 1}
	m.add([]byte(jar), 0)
	if len(m.ids) != 4 || !slices.Equal(m.own, []string{"out"}) {
		t.Errorf("read %v", m.ids)
	}
}

func TestStartsWithID(t *testing.T) {
	for _, c := range []struct {
		name, id string
		want     bool
	}{
		{"sodium-options.json", "sodium", true},
		{"sodium", "sodium", true},
		{"sodiumdynamiclights.toml", "sodium", false},
		{"cloth_config.json", "cloth-config", true},
		{"clothconfig.json", "cloth-config", true},
		{"cloth.json", "cloth-config", false},
		{"yet_another_config_lib_v3.json", "yet_another_config_lib_v3", true},
		{"x.json", "x", false},
		{"fallingleaves2.json", "fallingleaves", true},
		{"map3d.json", "map", false},
		{"", "sodium", false},
		{"anything", "", false},
	} {
		if got := startsWithID(c.name, c.id) > 0; got != c.want {
			t.Errorf("startsWithID(%q, %q) is %v", c.name, c.id, got)
		}
	}
}
