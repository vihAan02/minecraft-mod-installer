//go:build darwin || linux

package main

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/crgimenes/glaze"

	"modpackinstaller/internal/ui"
	"modpackinstaller/pack"
)

//go:embed window.html
var page string

//go:embed fonts/geist.woff2
var geist []byte

func init() { runtime.LockOSThread() }

// showWindow draws the page above in the web view macOS already has. Linux
// uses the same code, which is how the page is tested without a Mac.
func showWindow(p *pack.Pack, opt ui.Options) error {
	w, err := glaze.New(false)
	if err != nil {
		return fmt.Errorf("the window could not open: %w", err)
	}
	defer w.Destroy()

	var c *ui.Controller
	draw := func() {
		s, _ := json.Marshal(c.State())
		w.Dispatch(func() { w.Eval("render(" + string(s) + ")") })
	}
	c = ui.New(p, opt, draw, w.Terminate)
	if err := w.Bind("pressButton", func() error { c.Press(); return nil }); err != nil {
		return err
	}
	if err := w.Bind("pageReady", func() error { draw(); c.Start(); return nil }); err != nil {
		return err
	}
	w.SetTitle(p.Name + " installer")
	size := glaze.HintFixed
	if runtime.GOOS == "linux" {
		size = glaze.HintNone // GTK shrinks a fixed window to nothing
	}
	w.SetSize(460, 344, size)
	darken(w)
	icon := base64.StdEncoding.EncodeToString(p.Icon)
	look := strings.Replace(page, "GEIST", base64.StdEncoding.EncodeToString(geist), 1)
	w.SetHtml(look + `<script>$("icon").src = "data:image/png;base64,` + icon + `"; window.pageReady();</script>`)
	w.Run()
	c.Close()
	return nil
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	if runtime.GOOS == "darwin" {
		script := `on run argv
display alert "The installer can't start" message (item 1 of argv) as critical
end run`
		_ = exec.Command("/usr/bin/osascript", "-e", script, err.Error()).Run()
	}
	os.Exit(1)
}
