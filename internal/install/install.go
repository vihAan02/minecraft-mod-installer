// Package install puts Fabric and the pack's mods into the official Minecraft
// Launcher as a profile of its own.
package install

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"modpackinstaller/pack"
)

// Options are the things tests need to replace.
type Options struct {
	MinecraftDir string
	LauncherOpen func() bool
	Client       *http.Client
	OnProgress   func(Progress)
}

// Progress describes what is happening right now.
type Progress struct {
	Text  string
	Done  int64
	Total int64
}

// Result is what a finished install did.
type Result struct {
	GameDir    string
	Downloaded int
	Kept       int
	Removed    int
	Settings   int // files and folders of mod settings from the usual game
	Unsettled  int // the ones that couldn't be read or copied
}

// GameDir is the pack's own folder, away from the friend's worlds and mods.
func GameDir(minecraftDir string, p *pack.Pack) string {
	return filepath.Join(minecraftDir, "modpacks", p.ID)
}

// state remembers which files the installer put there, so a later run removes
// only those and never something the friend added.
type state struct {
	Version string            `json:"version"`
	Files   map[string]string `json:"files"`
	Server  string            `json:"server,omitempty"` // the address in the multiplayer list
	Mods    []string          `json:"mods"`             // the ids of mods whose settings were brought over, if there were any
	Retry   []string          `json:"retry,omitempty"`  // settings to try once more, as long as the game hasn't started
}

func statePath(gameDir string) string { return filepath.Join(gameDir, ".installer", "state.json") }

func readState(gameDir string) state {
	var s state
	if b, err := os.ReadFile(statePath(gameDir)); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	if s.Files == nil {
		s.Files = map[string]string{}
	}
	return s
}

func (s state) write(gameDir string) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(statePath(gameDir), b, 0o644)
}

// keptPack is the pack as it was downloaded, so that a repair works while the
// place it came from can't be reached.
func keptPack(gameDir string) string { return filepath.Join(gameDir, ".installer", "pack.mrpack") }

// KeptPack returns that file, or nil.
func KeptPack(minecraftDir string, p *pack.Pack) []byte {
	b, _ := os.ReadFile(keptPack(GameDir(minecraftDir, p)))
	return b
}

// InstalledVersion is the pack version already on this computer, or "".
func InstalledVersion(minecraftDir string, p *pack.Pack) string {
	return readState(GameDir(minecraftDir, p)).Version
}

// Unsettled says whether there are settings that another run could still bring.
func Unsettled(minecraftDir string, p *pack.Pack) bool {
	gameDir := GameDir(minecraftDir, p)
	return len(readState(gameDir).Retry) > 0 && !playedSince(gameDir)
}

// Intact says whether everything this pack needs is in place, so that nobody
// is asked to repair something that works.
func Intact(minecraftDir string, p *pack.Pack) bool {
	gameDir := GameDir(minecraftDir, p)
	installed := readState(gameDir)
	if installed.Version != p.VersionID {
		return false
	}
	overrides, err := readOverrides(p.Overrides)
	if err != nil {
		return false
	}
	for name := range overrides {
		// Settings files belong to the friend once they are there.
		file := filepath.Join(gameDir, filepath.FromSlash(name))
		if strings.HasPrefix(name, "mods/") && !hashMatches(file, installed.Files[name]) {
			return false
		}
	}
	for _, f := range p.ClientFiles {
		if !hashMatches(filepath.Join(gameDir, filepath.FromSlash(f.Path)), f.Hashes.SHA512) {
			return false
		}
	}
	version, err := p.LauncherVersion()
	if err != nil {
		return false
	}
	if there, err := os.ReadFile(versionFile(minecraftDir, p)); err != nil || !bytes.Equal(there, version) {
		return false
	}
	profileFiles, err := findProfileFiles(minecraftDir)
	if err != nil {
		return false
	}
	for _, file := range profileFiles {
		if !hasProfile(file, p, gameDir) {
			return false
		}
	}
	return true
}

