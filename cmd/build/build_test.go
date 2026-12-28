package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"modpackinstaller/pack"
)

func TestVersions(t *testing.T) {
	last := Latest{Version: "7", ContentHash: "a"}
	for _, c := range []struct{ asked, hash, want, err string }{
		{"auto", "b", "8", ""},
		{"1.2", "b", "1.2", ""},
		{"7", "b", "", "already built"},
		{"7", "a", "7", ""},
		{"../x", "b", "", "may only use"},
	} {
		got, err := nextVersion(c.asked, last, c.hash)
		if got != c.want || (err == nil) != (c.err == "") || (err != nil && !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%s: got %q, %v", c.asked, got, err)
		}
	}
	if got, _ := nextVersion("auto", Latest{}, "a"); got != "1" {
		t.Errorf("the first version is %q", got)
	}
	if got := safeName("Vi's  Pack: Édition/2", "x"); got != "Vi-s-Pack-dition-2" {
		t.Errorf("got %q", got)
	}
	if got := safeName("サーバー", "fallback"); got != "fallback" {
		t.Errorf("got %q", got)
	}
}

func TestBuildNumbersEachNewList(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	if _, err := exec.LookPath("xorriso"); err != nil && runtime.GOOS != "linux" {
		t.Skip("the Mac disk image can only be made on Linux")
	}
	packDir, out := t.TempDir(), t.TempDir()
	b, err := os.ReadFile("../../pack/modrinth.index.json")
	if err != nil {
		t.Fatal(err)
	}
	var list map[string]any
	json.Unmarshal(b, &list)
	// The real list changes with every Install in the dashboard, so the mods
	// here are made up. Only the versions of Minecraft and Fabric are real.
	mod := func(name, client string) any {
		return map[string]any{
			"path":      "mods/" + name + ".jar",
			"hashes":    map[string]any{"sha512": strings.Repeat("a", 128)},
			"env":       map[string]any{"client": client, "server": "required"},
			"downloads": []any{"https://cdn.modrinth.com/data/AAAAAAAA/versions/x/" + name + ".jar"},
			"fileSize":  1,
		}
	}
	server, one, two := mod("Server-only", "unsupported"), mod("one", "required"), mod("two", "required")
	list["files"] = []any{server, one, two}
	write := func() {
		b, _ := json.Marshal(list)
		os.WriteFile(filepath.Join(packDir, "modrinth.index.json"), b, 0o644)
	}
	run := func(want string) Latest {
		t.Helper()
		write()
		if err := build(packDir, out, false); err != nil {
			t.Fatal(err)
		}
		var l Latest
		b, _ := os.ReadFile(filepath.Join(out, "latest.json"))
		json.Unmarshal(b, &l)
		if l.Version != want || !l.Windows.isIn(out) || !l.Mac.isIn(out) || !l.Pack.isIn(out) {
			t.Fatalf("got %+v, want version %s", l, want)
		}
		return l
	}
	first := run("1")
	if first.Mods != 2 {
		t.Errorf("friends get 2 of the 3 mods, and it says %d", first.Mods)
	}
	if again := run("1"); again.BuiltAt != first.BuiltAt {
		t.Error("it rebuilt with nothing changed")
	}
	os.Remove(filepath.Join(out, first.Windows.File))
	if err := build(packDir, out, true); err != nil {
		t.Fatal(err)
	}
	if first.Windows.isIn(out) {
		t.Error("it rebuilt a version that is published already")
	}
	b, err = os.ReadFile(filepath.Join(out, first.Pack.File))
	if err != nil {
		t.Fatal(err)
	}
	if p, err := pack.Open(b); err != nil || p.VersionID != "1" {
		t.Errorf("the pack friends update from is wrong: %v", err)
	}
	list["files"] = []any{one, two}
	write()
	if err := build(packDir, out, true); err != nil {
		t.Fatal(err)
	}
	if first.Windows.isIn(out) {
		t.Error("friends would update for a mod that only the server ran")
	}
	list["files"] = []any{server, two}
	if l := run("2"); l.Mods != 1 {
		t.Errorf("got %d mods", l.Mods)
	}
	two.(map[string]any)["path"] = "../x.jar"
	write()
	if err := build(packDir, out, false); err == nil || !strings.Contains(err.Error(), "unsafe") {
		t.Errorf("a bad list gave %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "latest.json")); !strings.Contains(string(b), `"version": "2"`) {
		t.Error("a failed build changed latest.json")
	}
}

func TestPackInOneFile(t *testing.T) {
	dir, to := t.TempDir(), filepath.Join(t.TempDir(), "x.mrpack")
	if err := copyTree("../../pack", dir); err != nil {
		t.Fatal(err)
	}
	if err := setVersion(filepath.Join(dir, "modrinth.index.json"), "12"); err != nil {
		t.Fatal(err)
	}
	for _, withFiles := range []bool{false, true} {
		if withFiles {
			if err := writeFile(filepath.Join(dir, "overrides", "config", "a.toml"), []byte("a")); err != nil {
				t.Fatal(err)
			}
		}
		if err := writePack(dir, to); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(to)
		p, err := pack.Open(b)
		if err != nil || p.VersionID != "12" || string(p.Archive) != string(b) {
			t.Fatalf("got %+v, %v", p, err)
		}
		if _, err := fs.Stat(p.Overrides, "config/a.toml"); (err == nil) != withFiles {
			t.Errorf("shipped files: %v", err)
		}
	}
	// Installers that friends already have only know today's hosts.
	settings, there := filepath.Join(dir, "installer.json"), pack.Settings{ID: "w27-smp", Updates: "https://friends.example.com/w27-smp.mrpack", Home: "https://github.com/x/y"}
	b, _ := json.Marshal(there)
	os.WriteFile(settings, b, 0o644)
	if err := writePack(dir, to); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(to)
	if p, err := pack.Open(b); err != nil || p.Updates != "" || p.Home != there.Home || p.ID != there.ID {
		t.Errorf("older installers get %+v, %v", p, err)
	}
	os.WriteFile(filepath.Join(dir, "modrinth.index.json"), []byte("{}"), 0o644)
	if err := writePack(dir, to); err == nil {
		t.Error("a broken pack was written")
	}
}

func TestFabricFollowsTheList(t *testing.T) {
	asked := 0
	answer := `{"id":"fabric-loader-%[2]s-%[1]s","inheritsFrom":"%[1]s","mainClass":"x","time":"%[3]d","releaseTime":"%[3]d"}`
	fabric := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		part := strings.Split(r.URL.Path, "/")
		fmt.Fprintf(w, answer, part[1], part[2], asked)
	}))
	defer fabric.Close()
	usual := fabricMeta
	defer func() { fabricMeta = usual }()
	fabricMeta = fabric.URL + "/%s/%s"

	dir, cache := t.TempDir(), t.TempDir()
	if err := copyTree("../../pack", dir); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "modrinth.index.json")
	need := func(minecraft, loader string) {
		t.Helper()
		var list map[string]any
		b, _ := os.ReadFile(file)
		json.Unmarshal(b, &list)
		list["dependencies"] = map[string]string{"minecraft": minecraft, "fabric-loader": loader}
		b, _ = json.Marshal(list)
		os.WriteFile(file, b, 0o644)
	}
	hash := func() string {
		t.Helper()
		h, err := contentHash(dir)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	// The real pack must never be for these, or there would be nothing to ask.
	for i, v := range [][2]string{{"99.1", "0.99.1"}, {"99.1", "0.99.2"}} {
		need(v[0], v[1])
		if err := useFabricProfile(dir, cache); err != nil {
			t.Fatal(err)
		}
		p, err := pack.Load(os.DirFS(dir))
		if err != nil || p.FabricID != "fabric-loader-"+v[1]+"-"+v[0] || p.Minecraft != v[0] || asked != i+1 {
			t.Fatalf("%v: got %+v, %v after %d questions", v, p, err, asked)
		}
	}
	before := hash()
	if err := useFabricProfile(dir, cache); err != nil || asked != 2 {
		t.Errorf("it asked again for a profile that fits: %v", err)
	}
	// GitHub starts from the old profile every time, and asks again.
	if err := copyFile("../../pack/fabric-profile.json", filepath.Join(dir, "fabric-profile.json")); err != nil {
		t.Fatal(err)
	}
	if err := useFabricProfile(dir, t.TempDir()); err != nil || asked != 3 || hash() != before {
		t.Errorf("the same versions make another pack: %v", err)
	}
	// Neither does a mod that only the server runs.
	edit := func(f func(first map[string]any)) {
		t.Helper()
		var list map[string]any
		b, _ := os.ReadFile(file)
		json.Unmarshal(b, &list)
		f(list["files"].([]any)[0].(map[string]any))
		b, _ = json.Marshal(list)
		os.WriteFile(file, b, 0o644)
	}
	edit(func(m map[string]any) { m["env"] = map[string]any{"client": "required", "server": "required"} })
	both := hash()
	edit(func(m map[string]any) { m["env"].(map[string]any)["server"] = "unsupported" })
	if hash() != both {
		t.Error("friends would update for the server's part of a mod")
	}
	edit(func(m map[string]any) { m["env"].(map[string]any)["client"] = "unsupported" })
	without := hash()
	if without == both {
		t.Error("a mod that friends no longer get counts as the same pack")
	}
	edit(func(m map[string]any) { m["fileSize"] = 1 })
	if hash() != without {
		t.Error("friends would update for a mod that only the server runs")
	}
	need("99.2", "0.99.2")
	if hash() == without {
		t.Error("another Minecraft counts as the same pack")
	}
	answer = `{"id":"something else"}`
	if err := useFabricProfile(dir, cache); err == nil || !strings.Contains(err.Error(), "no profile") {
		t.Errorf("a wrong answer gave %v", err)
	}
}
