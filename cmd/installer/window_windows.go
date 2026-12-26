package main

import (
	_ "embed"
	"fmt"
	"math"
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"modpackinstaller/internal/ui"
	"modpackinstaller/pack"
)

// The Windows window uses only controls that are part of Windows, so friends
// need nothing else installed.

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	comctl32 = windows.NewLazySystemDLL("comctl32.dll")
	gdiplus  = windows.NewLazySystemDLL("gdiplus.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")

	procRegisterClassEx  = user32.NewProc("RegisterClassExW")
	procCreateWindowEx   = user32.NewProc("CreateWindowExW")
	procDefWindowProc    = user32.NewProc("DefWindowProcW")
	procGetMessage       = user32.NewProc("GetMessageW")
	procTranslateMessage = user32.NewProc("TranslateMessage")
	procDispatchMessage  = user32.NewProc("DispatchMessageW")
	procIsDialogMessage  = user32.NewProc("IsDialogMessageW")
	procPostMessage      = user32.NewProc("PostMessageW")
	procPostQuitMessage  = user32.NewProc("PostQuitMessage")
	procDestroyWindow    = user32.NewProc("DestroyWindow")
	procSendMessage      = user32.NewProc("SendMessageW")
	procSetWindowText    = user32.NewProc("SetWindowTextW")
	procEnableWindow     = user32.NewProc("EnableWindow")
	procShowWindow       = user32.NewProc("ShowWindow")
	procSetWindowPos     = user32.NewProc("SetWindowPos")
	procInvalidateRect   = user32.NewProc("InvalidateRect")
	procSetFocus         = user32.NewProc("SetFocus")
	procLoadIcon         = user32.NewProc("LoadIconW")
	procLoadImage        = user32.NewProc("LoadImageW")
	procDestroyIcon      = user32.NewProc("DestroyIcon")
	procDrawText         = user32.NewProc("DrawTextW")
	procFillRect         = user32.NewProc("FillRect")
	procLoadCursor       = user32.NewProc("LoadCursorW")
	procMessageBox       = user32.NewProc("MessageBoxW")
	procAdjustWindowRect = user32.NewProc("AdjustWindowRectEx")
	procGetSystemMetrics = user32.NewProc("GetSystemMetrics")
	procGetDpiForWindow  = user32.NewProc("GetDpiForWindow")
	procCreateFont       = gdi32.NewProc("CreateFontW")
	procAddFont          = gdi32.NewProc("AddFontMemResourceEx")
	procCreateBrush      = gdi32.NewProc("CreateSolidBrush")
	procDeleteObject     = gdi32.NewProc("DeleteObject")
	procSetTextColor     = gdi32.NewProc("SetTextColor")
	procSetBkMode        = gdi32.NewProc("SetBkMode")
	procSelectObject     = gdi32.NewProc("SelectObject")
	procInitCommon       = comctl32.NewProc("InitCommonControlsEx")
	procWindowAttribute  = dwmapi.NewProc("DwmSetWindowAttribute")

	procGdiplusStartup = gdiplus.NewProc("GdiplusStartup")
	procFromHDC        = gdiplus.NewProc("GdipCreateFromHDC")
	procDeleteGraphics = gdiplus.NewProc("GdipDeleteGraphics")
	procSetSmoothing   = gdiplus.NewProc("GdipSetSmoothingMode")
	procSolidFill      = gdiplus.NewProc("GdipCreateSolidFill")
	procDeleteBrush    = gdiplus.NewProc("GdipDeleteBrush")
	procCreatePath     = gdiplus.NewProc("GdipCreatePath")
	procDeletePath     = gdiplus.NewProc("GdipDeletePath")
	procAddArc         = gdiplus.NewProc("GdipAddPathArcI")
	procClosePath      = gdiplus.NewProc("GdipClosePathFigure")
	procFillPath       = gdiplus.NewProc("GdipFillPath")
)

