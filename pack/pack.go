// Package pack holds the mod list this installer was built with and checks it.
// The JSON files beside this file are compiled into the installer.
package pack

import (
	"archive/zip"
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

//go:embed modrinth.index.json installer.json fabric-profile.json icon.png all:overrides
var embedded embed.FS

// File is one mod (or other file) the installer downloads.
type File struct {
	Path   string `json:"path"`
	Hashes struct {
		SHA1   string `json:"sha1"`
		SHA512 string `json:"sha512"`
	} `json:"hashes"`
	Env *struct {
		Client string `json:"client"`
		Server string `json:"server"`
	} `json:"env,omitempty"`
	Downloads []string `json:"downloads"`
	FileSize  int64    `json:"fileSize"`
}

// Index is Modrinth's own modpack format, the modrinth.index.json file found
// inside every .mrpack.
type Index struct {
	FormatVersion int               `json:"formatVersion"`
	Game          string            `json:"game"`
	VersionID     string            `json:"versionId"`
	Name          string            `json:"name"`
	Summary       string            `json:"summary,omitempty"`
	Files         []File            `json:"files"`
	Dependencies  map[string]string `json:"dependencies"`
}

// Format goes up when a pack needs something older installers can't do.
const Format = 1

// ErrNewerInstaller means that the pack asks for a newer Format than this one.
var ErrNewerInstaller = errors.New("this mod list needs a newer installer")

// Settings are the few things Modrinth's format has no place for.
type Settings struct {
	// ID names the game folder, the launcher's version and its profile. Never
	// change it once friends have installed the pack, or they get a second copy.
	ID string `json:"id"`
	// MemoryMB is how much memory the game may use. 0 keeps the launcher's own
	// default.
	MemoryMB int `json:"memoryMB"`
	// Needs is the lowest Format that can install this pack.
	Needs int `json:"needs,omitempty"`
	// Updates is where the newest pack is, and Home the page where friends get
	// the installer. Only the ones compiled into the installer are ever used,
	// which is why they may be on any host.
	Updates string `json:"updates,omitempty"`
	Home    string `json:"home,omitempty"`
	// Server is the world that Play goes straight into. Without an address,
	// the game opens on its title screen.
	Server Server `json:"server"`
}

// Server is one line of the multiplayer list.
type Server struct {
	Name    string `json:"name"`
	Address string `json:"address"` // a name or IPv4 address, with an optional port
}

// Pack is a checked mod list, ready to install.
type Pack struct {
	Index
	Settings
	Minecraft     string
	Loader        string
	FabricID      string
	FabricProfile []byte
	Icon          []byte
	Overrides     fs.FS
	ClientFiles   []File
	// Archive is the file this pack was read from, when it came as one.
	Archive []byte
}

// Embedded returns the pack compiled into this installer.
func Embedded() (*Pack, error) { return Load(embedded) }

// maxUnpacked is far above any real pack, which only links to its mods.
const maxUnpacked = 256 << 20

// Open reads and checks a pack that came as one file, a .mrpack.
func Open(archive []byte) (*Pack, error) {
	z, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, err
	}
	var size uint64
	for _, f := range z.File {
		if size += f.UncompressedSize64; f.UncompressedSize64 > maxUnpacked || size > maxUnpacked {
			return nil, errors.New("the pack is too big")
		}
	}
	p, err := Load(z)
	if err != nil {
		return nil, err
	}
	p.Archive = archive
	return p, nil
}

// Load reads and checks a pack folder.
func Load(fsys fs.FS) (*Pack, error) {
	p := &Pack{}
	// The settings come first: a pack made for a newer installer may hold
	// things that this one would call mistakes.
	if err := readJSON(fsys, "installer.json", &p.Settings); err != nil {
		return nil, err
	}
	if p.Needs > Format {
		return nil, ErrNewerInstaller
	}
	if err := readJSON(fsys, "modrinth.index.json", &p.Index); err != nil {
		return nil, err
	}
	var err error
	if p.FabricProfile, err = fs.ReadFile(fsys, "fabric-profile.json"); err != nil {
		return nil, err
	}
	if p.Icon, err = fs.ReadFile(fsys, "icon.png"); err != nil {
		return nil, err
	}
	if p.Overrides, err = fs.Sub(fsys, "overrides"); err != nil {
		return nil, err
	}
	if err := p.check(); err != nil {
		return nil, fmt.Errorf("the mod list has a problem: %w", err)
	}
	return p, nil
}

