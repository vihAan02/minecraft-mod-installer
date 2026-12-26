package install

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"modpackinstaller/pack"
)

const launcherFile = `{
  "clientToken": "keep-me",
  "launcherVersion": {"format": 21, "name": "", "profilesFormat": 2},
  "profiles": {
    "aaa": {"name": "My survival <world>", "type": "custom", "lastVersionId": "1.21.1", "gameDir": "C:\\games\\mine", "javaArgs": "-Xmx3G", "somethingNew": [1, 2.50, 12345678901234567890]},
    "bbb": {"name": "", "type": "latest-release", "lastVersionId": "latest-release"}
  },
  "settings": {"keepLauncherOpen": true, "soundOn": false},
  "version": 3
}`

type site struct {
	*httptest.Server
	files map[string]string
	hits  atomic.Int64
	hook  func(w http.ResponseWriter, r *http.Request) bool
}

func newSite(t *testing.T) *site {
	s := &site{files: map[string]string{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.hits.Add(1)
		if s.hook != nil && s.hook(w, r) {
			return
		}
		body, ok := s.files[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, body)
	}))
	t.Cleanup(s.Close)
	retryPause = time.Millisecond
	return s
}

func (s *site) pack(version, loader string, mods map[string]string, overrides fstest.MapFS) *pack.Pack {
	p := &pack.Pack{Minecraft: "26.4.1", Loader: loader, FabricID: "fabric-loader-" + loader + "-26.4.1", Icon: []byte("png"), Overrides: overrides}
	p.Name, p.VersionID, p.ID = "Server Modpack", version, "server-modpack"
	p.FabricProfile = []byte(`{"id":"` + p.FabricID + `","inheritsFrom":"26.4.1"}`)
	p.Server = pack.Server{Name: "w27-smp", Address: "203.0.113.5:25565"}
	if overrides == nil {
		p.Overrides = fstest.MapFS{}
	}
	for name, body := range mods {
		s.files[name] = body
		f := pack.File{Path: "mods/" + name, Downloads: []string{s.URL + "/" + name}, FileSize: int64(len(body))}
		f.Hashes.SHA512 = hashBytes([]byte(body))
		p.ClientFiles = append(p.ClientFiles, f)
	}
	return p
}

func newMinecraft(t *testing.T) string {
	dir := filepath.Join(t.TempDir(), "Application Support", "minecraft")
	put(t, filepath.Join(dir, "launcher_profiles.json"), launcherFile)
	put(t, filepath.Join(dir, "launcher_profiles_microsoft_store.json"), launcherFile)
	put(t, filepath.Join(dir, "mods", "friends-own.jar"), "own mod")
	put(t, filepath.Join(dir, "saves", "World", "level.dat"), "world")
	return dir
}

func put(t *testing.T, name, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if errors.Is(err, os.ErrNotExist) {
		return "<missing>"
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	filepath.Walk(dir, func(name string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			rel, _ := filepath.Rel(dir, name)
			files[filepath.ToSlash(rel)] = get(t, name)
		}
		return err
	})
	return files
}

func run(p *pack.Pack, dir string) (Result, error) {
	return Run(context.Background(), p, Options{MinecraftDir: dir})
}

func wantProblem(t *testing.T, err error, title string) {
	t.Helper()
	var p *Problem
	if !errors.As(err, &p) || p.Title != title {
		t.Fatalf("got %v, want the problem %q", err, title)
	}
}

func profiles(t *testing.T, file string) map[string]map[string]any {
	t.Helper()
	var root struct{ Profiles map[string]map[string]any }
	if err := json.Unmarshal([]byte(get(t, file)), &root); err != nil {
		t.Fatal(err)
	}
	return root.Profiles
}

