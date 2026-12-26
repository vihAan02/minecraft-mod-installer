package install

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// class is the start of a compiled class with these texts in it.
func class(texts ...string) string {
	b := []byte{0xca, 0xfe, 0xba, 0xbe, 0, 0, 0, 65}
	b = binary.BigEndian.AppendUint16(b, uint16(len(texts)+4))
	b = append(b, 5, 0, 0, 0, 0, 0, 0, 0, 9) // a long number, which counts double
	b = append(b, 8, 0, 4)
	for _, s := range texts {
		b = binary.BigEndian.AppendUint16(append(b, 1), uint16(len(s)))
		b = append(b, s...)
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
	if got := snapshot(t, config); !maps.Equal(got, map[string]string{"one.json": "new", "one/b.txt": "new"}) {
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
	if got := snapshot(t, filepath.Join(GameDir(dir, p), "config")); !maps.Equal(got, map[string]string{"one.json": "fine"}) {
		t.Errorf("the pack got %v", slices.Collect(maps.Keys(got)))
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
		{"", "sodium", false},
		{"anything", "", false},
	} {
		if got := startsWithID(c.name, c.id); got != c.want {
			t.Errorf("startsWithID(%q, %q) is %v", c.name, c.id, got)
		}
	}
}
