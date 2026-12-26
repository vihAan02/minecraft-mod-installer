// The one command that turns a mod list into both installers.
package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"modpackinstaller/internal/macapp"
	"modpackinstaller/pack"
)

// A variable, so that a test can put a stand-in there.
var fabricMeta = "https://meta.fabricmc.net/v2/versions/loader/%s/%s/profile/json"

// Latest is latest.json, which tells the dashboard what to link to.
type Latest struct {
	Version      string    `json:"version"`
	Minecraft    string    `json:"minecraft"`
	FabricLoader string    `json:"fabricLoader"`
	Mods         int       `json:"mods"`
	BuiltAt      time.Time `json:"builtAt"`
	Windows      Artifact  `json:"windows"`
	Mac          Artifact  `json:"mac"`
	// Pack is what installers that friends already have fetch to update.
	Pack Artifact `json:"pack"`
	// ContentHash covers the mod list and the installer's own code, so a build
	// with nothing new to do can tell.
	ContentHash string `json:"contentHash"`
}

// Artifact is one finished installer.
type Artifact struct {
	File   string `json:"file"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

func main() {
	packDir := flag.String("pack", "pack", "folder that holds modrinth.index.json")
	outDir := flag.String("out", "dist", "folder for the finished installers")
	published := flag.Bool("published", false, "the last build was published, so its latest.json is enough to tell that nothing changed")
	profile := flag.Bool("profile", false, "only put the Fabric profile that fits the list in the pack folder")
	flag.Parse()
	var err error
	if *profile {
		err = useFabricProfile(*packDir, filepath.Join(*outDir, ".fabric"))
	} else {
		err = build(*packDir, *outDir, *published)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Build failed:", err)
		os.Exit(1)
	}
}

func build(packDir, outDir string, published bool) error {
	source, err := moduleDir()
	if err != nil {
		return err
	}
	for _, tool := range macapp.Tools {
		if _, err := exec.LookPath(tool); err != nil {
			return fmt.Errorf("%s is missing; on Ubuntu run: sudo apt-get install -y xorriso hfsprogs", tool)
		}
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	unlock, err := lock(filepath.Join(outDir, ".lock"))
	if err != nil {
		return err
	}
	defer unlock()

	work, err := os.MkdirTemp("", "installer-build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	code := filepath.Join(work, "code")
	for _, dir := range []string{"cmd/installer", "internal", "pack", "assets"} {
		if err := copyTree(filepath.Join(source, dir), filepath.Join(code, dir)); err != nil {
			return err
		}
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		if err := copyFile(filepath.Join(source, name), filepath.Join(code, name)); err != nil {
			return err
		}
	}
	if err := usePack(packDir, filepath.Join(code, "pack")); err != nil {
		return err
	}
	if err := useFabricProfile(filepath.Join(code, "pack"), filepath.Join(outDir, ".fabric")); err != nil {
		return err
	}
	p, err := pack.Load(os.DirFS(filepath.Join(code, "pack")))
	if err != nil {
		return err
	}

	hash, err := contentHash(code)
	if err != nil {
		return err
	}
	var last Latest
	if b, err := os.ReadFile(filepath.Join(outDir, "latest.json")); err == nil {
		if err := json.Unmarshal(b, &last); err != nil {
			return fmt.Errorf("latest.json can't be read: %w", err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if last.ContentHash == hash && (published || last.Windows.isIn(outDir) && last.Mac.isIn(outDir) && last.Pack.isIn(outDir)) {
		fmt.Printf("Nothing has changed. Version %s is still the latest.\n", last.Version)
		return nil
	}
	version, err := nextVersion(p.VersionID, last, hash)
	if err != nil {
		return err
	}
	if err := setVersion(filepath.Join(code, "pack", "modrinth.index.json"), version); err != nil {
		return err
	}

	if p, err = pack.Load(os.DirFS(filepath.Join(code, "pack"))); err != nil {
		return err
	}
	reminder, err := pack.ReminderMod(p)
	if err != nil {
		return err
	}
	if err := writeFile(filepath.Join(code, "pack", "overrides", filepath.FromSlash(pack.ReminderPath)), reminder); err != nil {
		return err
	}

	// The names stay the same in every version, so links to them do too.
	exe, dmg, mrpack := filepath.Join(work, p.ID+"-installer.exe"), filepath.Join(work, p.ID+"-installer.dmg"), filepath.Join(work, p.ID+".mrpack")
	if err := writePack(filepath.Join(code, "pack"), mrpack); err != nil {
		return err
	}
	if err := makeInstallers(code, work, p.Name, p.ID, version, exe, dmg); err != nil {
		return err
	}
	latest := Latest{Version: version, Minecraft: p.Minecraft, FabricLoader: p.Loader, Mods: len(p.ClientFiles), BuiltAt: time.Now().UTC().Truncate(time.Second), ContentHash: hash}
	if latest.Windows, err = publish(exe, outDir); err != nil {
		return err
	}
	if latest.Mac, err = publish(dmg, outDir); err != nil {
		return err
	}
	if latest.Pack, err = publish(mrpack, outDir); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(latest, "", "  ")
	if err := writeAtomic(filepath.Join(outDir, "latest.json"), append(b, '\n')); err != nil {
		return err
	}
	fmt.Printf("Built version %s for Minecraft %s with %d mods:\n", version, p.Minecraft, len(p.ClientFiles))
	for _, a := range []Artifact{latest.Windows, latest.Mac, latest.Pack} {
		fmt.Println(filepath.Join(outDir, a.File))
	}
	return nil
}

// writePack puts the pack in one file, which the installer reads and other
// launchers that know Modrinth's format can open as well.
func writePack(dir, to string) error {
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	add := func(name string) error {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err == nil && name == "installer.json" {
			b, err = forEveryInstaller(b)
		}
		if err != nil {
			return err
		}
		w, err := z.Create(name)
		if err == nil {
			_, err = w.Write(b)
		}
		return err
	}
	for _, name := range []string{"modrinth.index.json", "installer.json", "fabric-profile.json", "icon.png"} {
		if err := add(name); err != nil {
			return err
		}
	}
	err := filepath.WalkDir(filepath.Join(dir, "overrides"), func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == ".gitkeep" {
			return err
		}
		rel, err := filepath.Rel(dir, name)
		if err != nil {
			return err
		}
		return add(filepath.ToSlash(rel))
	})
	if err = errors.Join(err, z.Close()); err != nil {
		return err
	}
	// What was just written has to pass the checks that friends' installers do.
	if _, err := pack.Open(out.Bytes()); err != nil {
		return err
	}
	return os.WriteFile(to, out.Bytes(), 0o644)
}

// forEveryInstaller leaves out the addresses that the first installers refuse
// a pack over. They only know the hosts mods come from, and every installer
// uses the addresses compiled into it anyway.
func forEveryInstaller(settings []byte) ([]byte, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(settings, &m); err != nil {
		return nil, err
	}
	kept := len(m)
	for _, name := range []string{"updates", "home"} {
		var address string
		if json.Unmarshal(m[name], &address) == nil && address != "" && pack.CheckURL(address) != nil {
			delete(m, name)
		}
	}
	if len(m) == kept {
		return settings, nil
	}
	return json.MarshalIndent(m, "", "  ")
}

func moduleDir() (string, error) {
	out, err := exec.Command("go", "env", "GOMOD").Output()
	if err != nil {
		return "", err
	}
	mod := strings.TrimSpace(string(out))
	if filepath.Base(mod) != "go.mod" {
		return "", errors.New("run this with build.sh, or from the installer's own folder")
	}
	return filepath.Dir(mod), nil
}

// usePack replaces the sample list with the one to build. Only the list itself
// has to exist. The other files fall back to the installer's own.
func usePack(from, to string) error {
	if err := copyFile(filepath.Join(from, "modrinth.index.json"), filepath.Join(to, "modrinth.index.json")); err != nil {
		return fmt.Errorf("the mod list can't be read: %w", err)
	}
	for _, name := range []string{"installer.json", "icon.png", "fabric-profile.json"} {
		if err := copyFile(filepath.Join(from, name), filepath.Join(to, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	overrides := filepath.Join(from, "overrides")
	if _, err := os.Stat(overrides); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := os.RemoveAll(filepath.Join(to, "overrides")); err != nil {
		return err
	}
	if err := copyTree(overrides, filepath.Join(to, "overrides")); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(to, "overrides", ".gitkeep"), nil, 0o644)
}

// useFabricProfile makes sure the Fabric profile fits the versions in the
// list, and asks Fabric for the right one when it doesn't.
func useFabricProfile(packDir, cacheDir string) error {
	var index pack.Index
	b, err := os.ReadFile(filepath.Join(packDir, "modrinth.index.json"))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &index); err != nil {
		return fmt.Errorf("modrinth.index.json: %w", err)
	}
	minecraft, loader := index.Dependencies["minecraft"], index.Dependencies["fabric-loader"]
	if ok := regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+_-]*$`).MatchString; !ok(minecraft) || !ok(loader) {
		return errors.New("dependencies must name both minecraft and fabric-loader")
	}
	want := "fabric-loader-" + loader + "-" + minecraft
	fits := func(b []byte) bool {
		var prof struct{ ID, InheritsFrom, MainClass string }
		return json.Unmarshal(b, &prof) == nil && prof.ID == want && prof.InheritsFrom == minecraft && prof.MainClass != ""
	}
	target := filepath.Join(packDir, "fabric-profile.json")
	if b, err := os.ReadFile(target); err == nil && fits(b) {
		return nil
	}
	cached := filepath.Join(cacheDir, want+".json")
	if b, err := os.ReadFile(cached); err == nil && fits(b) {
		return os.WriteFile(target, b, 0o644)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf(fabricMeta, minecraft, loader), nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "fabric-modpack-installer/1.0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("the Fabric profile for %s could not be fetched: %w", want, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK || !fits(body) {
		return fmt.Errorf("Fabric has no profile for Minecraft %s with loader %s (it answered %d)", minecraft, loader, resp.StatusCode)
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return err
	}
	if err := writeAtomic(cached, body); err != nil {
		return err
	}
	return os.WriteFile(target, body, 0o644)
}

