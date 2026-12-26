package source

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"modpackinstaller/internal/install"
	"modpackinstaller/pack"
)

// packFile makes a .mrpack from the pack in this folder.
func packFile(t *testing.T, version, id string, needs int) []byte {
	t.Helper()
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for _, name := range []string{"modrinth.index.json", "installer.json", "fabric-profile.json", "icon.png"} {
		b, err := os.ReadFile(filepath.Join("../../pack", name))
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		switch name {
		case "modrinth.index.json":
			json.Unmarshal(b, &m)
			m["versionId"] = version
			b, _ = json.Marshal(m)
		case "installer.json":
			json.Unmarshal(b, &m)
			m["id"], m["needs"] = id, needs
			b, _ = json.Marshal(m)
		}
		w, _ := z.Create(name)
		w.Write(b)
	}
	z.Close()
	return out.Bytes()
}

func TestNewest(t *testing.T) {
	var body []byte
	status, hits := 200, 0
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(status)
		w.Write(body)
	}))
	defer site.Close()
	builtIn, err := pack.Open(packFile(t, "5", "w27-smp", 0))
	if err != nil {
		t.Fatal(err)
	}
	builtIn.Updates = site.URL
	dir := t.TempDir()
	look := func() Found { return Newest(context.Background(), site.Client(), builtIn, dir) }
	keep := func(b []byte) {
		file := filepath.Join(install.GameDir(dir, builtIn), ".installer", "pack.mrpack")
		os.MkdirAll(filepath.Dir(file), 0o755)
		os.WriteFile(file, b, 0o644)
	}

	body = packFile(t, "8", "w27-smp", 0)
	if f := look(); f.Pack.VersionID != "8" || !f.Fresh || f.NeedsNewer || hits != 1 {
		t.Errorf("online: %+v", f)
	}
	body = packFile(t, "9", "w27-smp", 99)
	if f := look(); f.Pack.VersionID != "5" || f.Fresh || !f.NeedsNewer {
		t.Errorf("a pack for a newer installer: %+v", f)
	}
	// None of these may replace a pack that works.
	for name, c := range map[string]struct {
		status int
		body   []byte
	}{"gone": {404, nil}, "broken": {200, []byte("<html>")}, "cut off": {200, packFile(t, "9", "w27-smp", 0)[:500]}, "another pack": {200, packFile(t, "9", "other", 0)}} {
		status, body = c.status, c.body
		if f := look(); f.Pack.VersionID != "5" || f.Fresh || f.NeedsNewer {
			t.Errorf("%s: %+v", name, f)
		}
	}
	keep(packFile(t, "7", "w27-smp", 0))
	if f := look(); f.Pack.VersionID != "7" || f.Fresh {
		t.Errorf("offline, with the last pack kept: %+v", f)
	}
	keep(packFile(t, "3", "w27-smp", 0))
	if f := look(); f.Pack.VersionID != "5" {
		t.Errorf("offline, with an older pack kept: %+v", f)
	}
	keep([]byte("damaged"))
	if f := look(); f.Pack.VersionID != "5" {
		t.Errorf("offline, with a damaged pack kept: %+v", f)
	}
}

// The address compiled into the installer is on the friends' page, which
// sends it on to GitHub, which sends it on to where it keeps its files.
func TestFollowsTheFriendsPage(t *testing.T) {
	var asked []string
	stop := func(name string, answer http.HandlerFunc) *httptest.Server {
		s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			asked = append(asked, name+r.URL.Path)
			answer(w, r)
		}))
		t.Cleanup(s.Close)
		return s
	}
	body := packFile(t, "8", "w27-smp", 0)
	files := stop("files", func(w http.ResponseWriter, r *http.Request) { w.Write(body) })
	open := httptest.NewServer(files.Config.Handler)
	defer open.Close()
	last := files.URL
	const latest, version = "/x/y/releases/latest/download/w27-smp.mrpack", "/x/y/releases/download/v8/w27-smp.mrpack"
	github := stop("github", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == latest {
			http.Redirect(w, r, version, http.StatusFound)
			return
		}
		http.Redirect(w, r, last+"/abc?signed=1", http.StatusFound)
	})
	page := stop("page", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, github.URL+latest, http.StatusTemporaryRedirect)
	})
	builtIn, err := pack.Open(packFile(t, "5", "w27-smp", 0))
	if err != nil {
		t.Fatal(err)
	}
	builtIn.Updates = page.URL + "/w27-smp.mrpack"
	client := install.NewClient()
	client.Transport = page.Client().Transport // knows the stand-ins' certificate

	if f := Newest(context.Background(), client, builtIn, t.TempDir()); f.Pack.VersionID != "8" || !f.Fresh {
		t.Errorf("got %+v", f)
	}
	if got := strings.Join(asked, " "); got != "page/w27-smp.mrpack github"+latest+" github"+version+" files/abc" {
		t.Errorf("it went to %s", got)
	}
	// Nothing on the way may lead off https.
	last, asked = open.URL, nil
	if f := Newest(context.Background(), client, builtIn, t.TempDir()); f.Pack.VersionID != "5" || f.Fresh || strings.Contains(strings.Join(asked, " "), "files") {
		t.Errorf("without https: got %+v by way of %v", f, asked)
	}
}