const (
	wsWindow  = 0x00C00000 | 0x00080000 | 0x00020000 // caption, system menu, minimise box
	wsChild   = 0x40000000
	wsVisible = 0x10000000
	wsTabStop = 0x00010000

	ssIcon      = 0x0003
	ssCenter    = 0x0001
	ssOwnerDraw = 0x000D
	ssNoPrefix  = 0x0080

	bsOwnerDraw = 0x000B

	wmDestroy        = 0x0002
	wmClose          = 0x0010
	wmSetFont        = 0x0030
	wmDrawItem       = 0x002B
	wmCommand        = 0x0111
	wmCtlColorStatic = 0x0138
	wmDpiChanged     = 0x02E0
	wmApp            = 0x8000
	msgDraw          = wmApp + 1
	msgQuit          = wmApp + 2

	stmSetIcon = 0x0170

	stateSelected = 0x0001
	stateDisabled = 0x0004
	stateFocus    = 0x0010
	stateNoFocus  = 0x0200

	// The dashboard's colors, as 0xAARRGGBB for GDI+. The Mac window has the
	// same ones.
	black     = 0xFF000000
	raise     = 0xFF1A1A1A
	line      = 0xFF2A2A2A
	ink       = 0xFFEDEDED
	inkDown   = 0xFFCCCCCC
	soft      = 0xFFA1A1A1
	faint     = 0xFF878787
	off       = 0xFF707070
	onInk     = 0xFF0A0A0A
	blue      = 0xFF52A8FF
	red       = 0xFFFF6166
	buttonID  = 1 // IDOK, so Enter presses it
	clientW   = 460
	clientH   = 344
	smoothing = 4 // plain grey smoothing, as on the dashboard
)

// Geist in the three weights of the dashboard. Windows can't use the font file
// for web pages.
var (
	//go:embed fonts/geist-400.ttf
	geist400 []byte
	//go:embed fonts/geist-500.ttf
	geist500 []byte
	//go:embed fonts/geist-600.ttf
	geist600 []byte
)

// gdi turns a color around for the older parts of Windows: 0x00BBGGRR.
func gdi(argb uint32) uintptr {
	return uintptr(argb>>16&0xff | argb&0xff00 | argb&0xff<<16)
}

type wndClassEx struct {
	size, style                        uint32
	wndProc                            uintptr
	clsExtra, wndExtra                 int32
	instance, icon, cursor, background uintptr
	menuName, className                *uint16
	iconSm                             uintptr
}

type message struct {
	hwnd           uintptr
	message        uint32
	wParam, lParam uintptr
	time           uint32
	x, y           int32
	private        uint32
}

type rect struct{ left, top, right, bottom int32 }

type drawItem struct {
	kind, id, item, action, state uint32
	hwnd, hdc                     uintptr
	rect                          rect
	data                          uintptr
}

type window struct {
	hwnd     uintptr
	c        *ui.Controller
	dpi      int32
	fonts    []uintptr
	icon     uintptr
	instance uintptr
	black    uintptr // the brush behind everything
	geist    bool    // whether Windows took the fonts
	plain    bool    // whether Geist has every letter shown now
	button   bool
	last     ui.State
	controls struct{ icon, name, subtitle, line, headline, message, bar, button, footer uintptr }
}

var win window

func init() { runtime.LockOSThread() }

func utf16(s string) *uint16 {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		p, _ = windows.UTF16PtrFromString("")
	}
	return p
}

