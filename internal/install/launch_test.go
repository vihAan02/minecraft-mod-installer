package install

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"modpackinstaller/pack"
)

// lines lists a servers.dat as "name=address".
func lines(t *testing.T, list string) string {
	t.Helper()
	root, err := readNBT([]byte(list))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, item := range root[root.find("servers")].value.(nbtList).items {
		out = append(out, item.(nbtFields).text("name")+"="+item.(nbtFields).text("ip"))
	}
	return strings.Join(out, " ")
}

func TestServerList(t *testing.T) {
	ours := pack.Server{Name: "w27-smp", Address: "203.0.113.5:25565"}
	list, err := withServer(nil, ours, "")
	if err != nil {
		t.Fatal(err)
	}
	// Written out by hand from Minecraft's description of the format.
	want := "\x0a\x00\x00" + "\x09\x00\x07servers\x0a\x00\x00\x00\x01" +
		"\x08\x00\x04name\x00\x07w27-smp" + "\x08\x00\x02ip\x00\x11203.0.113.5:25565" + "\x01\x00\x06hidden\x00" + "\x00" + "\x00"
	if string(list) != want {
		t.Fatalf("got  %q\nwant %q", list, want)
	}

	// Someone else's line, with an icon and tags of every other kind.
	other := "\x08\x00\x02ip\x00\x05mc.eg" + "\x08\x00\x04name\x00\x05caf\xc3\xa9" + "\x08\x00\x04icon\x00\x03abc" + "\x01\x00\x0eacceptTextures\x01" +
		"\x02\x00\x01a\x01\x02" + "\x03\x00\x01b\x01\x02\x03\x04" + "\x04\x00\x01c12345678" + "\x05\x00\x01d1234" + "\x06\x00\x01e12345678" +
		"\x07\x00\x01f\x00\x00\x00\x02xy" + "\x0b\x00\x01g\x00\x00\x00\x01wxyz" + "\x0c\x00\x01h\x00\x00\x00\x0112345678" + "\x09\x00\x01i\x00\x00\x00\x00\x00" + "\x00"
	theirs := "\x0a\x00\x00" + "\x03\x00\x05extra\x00\x00\x00\x07" + "\x09\x00\x07servers\x0a\x00\x00\x00\x01" + other + "\x00"
	both, err := withServer([]byte(theirs), ours, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := lines(t, string(both)); got != "w27-smp=203.0.113.5:25565 café=mc.eg" {
		t.Errorf("got %s", got)
	}
	if !strings.Contains(string(both), other) || !strings.Contains(string(both), "\x03\x00\x05extra\x00\x00\x00\x07") {
		t.Error("someone else's line changed")
	}
	if again, _ := withServer(both, ours, ours.Address); string(again) != string(both) {
		t.Error("a second run changed the list")
	}
	moved, err := withServer(both, pack.Server{Name: "w27", Address: "play.example.com"}, "203.0.113.5:25565")
	if err != nil || lines(t, string(moved)) != "w27=play.example.com café=mc.eg" {
		t.Errorf("after a move: %v %s", err, lines(t, string(moved)))
	}

	// Every way to cut a list short is refused, and none of them crashes.
	for n := 1; n < len(theirs); n++ {
		if _, err := withServer([]byte(theirs[:n]), ours, ""); err == nil {
			t.Fatalf("a list cut off after %d bytes was accepted", n)
		}
	}
	if _, err := withServer([]byte("\x0a\x00\x00\x0c\x00\x01h\x7f\xff\xff\xff"), ours, ""); err == nil {
		t.Error("an impossible length was accepted")
	}
	if _, err := withServer([]byte("\x0a\x00\x00"+strings.Repeat("\x0a\x00\x00", 100000)), ours, ""); err == nil {
		t.Error("endless nesting was accepted")
	}
}

func TestStraightIntoTheWorld(t *testing.T) {
	s, dir := newSite(t), newMinecraft(t)
	put(t, filepath.Join(dir, "options.txt"), "version:5141\r\nonboardAccessibility:true\r\nfov:0.5\r\nkey_key.jump:key.keyboard.j\r\n")
	p := s.pack("1", "0.20.1", map[string]string{"a.jar": "mod a"}, nil)
	if _, err := run(p, dir); err != nil {
		t.Fatal(err)
	}
	game := GameDir(dir, p)
	options, servers := filepath.Join(game, "options.txt"), filepath.Join(game, "servers.dat")
	if got := get(t, options); got != "version:5141\nfov:0.5\nkey_key.jump:key.keyboard.j\nonboardAccessibility:false\n" {
		t.Errorf("the settings are %q", got)
	}
	if got := lines(t, get(t, servers)); got != "w27-smp=203.0.113.5:25565" {
		t.Errorf("the list is %s", got)
	}
	if v := get(t, filepath.Join(dir, "versions", "server-modpack", "server-modpack.json")); !strings.Contains(v, "--quickPlayMultiplayer") {
		t.Error("Play doesn't join the server")
	}

	// An update leaves the settings alone, and follows the server.
	put(t, options, "mine")
	jar := filepath.Join(dir, "versions", "server-modpack", "server-modpack.jar")
	put(t, jar, "the game, copied by the launcher")
	if _, err := run(p, dir); err != nil || get(t, jar) == "<missing>" {
		t.Errorf("a repair threw the game away: %v", err)
	}
	p = s.pack("2", "0.20.1", map[string]string{"a.jar": "mod a"}, nil)
	p.Server.Address = "play.example.com"
	if _, err := run(p, dir); err != nil {
		t.Fatal(err)
	}
	if get(t, options) != "mine" || lines(t, get(t, servers)) != "w27-smp=play.example.com" || get(t, jar) != "<missing>" {
		t.Errorf("after an update: %q, %s, %q", get(t, options), lines(t, get(t, servers)), get(t, jar))
	}

	// A list that nobody can read is not the installer's to throw away.
	put(t, servers, "garbage")
	if _, err := run(p, dir); err != nil || get(t, servers) != "garbage" {
		t.Errorf("%v %q", err, get(t, servers))
	}
}

func TestUpdateToAnotherMinecraft(t *testing.T) {
	s, dir := newSite(t), newMinecraft(t)
	p := s.pack("1", "0.20.1", map[string]string{"a-26.jar": "mod a"}, nil)
	if _, err := run(p, dir); err != nil {
		t.Fatal(err)
	}
	game := GameDir(dir, p)
	jar := filepath.Join(dir, "versions", "server-modpack", "server-modpack.jar")
	put(t, jar, "the old game, copied by the launcher")
	put(t, filepath.Join(game, "saves", "Mine", "level.dat"), "my world")

	next := s.pack("2", "0.21.0", map[string]string{"a-27.jar": "mod a for 27.1"}, nil)
	next.Minecraft, next.FabricID = "27.1", "fabric-loader-0.21.0-27.1"
	next.FabricProfile = []byte(`{"id":"fabric-loader-0.21.0-27.1","inheritsFrom":"27.1","libraries":[{"name":"net.fabricmc:fabric-loader:0.21.0"}]}`)
	if Intact(dir, next) {
		t.Error("the old version counts as the new one")
	}
	if _, err := run(next, dir); err != nil {
		t.Fatal(err)
	}
	version := get(t, filepath.Join(dir, "versions", "server-modpack", "server-modpack.json"))
	if !strings.Contains(version, `"inheritsFrom": "27.1"`) || !strings.Contains(version, "fabric-loader:0.21.0") || strings.Contains(version, "26.4.1") {
		t.Errorf("the launcher starts %s", version)
	}
	if get(t, jar) != "<missing>" {
		t.Error("the launcher would start the old game")
	}
	for _, folder := range []string{"versions", "modpacks"} {
		if all, _ := os.ReadDir(filepath.Join(dir, folder)); len(all) != 1 {
			t.Errorf("there are %d folders in %s", len(all), folder)
		}
	}
	for _, name := range profileFileNames {
		if all := profiles(t, filepath.Join(dir, name)); len(all) != 3 || all["server-modpack"]["lastVersionId"] != "server-modpack" {
			t.Errorf("%s has %v", name, all)
		}
	}
	if get(t, filepath.Join(game, "saves", "Mine", "level.dat")) != "my world" || get(t, filepath.Join(dir, "saves", "World", "level.dat")) != "world" {
		t.Error("a world is gone")
	}
	if get(t, filepath.Join(game, "mods", "a-26.jar")) != "<missing>" || !Intact(dir, next) {
		t.Error("the mods are not the new ones")
	}
}

func TestFirstEverStart(t *testing.T) {
	s, dir := newSite(t), newMinecraft(t)
	p := s.pack("1", "0.20.1", nil, fstest.MapFS{"config/a": {Data: []byte("a")}})
	p.Server = pack.Server{}
	if _, err := run(p, dir); err != nil {
		t.Fatal(err)
	}
	if got := get(t, filepath.Join(GameDir(dir, p), "options.txt")); got != "version:5141\nonboardAccessibility:false\n" {
		t.Errorf("the settings are %q", got)
	}
	if got := get(t, filepath.Join(GameDir(dir, p), "servers.dat")); got != "<missing>" {
		t.Error("a list was made without a server")
	}
}

func TestIntact(t *testing.T) {
	s, dir := newSite(t), newMinecraft(t)
	p := s.pack("1", "0.20.1", map[string]string{"a.jar": "mod a"}, fstest.MapFS{"config/x.toml": {Data: []byte("x")}, "mods/own.jar": {Data: []byte("own")}})
	if Intact(dir, p) {
		t.Fatal("nothing is installed yet")
	}
	if _, err := run(p, dir); err != nil || !Intact(dir, p) {
		t.Fatalf("right after installing: %v", err)
	}
	game := GameDir(dir, p)
	put(t, filepath.Join(game, "config", "x.toml"), "changed in the game")
	put(t, filepath.Join(game, "mods", "extra.jar"), "extra")
	if !Intact(dir, p) {
		t.Error("the friend's own changes count as damage")
	}
	for name, body := range map[string]string{
		filepath.Join(game, "mods", "a.jar"):                                    "",
		filepath.Join(game, "mods", "own.jar"):                                  "x",
		filepath.Join(dir, "versions", "server-modpack", "server-modpack.json"): "{}",
		filepath.Join(dir, "launcher_profiles.json"):                            launcherFile,
	} {
		put(t, name, body)
		if Intact(dir, p) {
			t.Errorf("a changed %s wasn't noticed", filepath.Base(name))
		}
		if _, err := run(p, dir); err != nil || !Intact(dir, p) {
			t.Fatalf("%s wasn't repaired: %v", filepath.Base(name), err)
		}
	}
	os.Remove(filepath.Join(game, "mods", "a.jar"))
	if Intact(dir, p) {
		t.Error("a missing mod wasn't noticed")
	}
}

func TestChoose(t *testing.T) {
	s, dir := newSite(t), newMinecraft(t)
	p := s.pack("1", "0.20.1", nil, nil)
	if _, err := run(p, dir); err != nil {
		t.Fatal(err)
	}
	list := filepath.Join(dir, "launcher_profiles.json")
	put(t, list, strings.ReplaceAll(get(t, list), `"lastUsed": "20`, `"lastUsed": "19`))
	before := get(t, list)
	if err := Choose(p, Options{MinecraftDir: dir, LauncherOpen: func() bool { return true }}); err != nil || get(t, list) != before {
		t.Errorf("it changed the list of an open launcher: %v", err)
	}
	if err := Choose(p, Options{MinecraftDir: dir}); err != nil || !strings.HasPrefix(profiles(t, list)["server-modpack"]["lastUsed"].(string), "20") {
		t.Errorf("Play would start another version: %v", err)
	}
}
