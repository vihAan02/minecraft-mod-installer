package main

import (
	"github.com/crgimenes/glaze"
	"github.com/ebitengine/purego/objc"
)

// darken makes the title bar black too, whatever the Mac is set to.
func darken(w glaze.WebView) {
	window := objc.ID(uintptr(w.Window()))
	if window == 0 {
		return
	}
	class, sel := objc.GetClass, objc.RegisterName
	name := objc.ID(class("NSString")).Send(sel("stringWithUTF8String:"), "NSAppearanceNameDarkAqua\x00")
	window.Send(sel("setAppearance:"), objc.ID(class("NSAppearance")).Send(sel("appearanceNamed:"), name))
	window.Send(sel("setTitlebarAppearsTransparent:"), true)
	window.Send(sel("setBackgroundColor:"), objc.ID(class("NSColor")).Send(sel("blackColor")))
}
