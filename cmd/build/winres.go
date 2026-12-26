package main

import (
	"bytes"
	"image"
	_ "image/png"
	"os"
	"path/filepath"

	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"
)

// writeWindowsResources gives the exe its icon, its name in Properties, and
// the settings that make Windows draw it sharp and never ask for admin rights.
func writeWindowsResources(code, name, packVersion string) error {
	b, err := os.ReadFile(filepath.Join(code, "assets", "icon-256.png"))
	if err != nil {
		return err
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return err
	}
	icon, err := winres.NewIconFromResizedImage(img, nil)
	if err != nil {
		return err
	}
	var rs winres.ResourceSet
	if err := rs.SetIcon(winres.ID(1), icon); err != nil {
		return err
	}
	rs.SetManifest(winres.AppManifest{
		Description:         name + " installer",
		Compatibility:       winres.Win10AndAbove,
		ExecutionLevel:      winres.AsInvoker,
		DPIAwareness:        winres.DPIPerMonitorV2,
		UseCommonControlsV6: true,
	})
	var info version.Info
	for key, value := range map[string]string{
		version.FileDescription: name + " installer",
		version.ProductName:     name,
		version.ProductVersion:  packVersion,
		version.FileVersion:     packVersion,
	} {
		if err := info.Set(version.LangDefault, key, value); err != nil {
			return err
		}
	}
	rs.SetVersionInfo(info)
	out, err := os.Create(filepath.Join(code, "cmd", "installer", "rsrc_windows_amd64.syso"))
	if err != nil {
		return err
	}
	defer out.Close()
	return rs.WriteObject(out, winres.ArchAMD64)
}