func showWindow(p *pack.Pack, opt ui.Options) error {
	var instance windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &instance); err != nil {
		return err
	}
	init := struct{ size, classes uint32 }{8, 0x4000} // the standard controls
	procInitCommon.Call(uintptr(unsafe.Pointer(&init)))
	var token uintptr
	startup := struct {
		version  uint32
		callback uintptr
		a, b     int32
	}{version: 1}
	procGdiplusStartup.Call(uintptr(unsafe.Pointer(&token)), uintptr(unsafe.Pointer(&startup)), 0)
	win.instance = uintptr(instance)

	icon, _, _ := procLoadIcon.Call(uintptr(instance), 1)
	cursor, _, _ := procLoadCursor.Call(0, 32512)
	win.black, _, _ = procCreateBrush.Call(gdi(black))
	win.geist = true
	for _, f := range [][]byte{geist400, geist500, geist600} {
		var fonts uint32
		h, _, _ := procAddFont.Call(uintptr(unsafe.Pointer(&f[0])), uintptr(len(f)), 0, uintptr(unsafe.Pointer(&fonts)))
		win.geist = win.geist && h != 0
	}
	class := utf16("ModpackInstaller")
	wc := wndClassEx{wndProc: syscall.NewCallback(wndProc), instance: uintptr(instance), icon: icon, cursor: cursor, background: win.black, className: class, iconSm: icon}
	wc.size = uint32(unsafe.Sizeof(wc))
	if ok, _, err := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))); ok == 0 {
		return fmt.Errorf("the window could not be registered: %w", err)
	}

	// No window exists yet, but nothing runs before Start, so nothing is posted
	// before win.hwnd is set.
	win.c = ui.New(p, opt, func() { procPostMessage.Call(win.hwnd, msgDraw, 0, 0) }, func() { procPostMessage.Call(win.hwnd, msgQuit, 0, 0) })

	hwnd, _, err := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(utf16(p.Name+" installer"))),
		wsWindow, 0x80000000, 0x80000000, clientW, clientH, 0, 0, uintptr(instance), 0)
	if hwnd == 0 {
		return fmt.Errorf("the window could not open: %w", err)
	}
	win.hwnd = hwnd
	darken(hwnd)

	child := func(class string, style, id uintptr) uintptr {
		h, _, _ := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(utf16(class))), 0, wsChild|wsVisible|style, 0, 0, 10, 10, hwnd, id, uintptr(instance), 0)
		return h
	}
	win.controls.icon = child("STATIC", ssIcon, 0)
	win.controls.name = child("STATIC", ssNoPrefix, 0)
	win.controls.subtitle = child("STATIC", ssNoPrefix, 0)
	win.controls.line = child("STATIC", ssOwnerDraw, 0)
	win.controls.headline = child("STATIC", ssNoPrefix, 0)
	win.controls.message = child("STATIC", ssNoPrefix, 0)
	win.controls.bar = child("STATIC", ssOwnerDraw, 0)
	win.controls.button = child("BUTTON", bsOwnerDraw|wsTabStop, buttonID)
	win.controls.footer = child("STATIC", ssNoPrefix|ssCenter, 0)

	win.button, win.plain = true, win.c.State().Plain()
	win.setDPI(currentDPI(hwnd))
	win.place(nil)
	win.draw(true)
	procShowWindow.Call(hwnd, 1)
	procSetFocus.Call(win.controls.button)
	win.c.Start()

	var m message
	for {
		got, _, err := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		switch int32(got) {
		case 0:
			win.c.Close()
			return nil
		case -1:
			return err
		}
		if handled, _, _ := procIsDialogMessage.Call(hwnd, uintptr(unsafe.Pointer(&m))); handled == 0 {
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
}

// darken makes the title bar dark too. Versions of Windows that can't do it
// leave it as it is.
func darken(hwnd uintptr) {
	if procWindowAttribute.Find() != nil {
		return
	}
	set := func(what uintptr, value uint32) bool {
		r, _, _ := procWindowAttribute.Call(hwnd, what, uintptr(unsafe.Pointer(&value)), 4)
		return int32(r) >= 0
	}
	if !set(20, 1) {
		set(19, 1) // its number before Windows 10 version 2004
	}
	set(35, uint32(gdi(black))) // the bar's own color, from Windows 11 on
}

func currentDPI(hwnd uintptr) int32 {
	if procGetDpiForWindow.Find() == nil {
		if dpi, _, _ := procGetDpiForWindow.Call(hwnd); dpi != 0 {
			return int32(dpi)
		}
	}
	return 96
}

func (w *window) px(n int32) int32 { return n * w.dpi / 96 }

func (w *window) setDPI(dpi int32) {
	w.dpi = dpi
	old := w.fonts
	font := func(size, weight int32) uintptr {
		// Each weight of Geist is a font of its own here.
		face, quality := fmt.Sprintf("Geist %d", weight), uintptr(smoothing)
		if w.geist && w.plain {
			weight = 400
		} else {
			face, quality = "Segoe UI", 5
		}
		h, _, _ := procCreateFont.Call(uintptr(-w.px(size)), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, quality, 0, uintptr(unsafe.Pointer(utf16(face))))
		return h
	}
	title, name, button, body, second, small := font(20, 600), font(15, 500), font(14, 500), font(14, 400), font(13, 400), font(12, 400)
	w.fonts = []uintptr{button, title, name, body, second, small}

	k := w.controls
	put := func(h uintptr, x, y, width, height int32, f uintptr) {
		if f != 0 {
			procSendMessage.Call(h, wmSetFont, f, 1)
		}
		procSetWindowPos.Call(h, 0, uintptr(w.px(x)), uintptr(w.px(y)), uintptr(w.px(width)), uintptr(w.px(height)), 0x0014)
	}
	oldIcon := w.icon
	w.icon, _, _ = procLoadImage.Call(w.instance, 1, 1, uintptr(w.px(32)), uintptr(w.px(32)), 0)
	procSendMessage.Call(k.icon, stmSetIcon, w.icon, 0)
	if oldIcon != 0 {
		procDestroyIcon.Call(oldIcon)
	}
	put(k.icon, 24, 16, 32, 32, 0)
	put(k.name, 68, 13, 368, 21, name)
	put(k.subtitle, 68, 33, 368, 19, second)
	put(k.line, 0, 64, clientW, 1, 0)
	put(k.headline, 24, 87, 412, 28, title)
	put(k.message, 24, 119, 412, 84, body)
	put(k.bar, 24, 209, 412, 4, 0)
	put(k.button, 24, 229, 412, 40, button)
	put(k.footer, 24, 289, 412, 36, small)
	for _, f := range old {
		procDeleteObject.Call(f)
	}
}

// place sizes the window for its content. With no suggestion from Windows, it
// goes in the middle of the main screen.
func (w *window) place(suggested *rect) {
	r := rect{0, 0, w.px(clientW), w.px(clientH)}
	procAdjustWindowRect.Call(uintptr(unsafe.Pointer(&r)), wsWindow, 0, 0)
	width, height := r.right-r.left, r.bottom-r.top
	var x, y int32
	if suggested != nil {
		x, y = suggested.left, suggested.top
	} else {
		sw, _, _ := procGetSystemMetrics.Call(0)
		sh, _, _ := procGetSystemMetrics.Call(1)
		x, y = (int32(sw)-width)/2, (int32(sh)-height)/2
	}
	procSetWindowPos.Call(w.hwnd, 0, uintptr(x), uintptr(y), uintptr(width), uintptr(height), 0x0014)
}

func (w *window) draw(all bool) {
	s, k := w.c.State(), w.controls
	text := func(h uintptr, now, before string) {
		if all || now != before {
			procSetWindowText.Call(h, uintptr(unsafe.Pointer(utf16(now))))
			procInvalidateRect.Call(h, 0, 1)
		}
	}
	if plain := s.Plain(); plain != w.plain {
		w.plain = plain
		w.setDPI(w.dpi)
	}
	failedChanged := s.Failed != w.last.Failed
	text(k.name, s.Name, w.last.Name)
	text(k.subtitle, s.Subtitle, w.last.Subtitle)
	text(k.headline, s.Headline, w.last.Headline)
	text(k.message, s.Message, w.last.Message)
	text(k.button, s.Button, w.last.Button)
	text(k.footer, s.Footer, w.last.Footer)
	if failedChanged {
		procInvalidateRect.Call(k.headline, 0, 1)
	}

	show := uintptr(0)
	if s.Busy || s.Done {
		show = 5
	}
	procShowWindow.Call(k.bar, show)
	if s.Percent != w.last.Percent {
		procInvalidateRect.Call(k.bar, 0, 0)
	}
	if enabled := !s.Busy; enabled != w.button {
		w.button = enabled
		on := uintptr(0)
		if enabled {
			on = 1
		}
		procEnableWindow.Call(k.button, on)
		if enabled {
			procSetFocus.Call(k.button)
		}
	}
	w.last = s
}

func wndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch uint32(msg) {
	case msgDraw:
		win.draw(false)
		return 0
	case msgQuit, wmClose:
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	case wmCommand:
		// The high half is zero for a click or Enter. A button drawn by hand
		// also reports double clicks, which must not count as a second press.
		if wParam == buttonID && win.c != nil {
			win.c.Press()
		}
		return 0
	case wmDrawItem:
		win.paint((*drawItem)(*(*unsafe.Pointer)(unsafe.Pointer(&lParam))))
		return 1
	case wmDpiChanged:
		win.setDPI(int32(wParam & 0xffff))
		win.place((*rect)(*(*unsafe.Pointer)(unsafe.Pointer(&lParam))))
		return 0
	case wmCtlColorStatic:
		color := uint32(ink)
		switch lParam {
		case win.controls.subtitle, win.controls.message:
			color = soft
		case win.controls.footer:
			color = faint
		case win.controls.headline:
			if win.c.State().Failed {
				color = red
			}
		}
		procSetTextColor.Call(wParam, gdi(color))
		procSetBkMode.Call(wParam, 1)
		return win.black
	}
	r, _, _ := procDefWindowProc.Call(hwnd, msg, wParam, lParam)
	return r
}

