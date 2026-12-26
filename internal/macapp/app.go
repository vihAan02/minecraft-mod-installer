package macapp

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
)

// App describes the Mac app to build.
type App struct {
	Name       string
	Identifier string
	Version    string
	MinMacOS   string
	// Icons holds square PNGs of 128, 256 or 512 pixels.
	Icons [][]byte
	// Programs holds the same program built for each kind of Mac.
	Programs [][]byte
}

// Write creates Name.app inside dir.
func (a App) Write(dir string) error {
	icon, err := icns(a.Icons)
	if err != nil {
		return err
	}
	info := []byte(fmt.Sprintf(infoPlist, plistText(a.Name), plistText(a.Name), plistText(a.Identifier), plistText(a.Version), plistText(a.Version), plistText(a.MinMacOS)))
	resources := codeResources("Resources/icon.icns", icon)
	signed := make([][]byte, len(a.Programs))
	for i, p := range a.Programs {
		if signed[i], err = sign(p, a.Identifier, info, resources); err != nil {
			return fmt.Errorf("signing the Mac program: %w", err)
		}
	}
	program, err := universal(signed...)
	if err != nil {
		return err
	}
	contents := filepath.Join(dir, a.Name+".app", "Contents")
	for _, f := range []struct {
		name string
		body []byte
		mode os.FileMode
	}{
		{"Info.plist", info, 0o644},
		{"MacOS/installer", program, 0o755},
		{"Resources/icon.icns", icon, 0o644},
		{"_CodeSignature/CodeResources", resources, 0o644},
	} {
		to := filepath.Join(contents, filepath.FromSlash(f.name))
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(to, f.body, f.mode); err != nil {
			return err
		}
		if err := os.Chmod(to, f.mode); err != nil {
			return err
		}
	}
	return nil
}

func plistText(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// icns packs PNGs into the Mac icon format.
func icns(pngs [][]byte) ([]byte, error) {
	kinds := map[int]string{128: "ic07", 256: "ic08", 512: "ic09"}
	var body []byte
	for _, p := range pngs {
		c, err := png.DecodeConfig(bytes.NewReader(p))
		if err != nil {
			return nil, err
		}
		kind, ok := kinds[c.Width]
		if !ok || c.Height != c.Width {
			return nil, fmt.Errorf("a Mac icon can't be %d by %d", c.Width, c.Height)
		}
		body = binary.BigEndian.AppendUint32(append(body, kind...), uint32(len(p)+8))
		body = append(body, p...)
	}
	return append(binary.BigEndian.AppendUint32([]byte("icns"), uint32(len(body)+8)), body...), nil
}

// codeResources lists the one resource the app has, in the form macOS checks.
func codeResources(name string, body []byte) []byte {
	s1, s2 := sha1.Sum(body), sha256.Sum256(body)
	return []byte(fmt.Sprintf(codeResourcesPlist, name, base64.StdEncoding.EncodeToString(s1[:]), name, base64.StdEncoding.EncodeToString(s2[:])))
}

const plistHead = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
`

const infoPlist = plistHead + `<dict>
	<key>CFBundleName</key>
	<string>%s</string>
	<key>CFBundleDisplayName</key>
	<string>%s</string>
	<key>CFBundleIdentifier</key>
	<string>%s</string>
	<key>CFBundleShortVersionString</key>
	<string>%s</string>
	<key>CFBundleVersion</key>
	<string>%s</string>
	<key>LSMinimumSystemVersion</key>
	<string>%s</string>
	<key>CFBundleExecutable</key>
	<string>installer</string>
	<key>CFBundleIconFile</key>
	<string>icon</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleInfoDictionaryVersion</key>
	<string>6.0</string>
	<key>CFBundleSupportedPlatforms</key>
	<array>
		<string>MacOSX</string>
	</array>
	<key>NSHighResolutionCapable</key>
	<true/>
	<key>NSPrincipalClass</key>
	<string>NSApplication</string>
</dict>
</plist>
`

const codeResourcesPlist = plistHead + `<dict>
	<key>files</key>
	<dict>
		<key>%s</key>
		<data>
		%s
		</data>
	</dict>
	<key>files2</key>
	<dict>
		<key>%s</key>
		<dict>
			<key>hash2</key>
			<data>
			%s
			</data>
		</dict>
	</dict>
	<key>rules</key>
	<dict>
		<key>^Resources/</key>
		<true/>
		<key>^Resources/.*\.lproj/</key>
		<dict>
			<key>optional</key>
			<true/>
			<key>weight</key>
			<real>1000</real>
		</dict>
		<key>^Resources/.*\.lproj/locversion.plist$</key>
		<dict>
			<key>omit</key>
			<true/>
			<key>weight</key>
			<real>1100</real>
		</dict>
		<key>^Resources/Base\.lproj/</key>
		<dict>
			<key>weight</key>
			<real>1010</real>
		</dict>
		<key>^version.plist$</key>
		<true/>
	</dict>
	<key>rules2</key>
	<dict>
		<key>.*\.dSYM($|/)</key>
		<dict>
			<key>weight</key>
			<real>11</real>
		</dict>
		<key>^(.*/)?\.DS_Store$</key>
		<dict>
			<key>omit</key>
			<true/>
			<key>weight</key>
			<real>2000</real>
		</dict>
		<key>^(Frameworks|SharedFrameworks|PlugIns|Plug-ins|XPCServices|Helpers|MacOS|Library/(Automator|Spotlight|LoginItems))/</key>
		<dict>
			<key>nested</key>
			<true/>
			<key>weight</key>
			<real>10</real>
		</dict>
		<key>^.*</key>
		<true/>
		<key>^Info\.plist$</key>
		<dict>
			<key>omit</key>
			<true/>
			<key>weight</key>
			<real>20</real>
		</dict>
		<key>^PkgInfo$</key>
		<dict>
			<key>omit</key>
			<true/>
			<key>weight</key>
			<real>20</real>
		</dict>
		<key>^Resources/</key>
		<dict>
			<key>weight</key>
			<real>20</real>
		</dict>
		<key>^Resources/.*\.lproj/</key>
		<dict>
			<key>optional</key>
			<true/>
			<key>weight</key>
			<real>1000</real>
		</dict>
		<key>^Resources/.*\.lproj/locversion.plist$</key>
		<dict>
			<key>omit</key>
			<true/>
			<key>weight</key>
			<real>1100</real>
		</dict>
		<key>^Resources/Base\.lproj/</key>
		<dict>
			<key>weight</key>
			<real>1010</real>
		</dict>
		<key>^[^/]+$</key>
		<dict>
			<key>nested</key>
			<true/>
			<key>weight</key>
			<real>10</real>
		</dict>
		<key>^embedded\.provisionprofile$</key>
		<dict>
			<key>weight</key>
			<real>20</real>
		</dict>
		<key>^version\.plist$</key>
		<dict>
			<key>weight</key>
			<real>20</real>
		</dict>
	</dict>
</dict>
</plist>
`