func contentHash(dir string) (string, error) {
	sum := sha256.New()
	err := filepath.WalkDir(dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(name, "_test.go") || d.Name() == ".DS_Store" {
			return err
		}
		b, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, name)
		if d.Name() == "modrinth.index.json" || d.Name() == "fabric-profile.json" {
			// The same list counts as the same, however it is laid out. So does
			// a Fabric profile, which has the time it was fetched in it.
			var m map[string]any
			if err := json.Unmarshal(b, &m); err != nil {
				return err
			}
			for _, k := range []string{"versionId", "time", "releaseTime"} {
				delete(m, k)
			}
			// What only the server runs is no reason for friends to update.
			if files, ok := m["files"].([]any); ok {
				m["files"] = slices.DeleteFunc(files, func(f any) bool {
					file, _ := f.(map[string]any)
					env, _ := file["env"].(map[string]any)
					delete(env, "server")
					return env["client"] == "unsupported"
				})
			}
			b, _ = json.Marshal(m)
		}
		fmt.Fprintf(sum, "%s %d\n", filepath.ToSlash(rel), len(b))
		sum.Write(b)
		return nil
	})
	return hex.EncodeToString(sum.Sum(nil)), err
}

func nextVersion(asked string, last Latest, hash string) (string, error) {
	if asked != "auto" {
		if !regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$`).MatchString(asked) {
			return "", fmt.Errorf("versionId %q may only use letters, digits, dots, hyphens and underscores", asked)
		}
		if asked == last.Version && last.ContentHash != hash {
			return "", fmt.Errorf("version %s was already built from a different mod list; change versionId, or set it to \"auto\"", asked)
		}
		return asked, nil
	}
	if last.Version == "" {
		return "1", nil
	}
	n, err := strconv.Atoi(last.Version)
	if err != nil {
		return "", fmt.Errorf("versionId is \"auto\", but the last version, %q, isn't a whole number to count up from", last.Version)
	}
	return strconv.Itoa(n + 1), nil
}

func setVersion(file, version string) error {
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var m map[string]any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if err := d.Decode(&m); err != nil {
		return err
	}
	m["versionId"] = version
	if b, err = json.MarshalIndent(m, "", "  "); err != nil {
		return err
	}
	return os.WriteFile(file, b, 0o644)
}

func safeName(name, fallback string) string {
	s := strings.Trim(regexp.MustCompile(`[^A-Za-z0-9]+`).ReplaceAllString(name, "-"), "-")
	if s == "" {
		return fallback
	}
	return s
}

func makeInstallers(code, work, name, id, version, exe, dmg string) error {
	if err := writeWindowsResources(code, name, version); err != nil {
		return err
	}
	intel, silicon := filepath.Join(work, "intel"), filepath.Join(work, "silicon")
	var wg sync.WaitGroup
	errs := make([]error, 3)
	for i, t := range []struct{ os, arch, flags, to string }{
		{"windows", "amd64", "-s -w -H windowsgui", exe},
		{"darwin", "amd64", "-s -w", intel},
		{"darwin", "arm64", "-s -w", silicon},
	} {
		wg.Go(func() {
			cmd := exec.Command("go", "build", "-trimpath", "-ldflags", t.flags, "-o", t.to, "./cmd/installer")
			cmd.Dir = code
			cmd.Env = append(os.Environ(), "GOOS="+t.os, "GOARCH="+t.arch, "CGO_ENABLED=0")
			if out, err := cmd.CombinedOutput(); err != nil {
				errs[i] = fmt.Errorf("building for %s %s: %w\n%s", t.os, t.arch, err, out)
			}
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return err
	}

	app := macapp.App{Name: "Install " + strings.Map(noSlash, name), Identifier: "local.modpack." + id, Version: version, MinMacOS: "13.0"}
	for _, f := range []string{"pack/icon.png", "assets/icon-256.png"} {
		b, err := os.ReadFile(filepath.Join(code, f))
		if err != nil {
			return err
		}
		app.Icons = append(app.Icons, b)
	}
	for _, f := range []string{intel, silicon} {
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		app.Programs = append(app.Programs, b)
	}
	disk := filepath.Join(work, "disk")
	if err := app.Write(disk); err != nil {
		return err
	}
	return macapp.WriteDMG(disk, safeName(name, id), dmg)
}

func noSlash(r rune) rune {
	if r == '/' || r == ':' || r < ' ' {
		return '-'
	}
	return r
}

func publish(file, outDir string) (Artifact, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return Artifact{}, err
	}
	sum := sha256.Sum256(b)
	a := Artifact{File: filepath.Base(file), Size: int64(len(b)), SHA256: hex.EncodeToString(sum[:])}
	return a, writeAtomic(filepath.Join(outDir, a.File), b)
}

func (a Artifact) isIn(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, a.File))
	return a.File != "" && err == nil && info.Size() == a.Size
}

func writeAtomic(name string, b []byte) error {
	tmp := name + ".new"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, name)
}

func copyFile(from, to string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return writeFile(to, b)
}

func writeFile(to string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	return os.WriteFile(to, b, 0o644)
}

func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, name)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0o755)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is not an ordinary file", name)
		}
		return copyFile(name, filepath.Join(to, rel))
	})
}