func readJSON(fsys fs.FS, name string, v any) error {
	b, err := fs.ReadFile(fsys, name)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

var (
	idPattern      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	hostPattern    = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	versionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+_-]*$`)
	sha512Pattern  = regexp.MustCompile(`^[0-9a-f]{128}$`)
)

func (p *Pack) check() error {
	if p.FormatVersion != 1 || p.Game != "minecraft" {
		return errors.New("modrinth.index.json is not a Minecraft modpack in format version 1")
	}
	if strings.TrimSpace(p.Name) == "" || p.VersionID == "" {
		return errors.New("name and versionId must be set")
	}
	if !idPattern.MatchString(p.ID) {
		return errors.New("id in installer.json may only use a-z, 0-9 and hyphens")
	}
	for _, u := range []string{p.Updates, p.Home} {
		if u == "" {
			continue
		}
		if err := checkPage(u); err != nil {
			return err
		}
	}
	if err := p.Server.check(); err != nil {
		return err
	}
	if p.MemoryMB != 0 && (p.MemoryMB < 1024 || p.MemoryMB > 32768) {
		return errors.New("memoryMB must be 0, or between 1024 and 32768")
	}
	for dep, version := range p.Dependencies {
		if dep != "minecraft" && dep != "fabric-loader" {
			return fmt.Errorf("this installer only does Fabric, and the list asks for %s", dep)
		}
		if !versionPattern.MatchString(version) {
			return fmt.Errorf("%s has an odd version %q", dep, version)
		}
	}
	p.Minecraft, p.Loader = p.Dependencies["minecraft"], p.Dependencies["fabric-loader"]
	if p.Minecraft == "" || p.Loader == "" {
		return errors.New("dependencies must name both minecraft and fabric-loader")
	}
	p.FabricID = "fabric-loader-" + p.Loader + "-" + p.Minecraft

	var prof struct{ ID, InheritsFrom, MainClass string }
	if err := json.Unmarshal(p.FabricProfile, &prof); err != nil {
		return fmt.Errorf("fabric-profile.json: %w", err)
	}
	if prof.ID != p.FabricID || prof.InheritsFrom != p.Minecraft || prof.MainClass == "" {
		return fmt.Errorf("fabric-profile.json is for %q, but the mod list needs %q; delete it and run build.sh, which fetches the right one", prof.ID, p.FabricID)
	}

	seen := map[string]bool{}
	for _, f := range p.Files {
		if err := CheckPath(f.Path); err != nil {
			return err
		}
		if key := strings.ToLower(f.Path); seen[key] {
			return fmt.Errorf("%s is listed twice", f.Path)
		} else {
			seen[key] = true
		}
		if !sha512Pattern.MatchString(f.Hashes.SHA512) {
			return fmt.Errorf("%s has no valid sha512", f.Path)
		}
		if f.FileSize <= 0 {
			return fmt.Errorf("%s has no fileSize", f.Path)
		}
		if len(f.Downloads) == 0 {
			return fmt.Errorf("%s has no download address", f.Path)
		}
		for _, d := range f.Downloads {
			if err := CheckURL(d); err != nil {
				return fmt.Errorf("%s: %w", f.Path, err)
			}
		}
		if f.Env != nil && f.Env.Client == "unsupported" {
			continue
		}
		p.ClientFiles = append(p.ClientFiles, f)
	}
	return fs.WalkDir(p.Overrides, ".", func(name string, d fs.DirEntry, err error) error {
		if name == "." && errors.Is(err, fs.ErrNotExist) {
			return nil // a .mrpack with nothing to ship has no such folder
		}
		if err != nil || d.IsDir() || path.Base(name) == ".gitkeep" {
			return err
		}
		if err := CheckPath(name); err != nil {
			return err
		}
		if seen[strings.ToLower(name)] {
			return fmt.Errorf("%s is both downloaded and in overrides", name)
		}
		return nil
	})
}

func (s Server) check() error {
	if s.Address == "" {
		return nil
	}
	host, port, hasPort := strings.Cut(s.Address, ":")
	n, err := strconv.Atoi(port)
	if !hostPattern.MatchString(host) || hasPort && (err != nil || n < 1 || n > 65535) {
		return fmt.Errorf("the server's address %q should look like play.example.com or 203.0.113.5:25565", s.Address)
	}
	if strings.TrimSpace(s.Name) == "" || len(s.Name) > 100 {
		return errors.New("the server needs a name of up to 100 letters")
	}
	for _, r := range s.Name {
		if !unicode.IsPrint(r) || r > 0xFFFF { // the game's own files store the rest differently
			return errors.New("the server's name may only use ordinary letters")
		}
	}
	return nil
}

// LauncherVersion is what the launcher needs to know to start this pack: the
// Fabric profile under the pack's own name, set to join the server.
func (p *Pack) LauncherVersion() ([]byte, error) {
	version := map[string]json.RawMessage{}
	if err := json.Unmarshal(p.FabricProfile, &version); err != nil {
		return nil, err
	}
	arguments := map[string]json.RawMessage{}
	if raw := version["arguments"]; raw != nil {
		if err := json.Unmarshal(raw, &arguments); err != nil {
			return nil, err
		}
	}
	game := []any{}
	if raw := arguments["game"]; raw != nil {
		if err := json.Unmarshal(raw, &game); err != nil {
			return nil, err
		}
	}
	if p.Server.Address != "" {
		// The launcher adds its own Quick Play argument when someone starts one
		// of their worlds from its list. Two of them would stop the game, so
		// this one steps aside then. The last rule that fits decides.
		rules := []any{map[string]any{"action": "allow"}}
		for _, kind := range []string{"singleplayer", "multiplayer", "realms"} {
			rules = append(rules, map[string]any{"action": "disallow", "features": map[string]bool{"is_quick_play_" + kind: true}})
		}
		game = append(game, map[string]any{"rules": rules, "value": []string{"--quickPlayMultiplayer", p.Server.Address}})
	}
	set := func(m map[string]json.RawMessage, key string, v any) error {
		b, err := json.Marshal(v)
		m[key] = b
		return err
	}
	if err := errors.Join(set(arguments, "game", game), set(version, "arguments", arguments), set(version, "id", p.ID)); err != nil {
		return nil, err
	}
	return json.MarshalIndent(version, "", "  ")
}

// CheckPath refuses any path that could land outside the pack's own folder, or
// that Windows can't store.
func CheckPath(p string) error {
	if p == "" || path.Clean(p) != p || path.IsAbs(p) || !fs.ValidPath(p) || strings.ContainsAny(p, "\\:*?\"<>|\x00") {
		return fmt.Errorf("unsafe file path %q", p)
	}
	for _, part := range strings.Split(p, "/") {
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || strings.EqualFold(part, ".installer") {
			return fmt.Errorf("unsafe file path %q", p)
		}
	}
	return nil
}

func checkPage(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if u.Scheme != downloadScheme || u.Hostname() == "" || u.User != nil {
		return fmt.Errorf("updates and home in installer.json need an https address, not %q", raw)
	}
	return nil
}

// CheckURL only lets downloads come from the hosts Modrinth's format allows.
func CheckURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if u.Scheme != downloadScheme || !allowedHosts[u.Hostname()] {
		return fmt.Errorf("downloads from %q are not allowed", u.Host)
	}
	return nil
}