func TestFirstInstall(t *testing.T) {
	s, dir := newSite(t), newMinecraft(t)
	p := s.pack("1", "0.20.1", map[string]string{"a.jar": "mod a", "b+1.jar": "mod b"}, fstest.MapFS{"config/x.toml": {Data: []byte("x=1")}})
	res, err := run(p, dir)
	if err != nil {
		t.Fatal(err)
	}
	game := filepath.Join(dir, "modpacks", "server-modpack")
	if res.Downloaded != 2 || res.GameDir != game {
		t.Fatalf("unexpected result %+v", res)
	}
	for name, want := range map[string]string{
		filepath.Join(game, "mods", "a.jar"):                                               "mod a",
		filepath.Join(game, "mods", "b+1.jar"):                                             "mod b",
		filepath.Join(game, "config", "x.toml"):                                            "x=1",
		filepath.Join(dir, "mods", "friends-own.jar"):                                      "own mod",
		filepath.Join(dir, "saves", "World", "level.dat"):                                  "world",
		filepath.Join(dir, "launcher_profiles.json.before-server-modpack"):                 launcherFile,
		filepath.Join(dir, "launcher_profiles_microsoft_store.json.before-server-modpack"): launcherFile,
	} {
		if got := get(t, name); got != want {
			t.Errorf("%s holds %q, want %q", name, got, want)
		}
	}
	var version struct{ ID, InheritsFrom string }
	json.Unmarshal([]byte(get(t, filepath.Join(dir, "versions", "server-modpack", "server-modpack.json"))), &version)
	if version.ID != "server-modpack" || version.InheritsFrom != "26.4.1" {
		t.Errorf("the launcher got the version %+v", version)
	}
	for _, name := range profileFileNames {
		text := get(t, filepath.Join(dir, name))
		for _, keep := range []string{`"clientToken": "keep-me"`, `My survival <world>`, `12345678901234567890`, `2.50`, `"keepLauncherOpen": true`, `C:\\games\\mine`} {
			if !strings.Contains(text, keep) {
				t.Errorf("%s lost %s", name, keep)
			}
		}
		all := profiles(t, filepath.Join(dir, name))
		ours := all["server-modpack"]
		if len(all) != 3 || ours["lastVersionId"] != "server-modpack" || ours["gameDir"] != game || ours["name"] != "Server Modpack" || ours["type"] != "custom" {
			t.Errorf("%s has the wrong profile: %v", name, ours)
		}
	}
	left, _ := filepath.Glob(filepath.Join(game, ".installer", "download-*"))
	if len(left) != 0 {
		t.Errorf("downloads were left behind: %v", left)
	}
	if InstalledVersion(dir, p) != "1" {
		t.Error("the installed version was not remembered")
	}
}

func TestSecondRunRepairs(t *testing.T) {
	s, dir := newSite(t), newMinecraft(t)
	p := s.pack("1", "0.20.1", map[string]string{"a.jar": "mod a", "b.jar": "mod b"}, nil)
	if _, err := run(p, dir); err != nil {
		t.Fatal(err)
	}
	s.hits.Store(0)
	if res, err := run(p, dir); err != nil || res.Downloaded != 0 || res.Kept != 2 || s.hits.Load() != 0 {
		t.Fatalf("a second run should change nothing: %+v %v", res, err)
	}
	broken := filepath.Join(GameDir(dir, p), "mods", "a.jar")
	put(t, broken, "damaged")
	if res, err := run(p, dir); err != nil || res.Downloaded != 1 || get(t, broken) != "mod a" {
		t.Fatalf("a damaged mod was not repaired: %+v %v", res, err)
	}
}

func TestUpdateKeepsWhatTheFriendAdded(t *testing.T) {
	s, dir := newSite(t), newMinecraft(t)
	old := s.pack("1", "0.20.1", map[string]string{"stays.jar": "same", "Old-1.jar": "old", "dropped.jar": "gone soon"},
		fstest.MapFS{"config/edited.toml": {Data: []byte("v1")}, "config/untouched.toml": {Data: []byte("v1")}, "config/dropped.toml": {Data: []byte("v1")}})
	if _, err := run(old, dir); err != nil {
		t.Fatal(err)
	}
	game := GameDir(dir, old)
	put(t, filepath.Join(game, "mods", "friend-extra.jar"), "extra")
	put(t, filepath.Join(game, "saves", "New World", "level.dat"), "world 2")
	put(t, filepath.Join(game, "config", "edited.toml"), "mine")
	list := filepath.Join(dir, "launcher_profiles.json")
	put(t, list, strings.Replace(get(t, list), `"type": "custom"`, `"type": "custom", "javaArgs": "-Xmx6G"`, 2))
	before := profiles(t, list)["server-modpack"]
	if before["javaArgs"] == nil {
		t.Skip("the test could not edit the right profile")
	}

	next := s.pack("2", "0.21.0", map[string]string{"stays.jar": "same", "old-1.jar": "new", "added.jar": "added"},
		fstest.MapFS{"config/edited.toml": {Data: []byte("v2")}, "config/untouched.toml": {Data: []byte("v2")}})
	res, err := run(next, dir)
	if err != nil {
		t.Fatal(err)
	}
	if res.Kept != 1 || res.Downloaded != 2 {
		t.Errorf("unexpected result %+v", res)
	}
	want := map[string]string{
		"mods/stays.jar": "same", "mods/added.jar": "added", "mods/dropped.jar": "<missing>", "mods/friend-extra.jar": "extra",
		"mods/old-1.jar": "new", "saves/New World/level.dat": "world 2", "config/edited.toml": "mine", "config/untouched.toml": "v2", "config/dropped.toml": "<missing>",
	}
	for name, body := range want {
		if got := get(t, filepath.Join(game, name)); got != body {
			t.Errorf("%s holds %q, want %q", name, got, body)
		}
	}
	after := profiles(t, list)["server-modpack"]
	if after["javaArgs"] != "-Xmx6G" || after["created"] != before["created"] || after["lastVersionId"] != "server-modpack" {
		t.Errorf("the profile was not updated properly: %v", after)
	}
	if get(t, list+".before-server-modpack") != launcherFile {
		t.Error("the first backup was overwritten")
	}
}

