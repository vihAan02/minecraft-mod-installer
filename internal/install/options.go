package install

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// A new game folder starts with Minecraft's own settings and with a welcome
// screen that waits for a click, which would stand between Play and the
// world. So the first install carries over the friend's keys, sound and video
// settings from their usual game, and marks that screen as seen.

// firstOptions is for someone who has never changed a setting. The number is
// Minecraft 26.4.1's own, and a newer game brings the file up to date.
const firstOptions = "version:5141\n"

const seenWelcome = "onboardAccessibility:false"

func startOptions(minecraftDir, gameDir string) error {
	file := filepath.Join(gameDir, "options.txt")
	if _, err := os.Lstat(file); !errors.Is(err, fs.ErrNotExist) {
		return err // it is theirs from the first start on
	}
	usual, err := os.ReadFile(filepath.Join(minecraftDir, "options.txt"))
	if err != nil || !strings.Contains(string(usual), "version:") {
		usual = []byte(firstOptions)
	}
	var lines []string
	for l := range strings.Lines(string(usual)) {
		if l = strings.TrimRight(l, "\r\n"); l != "" && !strings.HasPrefix(l, "onboardAccessibility:") {
			lines = append(lines, l)
		}
	}
	return writeFileAtomic(file, []byte(strings.Join(append(lines, seenWelcome), "\n")+"\n"), 0o644)
}