func versionFile(minecraftDir string, p *pack.Pack) string {
	return filepath.Join(minecraftDir, "versions", p.ID, p.ID+".json")
}

// addVersion gives the launcher a version named after the pack. The launcher
// keeps its own copy of the game beside it and doesn't replace that when the
// version changes, so a changed version starts without one.
func addVersion(minecraftDir string, p *pack.Pack) error {
	body, err := p.LauncherVersion()
	if err != nil {
		return err
	}
	file := versionFile(minecraftDir, p)
	if there, err := os.ReadFile(file); err == nil && bytes.Equal(there, body) {
		return nil
	}
	if err := os.Remove(strings.TrimSuffix(file, ".json") + ".jar"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return writeFileAtomic(file, body, 0o644)
}

// Run installs or updates the pack. Nothing in the game folder changes until
// every download has arrived and been checked.
func Run(ctx context.Context, p *pack.Pack, opt Options) (Result, error) {
	report := func(text string, done, total int64) {
		if opt.OnProgress != nil {
			opt.OnProgress(Progress{text, done, total})
		}
	}
	res := Result{GameDir: GameDir(opt.MinecraftDir, p)}

	report("Checking the Minecraft Launcher", 0, 0)
	if opt.LauncherOpen != nil && opt.LauncherOpen() {
		return res, problem(nil, "Close the Minecraft Launcher first",
			"It is open right now, and it would undo part of the install. Quit it, then press Try again.")
	}
	profileFiles, err := findProfileFiles(opt.MinecraftDir)
	if err != nil {
		return res, err
	}

	old := readState(res.GameDir)
	if err := os.MkdirAll(filepath.Dir(statePath(res.GameDir)), 0o755); err != nil {
		return res, explain(err)
	}
	staging, err := os.MkdirTemp(filepath.Dir(statePath(res.GameDir)), "download-")
	if err != nil {
		return res, explain(err)
	}
	defer os.RemoveAll(staging)
	removeOldStaging(filepath.Dir(staging), staging)

	var needed []pack.File
	for _, f := range p.ClientFiles {
		if hashMatches(filepath.Join(res.GameDir, filepath.FromSlash(f.Path)), f.Hashes.SHA512) {
			res.Kept++
			continue
		}
		needed = append(needed, f)
	}
	staged, err := downloadAll(ctx, opt.Client, needed, staging, report)
	if err != nil {
		return res, explain(err)
	}
	if err := ctx.Err(); err != nil {
		return res, err
	}
	res.Downloaded = len(needed)

	overrides, err := readOverrides(p.Overrides)
	if err != nil {
		return res, err
	}
	jars := make([]jarFile, 0, len(p.ClientFiles)+len(overrides))
	for _, f := range p.ClientFiles {
		file := staged[f.Path]
		if file == "" {
			file = filepath.Join(res.GameDir, filepath.FromSlash(f.Path))
		}
		jars = append(jars, jarFile{f.Path, func() ([]byte, error) { return os.ReadFile(file) }})
	}
	for name, body := range overrides {
		if strings.HasPrefix(name, "mods/") {
			jars = append(jars, jarFile{name, func() ([]byte, error) { return body, nil }})
		}
	}
	report("Bringing over your mod settings", 1, 1)
	settings, err := carrySettings(ctx, opt.MinecraftDir, res.GameDir, staging, jars, old)
	if err != nil {
		return res, err
	}
	res.Settings, res.Unsettled = settings.carried, len(settings.left)

	report("Putting the mods in place", 1, 1)
	next := state{Version: p.VersionID, Files: map[string]string{}, Server: p.Server.Address, Mods: settings.mods, Retry: settings.left}
	for _, f := range p.ClientFiles {
		next.Files[f.Path] = f.Hashes.SHA512
	}
	for name, body := range overrides {
		next.Files[name] = hashBytes(body)
	}

	// Until the swap is finished, the state lists both the old and the new
	// files, so a run that is cut short can still be cleaned up by the next one.
	both := state{Version: old.Version, Files: map[string]string{}, Server: old.Server, Mods: settings.mods, Retry: settings.left}
	for name, sum := range next.Files {
		both.Files[name] = sum
	}
	for name, sum := range old.Files {
		both.Files[name] = sum
	}
	if err := both.write(res.GameDir); err != nil {
		return res, explain(err)
	}
	for _, f := range needed {
		if err := moveInto(staged[f.Path], res.GameDir, f.Path); err != nil {
			return res, explain(err)
		}
	}
	for name, body := range overrides {
		if err := writeOverride(res.GameDir, name, body, old.Files[name]); err != nil {
			return res, explain(err)
		}
	}
	// Windows and most Macs treat Mod.jar and mod.jar as the same file.
	wanted := map[string]bool{}
	for name := range next.Files {
		wanted[strings.ToLower(name)] = true
	}
	for name, sum := range old.Files {
		if wanted[strings.ToLower(name)] || pack.CheckPath(name) != nil {
			continue
		}
		removed, err := removeOurs(filepath.Join(res.GameDir, filepath.FromSlash(name)), name, sum)
		if err != nil {
			return res, explain(err)
		}
		if removed {
			res.Removed++
		}
	}

	if err := startOptions(opt.MinecraftDir, res.GameDir); err != nil {
		return res, explain(err)
	}
	if err := addServer(filepath.Join(res.GameDir, "servers.dat"), p.Server, old.Server); err != nil {
		return res, explain(err)
	}
	if len(p.Archive) > 0 {
		if err := writeFileAtomic(keptPack(res.GameDir), p.Archive, 0o644); err != nil {
			return res, explain(err)
		}
	}

	report("Adding "+p.Name+" to the launcher", 1, 1)
	if err := addVersion(opt.MinecraftDir, p); err != nil {
		return res, explain(err)
	}
	for _, name := range profileFiles {
		if err := addProfile(name, p, res.GameDir, time.Now()); err != nil {
			return res, explain(err)
		}
	}
	if err := next.write(res.GameDir); err != nil {
		return res, explain(err)
	}
	return res, nil
}

func removeOldStaging(dir, current string) {
	old, _ := filepath.Glob(filepath.Join(dir, "download-*"))
	for _, d := range old {
		if info, err := os.Stat(d); err == nil && d != current && time.Since(info.ModTime()) > 24*time.Hour {
			os.RemoveAll(d)
		}
	}
}

func moveInto(from, gameDir, name string) error {
	to := filepath.Join(gameDir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	return os.Rename(from, to)
}

func readOverrides(fsys fs.FS) (map[string][]byte, error) {
	files := map[string][]byte{}
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == ".gitkeep" {
			return err
		}
		files[name], err = fs.ReadFile(fsys, name)
		return err
	})
	return files, err
}

// writeOverride leaves a settings file alone once the friend has changed it.
// Mods are always replaced, because a stale one can stop the game starting.
func writeOverride(gameDir, name string, body []byte, ours string) error {
	to := filepath.Join(gameDir, filepath.FromSlash(name))
	if current, err := hashFile(to); err == nil && !strings.HasPrefix(name, "mods/") && current != ours {
		return nil
	}
	return writeFileAtomic(to, body, 0o644)
}

// removeOurs deletes a file from an earlier version of the pack. A settings
// file the friend has edited since stays.
func removeOurs(file, name, sum string) (bool, error) {
	current, err := hashFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if current != sum && !strings.HasPrefix(name, "mods/") {
		return false, nil
	}
	return true, os.Remove(file)
}

func writeFileAtomic(name string, body []byte, mode os.FileMode) error {
	if info, err := os.Stat(name); err == nil {
		mode = info.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(name), ".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(body)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), mode)
	}
	if err != nil {
		return fmt.Errorf("writing %s: %w", filepath.Base(name), err)
	}
	return os.Rename(tmp.Name(), name)
}
