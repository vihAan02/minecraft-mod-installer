package ui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"modpackinstaller/internal/install"
	"modpackinstaller/internal/source"
	"modpackinstaller/pack"
)

func testPack(version string) *pack.Pack {
	p := &pack.Pack{Minecraft: "26.4.1", FabricID: "fabric-loader-0.20.1-26.4.1", FabricProfile: []byte("{}"), Overrides: fstest.MapFS{"mods/a.jar": {Data: []byte("a")}}}
	p.Name, p.ID, p.VersionID, p.Home = "w27-smp", "w27-smp", version, "https://github.com/x/y"
	return p
}

type screen struct {
	*Controller
	t       *testing.T
	changed chan struct{}
	quit    bool
	opened  []string
	broken  bool // nothing can be opened
}

func open(t *testing.T, dir string, found source.Found) *screen {
	s := &screen{t: t, changed: make(chan struct{}, 1000)}
	note := func(what string) error {
		if s.broken {
			return errors.New("no")
		}
		s.opened = append(s.opened, what)
		return nil
	}
	s.Controller = New(testPack("1"), Options{
		Install:      install.Options{MinecraftDir: dir},
		Newest:       func(context.Context) source.Found { return found },
		OpenLauncher: func() error { return note("launcher") },
		OpenPage:     note,
	}, func() { s.changed <- struct{}{} }, func() { s.quit = true })
	if first := s.State(); !first.Busy || first.Headline != "Checking for updates" {
		t.Errorf("before looking it shows %+v", first)
	}
	s.Start()
	return s
}

// settled waits until the button can be pressed again.
func (s *screen) settled() State {
	s.t.Helper()
	for {
		select {
		case <-s.changed:
			if now := s.State(); !now.Busy {
				return now
			}
		case <-time.After(5 * time.Second):
			s.t.Fatalf("it never finished: %+v", s.State())
		}
	}
}

func TestFromInstallToPlay(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir, source.Found{Pack: testPack("9"), Fresh: true})
	if now := s.settled(); now.Button != "Install" {
		t.Fatalf("first run shows %+v", now)
	}
	s.Press()
	if now := s.settled(); !now.Failed || now.Button != "Try again" {
		t.Fatalf("with no launcher it shows %+v", now)
	}
	os.WriteFile(filepath.Join(dir, "launcher_profiles.json"), []byte("{}"), 0o644)
	s.Press()
	if now := s.settled(); !now.Done || now.Failed || now.Button != launcherButton || now.Percent != 100 {
		t.Fatalf("after installing it shows %+v", now)
	}
	if s.Press(); !s.quit || strings.Join(s.opened, " ") != "launcher" {
		t.Fatalf("the launcher didn't open: %+v", s)
	}
}

func TestWhatASavedInstallerOffers(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "launcher_profiles.json"), []byte("{}"), 0o644)
	if _, err := install.Run(context.Background(), testPack("9"), install.Options{MinecraftDir: dir}); err != nil {
		t.Fatal(err)
	}
	// The page to open is the one compiled in, whatever a downloaded pack says.
	elsewhere := testPack("1")
	elsewhere.Home = "https://elsewhere.example.com"
	for name, c := range map[string]struct {
		found            source.Found
		headline, button string
	}{
		"nothing new":       {source.Found{Pack: testPack("9"), Fresh: true}, "You're up to date", launcherButton},
		"an update":         {source.Found{Pack: testPack("10"), Fresh: true}, "An update is ready", "Update"},
		"taken back":        {source.Found{Pack: testPack("8"), Fresh: true}, "An update is ready", "Update"},
		"offline":           {source.Found{Pack: testPack("9")}, "Ready to play", launcherButton},
		"offline, older":    {source.Found{Pack: testPack("2")}, "Updates can't be checked", "Try again"},
		"another installer": {source.Found{Pack: elsewhere, NeedsNewer: true}, "Get the new installer", "Open the download page"},
	} {
		s := open(t, dir, c.found)
		if now := s.settled(); now.Headline != c.headline || now.Button != c.button || now.Failed {
			t.Errorf("%s: it shows %+v", name, now)
		}
		if c.found.NeedsNewer {
			if s.Press(); !s.quit || strings.Join(s.opened, " ") != "https://github.com/x/y" {
				t.Errorf("the page didn't open: %v", s.opened)
			}
		}
	}

	s := open(t, dir, source.Found{Pack: testPack("9"), Fresh: true})
	s.settled()
	s.broken = true
	s.Press()
	if now := s.settled(); now.Button != "Close" || s.quit || !strings.Contains(now.Message, `"w27-smp"`) {
		t.Errorf("with no way to open the launcher it shows %+v", now)
	}
	if s.Press(); !s.quit {
		t.Error("Close did not close the window")
	}

	os.Remove(filepath.Join(install.GameDir(dir, testPack("9")), "mods", "a.jar"))
	s = open(t, dir, source.Found{Pack: testPack("9"), Fresh: true})
	if now := s.settled(); now.Button != "Repair" {
		t.Fatalf("with a missing mod it shows %+v", now)
	}
	s.Press()
	if now := s.settled(); !now.Done {
		t.Errorf("after the repair it shows %+v", now)
	}
}

