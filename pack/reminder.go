package pack

import (
	"archive/zip"
	"bytes"
	"encoding/json"
)

// The reminder tells friends who play on an old pack that there is a newer
// one, with nothing to install on the server and no code in the pack.
//
// Every pack brings a small mod that holds one translation and nothing else,
// under a key that has the pack's version in it. When someone joins, the
// server sends a message that asks for the newest version's key, with a
// fallback text. A game with the newest pack knows the key. Any other shows
// the fallback, which says how to update.

// ReminderKey is the translation that only this version of the pack has. The
// dashboard's helper builds the same key, in reminder.go.
func ReminderKey(id, version string) string { return "modpack." + id + "." + version }

// ReminderPath is where the small mod goes in the pack.
const ReminderPath = "mods/modpack-version.jar"

// ReminderMod makes that mod. The same input always gives the same bytes.
func ReminderMod(p *Pack) ([]byte, error) {
	id := "modpack-" + p.ID
	about := map[string]any{
		"schemaVersion": 1,
		"id":            id,
		"version":       p.VersionID,
		"name":          p.Name + " modpack",
		"description":   "Says which version of the modpack this is, so the server can tell you when there is a newer one.",
		"environment":   "client",
		"icon":          "assets/" + id + "/icon.png",
		"depends":       map[string]string{"fabricloader": "*"},
	}
	if p.Home != "" {
		about["contact"] = map[string]string{"homepage": p.Home}
	}
	// The server asks for yellow, which suits the fallback. §7 turns this one
	// grey, since good news needn't stand out.
	words := map[string]string{ReminderKey(p.ID, p.VersionID): "\u00a77" + p.Name + " modpack, version " + p.VersionID + ": up to date"}

	var out bytes.Buffer
	z := zip.NewWriter(&out)
	add := func(name string, body []byte) error {
		w, err := z.Create(name)
		if err == nil {
			_, err = w.Write(body)
		}
		return err
	}
	for _, f := range []struct {
		name string
		body any
	}{{"fabric.mod.json", about}, {"assets/" + id + "/lang/en_us.json", words}} {
		b, err := json.MarshalIndent(f.body, "", "  ")
		if err != nil {
			return nil, err
		}
		if err := add(f.name, b); err != nil {
			return nil, err
		}
	}
	if err := add("assets/"+id+"/icon.png", p.Icon); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