// paint draws the button and the progress bar, so they look the same on every
// version of Windows.
func (w *window) paint(d *drawItem) {
	if d.hwnd == w.controls.line {
		brush, _, _ := procCreateBrush.Call(gdi(line))
		procFillRect.Call(d.hdc, uintptr(unsafe.Pointer(&d.rect)), brush)
		procDeleteObject.Call(brush)
		return
	}
	procFillRect.Call(d.hdc, uintptr(unsafe.Pointer(&d.rect)), w.black)
	var g uintptr
	procFromHDC.Call(d.hdc, uintptr(unsafe.Pointer(&g)))
	if g == 0 {
		return
	}
	defer procDeleteGraphics.Call(g)
	procSetSmoothing.Call(g, 4)

	if d.hwnd == w.controls.bar {
		s := w.c.State()
		radius := (d.rect.bottom - d.rect.top) / 2
		fillRounded(g, d.rect, radius, raise)
		if s.Percent > 0 {
			done := d.rect
			done.right = done.left + max((done.right-done.left)*int32(s.Percent)/100, 2*radius)
			fillRounded(g, done, radius, blue)
		}
		return
	}

	color, words := uint32(ink), uint32(onInk)
	switch {
	case d.state&stateDisabled != 0:
		color, words = raise, off
	case d.state&stateSelected != 0:
		color = inkDown
	}
	face, radius := d.rect, w.px(6)
	if d.state&stateFocus != 0 && d.state&stateNoFocus == 0 {
		fillRounded(g, face, radius, blue)
		face = inset(face, w.px(2))
		fillRounded(g, face, radius-w.px(2), black)
		face, radius = inset(face, w.px(2)), radius-w.px(3)
	}
	fillRounded(g, face, radius, color)
	old, _, _ := procSelectObject.Call(d.hdc, w.fonts[0])
	procSetTextColor.Call(d.hdc, gdi(words))
	procSetBkMode.Call(d.hdc, 1)
	text, _ := windows.UTF16FromString(w.c.State().Button)
	procDrawText.Call(d.hdc, uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)-1), uintptr(unsafe.Pointer(&d.rect)), 0x0825) // centered, one line, no "&" shortcuts
	procSelectObject.Call(d.hdc, old)
}

