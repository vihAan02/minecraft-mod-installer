package platform

import "os/exec"

// OpenLauncher starts the official launcher.
func OpenLauncher() error {
	if exec.Command("/usr/bin/open", "-b", "com.mojang.minecraftlauncher").Run() != nil {
		return ErrNoLauncher
	}
	return nil
}

// OpenPage shows a web page in the usual browser.
func OpenPage(url string) error { return exec.Command("/usr/bin/open", url).Run() }
