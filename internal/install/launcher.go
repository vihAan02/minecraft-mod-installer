package install

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"modpackinstaller/pack"
)

// The launcher from minecraft.net and the one from the Microsoft Store keep
// separate profile lists in the same folder. A computer can have both.
var profileFileNames = []string{"launcher_profiles.json", "launcher_profiles_microsoft_store.json"}

func findProfileFiles(minecraftDir string) ([]string, error) {
	var found []string
	for _, name := range profileFileNames {
		file := filepath.Join(minecraftDir, name)
		if _, err := os.Stat(file); err == nil {
			found = append(found, file)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, explain(err)
		}
	}
	if len(found) == 0 {
		return nil, problem(nil, "Open the Minecraft Launcher once first",
			"It hasn't been used on this computer yet. Open it, sign in, then quit it and press Try again. If you don't have it, get it from minecraft.net.")
	}
	return found, nil
}

// addProfile adds the pack to one of the launcher's profile lists. Everything
// else in the file is carried over untouched, and a copy of the original is
// kept beside it.
func addProfile(file string, p *pack.Pack, gameDir string, now time.Time) error {
	original, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	unreadable := func(err error) error {
		return problem(err, "The launcher's profile list can't be read",
			"Open the Minecraft Launcher once so it can repair the list, quit it, then press Try again.")
	}
	root := map[string]json.RawMessage{}
	if err := json.Unmarshal(bytes.TrimPrefix(original, []byte("\xef\xbb\xbf")), &root); err != nil {
		return unreadable(err)
	}
	profiles := map[string]json.RawMessage{}
	if raw := root["profiles"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &profiles); err != nil {
			return unreadable(err)
		}
	}
	if profiles == nil {
		profiles = map[string]json.RawMessage{}
	}

	// On an update, keep whatever the friend set on the profile, such as its
	// memory or window size.
	profile := map[string]json.RawMessage{}
	if raw := profiles[p.ID]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &profile); err != nil || profile == nil {
			profile = map[string]json.RawMessage{}
		}
	}
	set := func(key string, value any) {
		raw, _ := json.Marshal(value)
		profile[key] = raw
	}
	stamp := now.UTC().Format("2006-01-02T15:04:05.000Z")
	if len(profile) == 0 {
		set("created", stamp)
		set("type", "custom")
		set("icon", "data:image/png;base64,"+base64.StdEncoding.EncodeToString(p.Icon))
		if p.MemoryMB > 0 {
			set("javaArgs", fmt.Sprintf("-Xmx%dM", p.MemoryMB))
		}
	}
	set("name", p.Name)
	set("lastUsed", stamp)
	set("lastVersionId", p.ID)
	set("gameDir", gameDir)

	raw, err := marshal(profile)
	if err != nil {
		return err
	}
	profiles[p.ID] = raw
	if root["profiles"], err = marshal(profiles); err != nil {
		return err
	}
	updated, err := marshal(root)
	if err != nil {
		return err
	}

	backup := file + ".before-" + p.ID
	if _, err := os.Stat(backup); errors.Is(err, fs.ErrNotExist) {
		if err := writeFileAtomic(backup, original, 0o644); err != nil {
			return err
		}
	}
	return writeFileAtomic(file, updated, 0o644)
}

// Choose makes the pack the one that the launcher's Play button starts, the
// next time the launcher opens. An open launcher would undo it.
func Choose(p *pack.Pack, opt Options) error {
	if opt.LauncherOpen != nil && opt.LauncherOpen() {
		return nil
	}
	files, err := findProfileFiles(opt.MinecraftDir)
	for _, file := range files {
		err = errors.Join(err, addProfile(file, p, GameDir(opt.MinecraftDir, p), time.Now()))
	}
	return err
}

// hasProfile says whether a profile list has the pack in it and starts it.
func hasProfile(file string, p *pack.Pack, gameDir string) bool {
	b, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	var root struct {
		Profiles map[string]struct{ LastVersionID, GameDir string }
	}
	if json.Unmarshal(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), &root) != nil {
		return false
	}
	ours := root.Profiles[p.ID]
	return ours.LastVersionID == p.ID && ours.GameDir == gameDir
}

func marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(buf.Bytes()), nil
}
