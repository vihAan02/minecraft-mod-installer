//go:build !windows && !darwin

package platform

// LauncherOpen is only needed on the two systems the installer ships for.
func LauncherOpen() bool { return false }