func TestStopsBeforeTouchingAnything(t *testing.T) {
	s := newSite(t)
	p := s.pack("1", "0.20.1", map[string]string{"a.jar": "mod a"}, nil)
	t.Run("launcher open", func(t *testing.T) {
		dir := newMinecraft(t)
		before := snapshot(t, dir)
		_, err := Run(context.Background(), p, Options{MinecraftDir: dir, LauncherOpen: func() bool { return true }})
		wantProblem(t, err, "Close the Minecraft Launcher first")
		if fmt.Sprint(before) != fmt.Sprint(snapshot(t, dir)) {
			t.Error("files changed")
		}
	})
	t.Run("never used", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "minecraft")
		_, err := run(p, dir)
		wantProblem(t, err, "Open the Minecraft Launcher once first")
		if _, err := os.Stat(dir); err == nil {
			t.Error("a Minecraft folder was made")
		}
	})
}

func TestBadDownloadsLeaveTheOldPackWorking(t *testing.T) {
	cases := map[string]struct {
		title string
		hook  func(w http.ResponseWriter, r *http.Request) bool
	}{
		"wrong content": {"A mod didn't download correctly", func(w http.ResponseWriter, r *http.Request) bool { fmt.Fprint(w, "wrg b"); return true }},
		"too long":      {"A mod didn't download correctly", func(w http.ResponseWriter, r *http.Request) bool { fmt.Fprint(w, "mod b and more"); return true }},
		"taken down":    {"A mod is no longer available", func(w http.ResponseWriter, r *http.Request) bool { http.NotFound(w, r); return true }},
		"server error":  {"Couldn't reach the mod downloads", func(w http.ResponseWriter, r *http.Request) bool { http.Error(w, "", 503); return true }},
		"cut off": {"Couldn't reach the mod downloads", func(w http.ResponseWriter, r *http.Request) bool {
			w.Header().Set("Content-Length", "5")
			fmt.Fprint(w, "mo")
			return true
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s, dir := newSite(t), newMinecraft(t)
			if _, err := run(s.pack("1", "0.20.1", map[string]string{"a.jar": "mod a"}, nil), dir); err != nil {
				t.Fatal(err)
			}
			before := snapshot(t, dir)
			s.hook = c.hook
			_, err := run(s.pack("2", "0.20.1", map[string]string{"b.jar": "mod b"}, nil), dir)
			wantProblem(t, err, c.title)
			if fmt.Sprint(before) != fmt.Sprint(snapshot(t, dir)) {
				t.Error("files changed")
			}
		})
	}
	t.Run("no connection", func(t *testing.T) {
		s, dir := newSite(t), newMinecraft(t)
		p := s.pack("1", "0.20.1", map[string]string{"a.jar": "mod a"}, nil)
		s.Close()
		_, err := run(p, dir)
		wantProblem(t, err, "Couldn't reach the mod downloads")
	})
}

func TestRetriesAShortOutage(t *testing.T) {
	s, dir := newSite(t), newMinecraft(t)
	p := s.pack("1", "0.20.1", map[string]string{"a.jar": "mod a"}, nil)
	var n atomic.Int64
	s.hook = func(w http.ResponseWriter, r *http.Request) bool {
		if n.Add(1) < 3 {
			http.Error(w, "", 502)
			return true
		}
		return false
	}
	if res, err := run(p, dir); err != nil || res.Downloaded != 1 {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestClosingTheWindowMidway(t *testing.T) {
	s, dir := newSite(t), newMinecraft(t)
	p := s.pack("1", "0.20.1", map[string]string{"a.jar": "mod a", "b.jar": "mod b"}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	var open atomic.Bool
	s.hook = func(w http.ResponseWriter, r *http.Request) bool {
		if open.Load() {
			return false
		}
		cancel()
		<-r.Context().Done()
		return true
	}
	if _, err := Run(ctx, p, Options{MinecraftDir: dir}); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	if get(t, filepath.Join(dir, "launcher_profiles.json")) != launcherFile {
		t.Error("the launcher's list changed")
	}
	open.Store(true)
	if _, err := run(p, dir); err != nil {
		t.Fatalf("the next run failed: %v", err)
	}
}

func TestBrokenProfileListIsLeftAlone(t *testing.T) {
	s, dir := newSite(t), newMinecraft(t)
	list := filepath.Join(dir, "launcher_profiles.json")
	put(t, list, `{"profiles": {`)
	_, err := run(s.pack("1", "0.20.1", map[string]string{"a.jar": "mod a"}, nil), dir)
	wantProblem(t, err, "The launcher's profile list can't be read")
	if get(t, list) != `{"profiles": {` {
		t.Error("the broken list was overwritten")
	}
}
