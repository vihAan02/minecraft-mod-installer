package pack

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

func TestEmbeddedPackIsValid(t *testing.T) {
	p, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if len(p.ClientFiles) == 0 {
		t.Fatal("there are no mods for players")
	}
}

func TestBadPacksAreRefused(t *testing.T) {
	good := fstest.MapFS{"overrides/config/a.toml": {Data: []byte("a")}}
	for _, name := range []string{"modrinth.index.json", "installer.json", "fabric-profile.json", "icon.png"} {
		b, err := embedded.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		good[name] = &fstest.MapFile{Data: b}
	}
	if _, err := Load(good); err != nil {
		t.Fatal(err)
	}
	index := func(change func(m map[string]any, first map[string]any)) string {
		var m map[string]any
		json.Unmarshal(good["modrinth.index.json"].Data, &m)
		change(m, m["files"].([]any)[0].(map[string]any))
		b, _ := json.Marshal(m)
		return string(b)
	}
	deps := func(m map[string]any) map[string]any { return m["dependencies"].(map[string]any) }
	for name, c := range map[string]struct{ body, want string }{
		"escape":       {index(func(m, f map[string]any) { f["path"] = "../../evil.jar" }), "unsafe"},
		"backslash":    {index(func(m, f map[string]any) { f["path"] = `mods\..\..\evil.jar` }), "unsafe"},
		"drive":        {index(func(m, f map[string]any) { f["path"] = "C:/evil.jar" }), "unsafe"},
		"own folder":   {index(func(m, f map[string]any) { f["path"] = ".installer/state.json" }), "unsafe"},
		"other host":   {index(func(m, f map[string]any) { f["downloads"] = []any{"https://example.com/a.jar"} }), "not allowed"},
		"unencrypted":  {index(func(m, f map[string]any) { f["downloads"] = []any{"ftp://cdn.modrinth.com/a.jar"} }), "not allowed"},
		"no checksum":  {index(func(m, f map[string]any) { f["hashes"] = map[string]any{"sha1": "aa"} }), "sha512"},
		"forge":        {index(func(m, f map[string]any) { deps(m)["forge"] = "50" }), "only does Fabric"},
		"wrong Fabric": {index(func(m, f map[string]any) { deps(m)["fabric-loader"] = "0.1.0" }), "build.sh"},
		"twice":        {index(func(m, f map[string]any) { m["files"] = append(m["files"].([]any), f) }), "twice"},
	} {
		bad := fstest.MapFS{}
		for k, v := range good {
			bad[k] = v
		}
		bad["modrinth.index.json"] = &fstest.MapFile{Data: []byte(c.body)}
		if _, err := Load(bad); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want something about %q", name, err, c.want)
		}
	}
}

func TestUpdatesMayComeFromAnyHost(t *testing.T) {
	for address, good := range map[string]bool{
		"": true, "https://github.com/x/y/releases/latest": true, "https://friends.example.com": true, "https://friends.example.com/w27-smp.mrpack": true,
		"http://friends.example.com": false, "friends.example.com": false, "https://": false, "https:friends": false, "https://me:secret@example.com": false, "file:///etc/hosts": false, "javascript:alert(1)": false,
	} {
		for _, which := range []string{"updates", "home"} {
			p, err := Embedded()
			if err != nil {
				t.Fatal(err)
			}
			p.Updates, p.Home, p.ClientFiles = "", "", nil
			if which == "home" {
				p.Home = address
			} else {
				p.Updates = address
			}
			if err := p.check(); (err == nil) != good {
				t.Errorf("%s %q: %v", which, address, err)
			}
		}
	}
	if CheckURL("https://friends.example.com/a.jar") == nil {
		t.Error("mods may come from any host too")
	}
}

func TestLauncherVersionJoinsTheServer(t *testing.T) {
	p, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	read := func() (v struct {
		ID, InheritsFrom, MainClass string
		Arguments                   struct {
			Game []struct {
				Rules []struct {
					Action   string
					Features map[string]bool
				}
				Value []string
			}
			JVM []string
		}
		Libraries []any
	}) {
		b, err := p.LauncherVersion()
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	p.Server.Address = ""
	if v := read(); v.ID != p.ID || v.InheritsFrom != p.Minecraft || v.MainClass == "" || len(v.Libraries) == 0 || len(v.Arguments.JVM) == 0 || len(v.Arguments.Game) != 0 {
		t.Errorf("without a server: %+v", v)
	}
	p.Server = Server{"w27-smp", "203.0.113.5:25565"}
	v := read()
	if len(v.Arguments.Game) != 1 || strings.Join(v.Arguments.Game[0].Value, " ") != "--quickPlayMultiplayer 203.0.113.5:25565" {
		t.Fatalf("with a server: %+v", v.Arguments.Game)
	}
	// The launcher's own way to read rules: the last one that fits decides.
	allowed := func(on string) bool {
		out := false
		for _, r := range v.Arguments.Game[0].Rules {
			fits := true
			for name, want := range r.Features {
				fits = fits && (name == on) == want
			}
			if fits {
				out = r.Action == "allow"
			}
		}
		return out
	}
	if !allowed("") || !allowed("has_custom_resolution") || allowed("is_quick_play_singleplayer") || allowed("is_quick_play_multiplayer") || allowed("is_quick_play_realms") {
		t.Errorf("the rules are wrong: %+v", v.Arguments.Game[0].Rules)
	}
}

func TestServerAddresses(t *testing.T) {
	for address, good := range map[string]bool{
		"": true, "203.0.113.5": true, "203.0.113.5:25565": true, "play.example.com": true, "play.example.com:1": true,
		"a b": false, "host:": false, "host:0": false, "host:70000": false, "host:1:2": false, "--demo": false, "https://x.com": false, "x/y": false, ":25565": false,
	} {
		if err := (Server{"name", address}).check(); (err == nil) != good {
			t.Errorf("%q: %v", address, err)
		}
	}
	for _, name := range []string{"", " ", "a\nb", "🎄", strings.Repeat("x", 101)} {
		if (Server{name, "host"}).check() == nil {
			t.Errorf("the name %q was accepted", name)
		}
	}
}

func TestNewerPacksAreRecognised(t *testing.T) {
	// Even one with things in it that this installer has never heard of.
	_, err := Load(fstest.MapFS{"installer.json": {Data: []byte(`{"id":"x","needs":99}`)}, "modrinth.index.json": {Data: []byte(`{"formatVersion":7}`)}})
	if !errors.Is(err, ErrNewerInstaller) {
		t.Errorf("got %v", err)
	}
}

func TestReminder(t *testing.T) {
	p, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	p.VersionID = "7"
	a, err := ReminderMod(p)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := ReminderMod(p); !bytes.Equal(a, b) {
		t.Error("the same pack gave two different files")
	}
	z, err := zip.NewReader(bytes.NewReader(a), int64(len(a)))
	if err != nil {
		t.Fatal(err)
	}
	var mod struct {
		SchemaVersion     int
		ID, Version, Icon string
	}
	words := map[string]string{}
	for name, to := range map[string]any{"fabric.mod.json": &mod, "assets/modpack-w27-smp/lang/en_us.json": &words} {
		b, err := fs.ReadFile(z, name)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, to); err != nil {
			t.Fatal(err)
		}
	}
	if mod.SchemaVersion != 1 || mod.ID != "modpack-w27-smp" || mod.Version != "7" || words["modpack.w27-smp.7"] == "" || len(words) != 1 {
		t.Errorf("got %+v and %v", mod, words)
	}
	if _, err := fs.Stat(z, mod.Icon); err != nil {
		t.Error(err)
	}
}