func inset(r rect, n int32) rect { return rect{r.left + n, r.top + n, r.right - n, r.bottom - n} }

func fillRounded(g uintptr, r rect, radius int32, color uint32) {
	var path, brush uintptr
	procCreatePath.Call(0, uintptr(unsafe.Pointer(&path)))
	procSolidFill.Call(uintptr(color), uintptr(unsafe.Pointer(&brush)))
	d := max(2*radius, 1)
	right, bottom := r.right-d-1, r.bottom-d-1
	quarter := uintptr(math.Float32bits(90))
	for _, corner := range []struct {
		x, y  int32
		start float32
	}{{r.left, r.top, 180}, {right, r.top, 270}, {right, bottom, 0}, {r.left, bottom, 90}} {
		procAddArc.Call(path, uintptr(corner.x), uintptr(corner.y), uintptr(d), uintptr(d), uintptr(math.Float32bits(corner.start)), quarter)
	}
	procClosePath.Call(path)
	procFillPath.Call(g, brush, path)
	procDeleteBrush.Call(brush)
	procDeletePath.Call(path)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	procMessageBox.Call(0, uintptr(unsafe.Pointer(utf16(err.Error()))), uintptr(unsafe.Pointer(utf16("The installer can't start"))), 0x10)
	os.Exit(1)
}
