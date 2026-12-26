package platform

import (
	"errors"

	"golang.org/x/sys/windows"
)

// LauncherOpen looks for the mutex the official launcher holds while it runs.
// Fabric's own installer uses the same check.
func LauncherOpen() bool {
	name, err := windows.UTF16PtrFromString("MojangLauncher")
	if err != nil {
		return false
	}
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, name)
	if err == nil {
		windows.CloseHandle(h)
		return true
	}
	// Access denied means the launcher is open with higher rights.
	return errors.Is(err, windows.ERROR_ACCESS_DENIED)
}
