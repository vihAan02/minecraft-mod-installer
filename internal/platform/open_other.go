//go:build !windows && !darwin

package platform

import "os/exec"

// OpenLauncher is only needed on the two systems the installer ships for.
func OpenLauncher() error { return ErrNoLauncher }

// OpenPage shows a web page in the usual browser.
func OpenPage(url string) error { return exec.Command("xdg-open", url).Run() }