func TestPercent(t *testing.T) {
	c := New(testPack("1"), Options{}, func() {}, func() {})
	c.progress(install.Progress{Text: "a", Done: 3, Total: 4})
	if got := c.State().Percent; got != 75 {
		t.Errorf("got %d", got)
	}
	c.progress(install.Progress{Text: "b"})
	if got := c.State().Percent; got != -1 {
		t.Errorf("got %d", got)
	}
}

func TestPlain(t *testing.T) {
	for name, want := range map[string]bool{"w27-smp": true, "Café – “ours”…": true, "世界": false, "сервер": false} {
		if (State{Name: name, Message: "Press Play."}).Plain() != want {
			t.Errorf("%q: want %v", name, want)
		}
	}
}

// Missing settings get one more try, and then the friend can play anyway.
func TestSettingsThatWereLeft(t *testing.T) {
	c := New(testPack("1"), Options{}, func() {}, func() {})
	c.finish(install.Result{Unsettled: 2}, nil)
	if now := c.State(); now.Button != "Try again" || now.Done || now.Failed || now.Busy {
		t.Errorf("after the first try it shows %+v", now)
	} else if len(now.Message) > 185 {
		t.Errorf("%d letters are more than the window has room for", len(now.Message))
	}
	c.finish(install.Result{Unsettled: 2}, nil)
	if now := c.State(); now.Button != launcherButton || !now.Done || len(now.Message) > 185 {
		t.Errorf("after the second try it shows %+v", now)
	}
}

// Whoever closes the window on that screen gets the same offer next time, until
// they have played.
func TestSettingsThatWereLeftLastTime(t *testing.T) {
	dir, p := t.TempDir(), testPack("9")
	os.WriteFile(filepath.Join(dir, "launcher_profiles.json"), []byte("{}"), 0o644)
	if _, err := install.Run(context.Background(), p, install.Options{MinecraftDir: dir}); err != nil {
		t.Fatal(err)
	}
	game := install.GameDir(dir, p)
	state := filepath.Join(game, ".installer", "state.json")
	leave := func() {
		var s map[string]any
		b, _ := os.ReadFile(state)
		if err := json.Unmarshal(b, &s); err != nil {
			t.Fatal(err)
		}
		s["retry"] = []string{"one.json"}
		b, _ = json.Marshal(s)
		os.WriteFile(state, b, 0o644)
	}
	leave()
	s := open(t, dir, source.Found{Pack: p, Fresh: true})
	if now := s.settled(); now.Headline != "Some settings are missing" || now.Button != "Try again" {
		t.Fatalf("opened again it shows %+v", now)
	}
	s.Press()
	if now := s.settled(); !now.Done {
		t.Fatalf("after the try it shows %+v", now)
	}
	leave()
	log, later := filepath.Join(game, "logs", "latest.log"), time.Now().Add(time.Minute)
	os.MkdirAll(filepath.Dir(log), 0o755)
	os.WriteFile(log, nil, 0o644)
	if err := os.Chtimes(log, later, later); err != nil {
		t.Fatal(err)
	}
	if now := open(t, dir, source.Found{Pack: p, Fresh: true}).settled(); now.Headline != "You're up to date" {
		t.Errorf("after playing it shows %+v", now)
	}
}
