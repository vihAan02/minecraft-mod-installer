package platform

import (
	"os"
	"path/filepath"
	"runtime"

	"golang.org/x/sys/windows"
)

// The Microsoft Store's name for the launcher.
const storeApp = "Microsoft.4297127D64EC6_8wekyb3d8bbwe"

// OpenLauncher starts the official launcher, from the Microsoft Store or from
// minecraft.net, whichever is there.
func OpenLauncher() error {
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		if _, err := os.Stat(filepath.Join(local, "Packages", storeApp)); err == nil {
			if open(`shell:AppsFolder\`+storeApp+`!Minecraft`) == nil {
				return nil
			}
		}
	}
	for _, base := range []string{"ProgramFiles(x86)", "ProgramFiles"} {
		if dir := os.Getenv(base); dir != "" {
			exe := filepath.Join(dir, "Minecraft Launcher", "MinecraftLauncher.exe")
			if _, err := os.Stat(exe); err == nil && open(exe) == nil {
				return nil
			}
		}
	}
	return ErrNoLauncher
}

// OpenPage shows a web page in the usual browser.
func OpenPage(url string) error { return open(url) }

// open does what a double-click does.
func open(what string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE) == nil {
		defer windows.CoUninitialize()
	}
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(what)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}
