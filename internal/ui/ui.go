// Package ui decides what the installer window says. The Windows and Mac
// windows only draw what State holds, so both behave the same.
package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"modpackinstaller/internal/install"
	"modpackinstaller/internal/source"
	"modpackinstaller/pack"
)

// State is everything the window shows.
type State struct {
	Name     string `json:"name"`
	Subtitle string `json:"subtitle"`
	Headline string `json:"headline"`
	Message  string `json:"message"`
	Button   string `json:"button"`
	Footer   string `json:"footer"`
	// Percent is -1 while there is nothing to measure.
	Percent int  `json:"percent"`
	Busy    bool `json:"busy"`
	Failed  bool `json:"failed"`
	Done    bool `json:"done"`
}

// Plain says whether Geist, the font in the installer, has every letter here.
// A server's name can have others.
func (s State) Plain() bool {
	for _, r := range s.Name + s.Subtitle + s.Headline + s.Message + s.Button + s.Footer {
		if r > 0xff && !strings.ContainsRune("–—‘’“”…", r) {
			return false
		}
	}
	return true
}

// Options are what the window needs from the rest of the program.
type Options struct {
	Install install.Options
	// Newest looks for the newest pack.
	Newest func(ctx context.Context) source.Found
	// OpenLauncher and OpenPage open something and return.
	OpenLauncher func() error
	OpenPage     func(url string) error
}

// Controller runs the install and keeps State up to date.
type Controller struct {
	opt      Options
	onChange func()
	onQuit   func()
	started  sync.Once
	page     string // where friends get the installer, as compiled in

	mu     sync.Mutex
	pack   *pack.Pack
	state  State
	next   func() // what the button does now
	cancel context.CancelFunc
	asked  bool // whether to try the settings again
}

const launcherButton = "Open the Minecraft Launcher"

// New prepares the first screen. onChange and onQuit may be called from any
// goroutine, but not before Start.
func New(builtIn *pack.Pack, opt Options, onChange, onQuit func()) *Controller {
	c := &Controller{pack: builtIn, page: builtIn.Home, opt: opt, onChange: onChange, onQuit: onQuit}
	c.state = State{
		Name:   builtIn.Name,
		Footer: "Not an official Minecraft product. Not approved by or associated with Mojang or Microsoft.",
	}
	c.showPack()
	c.checking()
	return c
}

// Start looks for the newest pack, once the window is there to show it.
func (c *Controller) Start() { c.started.Do(c.look) }

func (c *Controller) checking() {
	c.state.Busy, c.state.Failed, c.state.Done, c.state.Percent = true, false, false, -1
	c.state.Headline, c.state.Message, c.state.Button = "Checking for updates", "This takes a moment.", "One moment"
}

func (c *Controller) showPack() {
	mods := "mods"
	if len(c.pack.ClientFiles) == 1 {
		mods = "mod"
	}
	c.state.Subtitle = fmt.Sprintf("Minecraft %s with Fabric, %d %s", c.pack.Minecraft, len(c.pack.ClientFiles), mods)
}

func (c *Controller) look() {
	c.mu.Lock()
	c.checking()
	ctx := c.newJob()
	c.mu.Unlock()
	c.onChange()
	go func() {
		found := c.opt.Newest(ctx)
		installed := install.InstalledVersion(c.opt.Install.MinecraftDir, found.Pack)
		intact := installed == found.Pack.VersionID && install.Intact(c.opt.Install.MinecraftDir, found.Pack)
		unsettled := intact && !found.NeedsNewer && install.Unsettled(c.opt.Install.MinecraftDir, found.Pack)
		if ctx.Err() != nil {
			return
		}
		c.mu.Lock()
		c.offer(found, installed, intact)
		if unsettled {
			c.missing()
		}
		c.mu.Unlock()
		c.onChange()
	}()
}

// newJob makes the context that Close ends.
func (c *Controller) newJob() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	return ctx
}

// offer picks the screen that fits what was found.
func (c *Controller) offer(found source.Found, installed string, intact bool) {
	c.pack = found.Pack
	c.showPack()
	c.state.Busy, c.state.Percent = false, -1
	say := func(headline, message, button string, next func()) {
		c.state.Headline, c.state.Message, c.state.Button, c.next = headline, message, button, next
	}
	version := c.pack.VersionID
	switch {
	case found.NeedsNewer:
		say("Get the new installer", "The newest version of the pack needs a newer installer than this one. Download it, use that one from now on, and delete this one. Your worlds and settings stay.",
			"Open the download page", c.download)
	case installed == "":
		say("Ready to install", "This adds "+c.pack.Name+" to the Minecraft Launcher as a version of its own. Your worlds, mods and other versions stay as they are.",
			"Install", c.install)
	case intact && found.Fresh:
		say("You're up to date", fmt.Sprintf("You have the newest version, %s. Open the launcher and press Play.", version),
			launcherButton, c.launch)
	case intact:
		say("Ready to play", fmt.Sprintf("Updates couldn't be checked just now, so this is still version %s. Open this installer again later to check.", version),
			launcherButton, c.launch)
	case installed == version:
		say("Something needs repairing", "Some of the pack's files are missing or changed. Your worlds, settings and any mods you added yourself stay.",
			"Repair", c.install)
	case !found.Fresh && source.Older(version, installed):
		say("Updates can't be checked", fmt.Sprintf("You have version %s, and nothing newer could be found. Check your internet connection, then press Try again.", installed),
			"Try again", c.look)
	default:
		say("An update is ready", fmt.Sprintf("You have version %s and version %s is out. Your worlds, settings and any mods you added yourself stay.", installed, version),
			"Update", c.install)
	}
}

// State returns what the window should show now.
func (c *Controller) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// Press is the one button.
func (c *Controller) Press() {
	c.mu.Lock()
	next := c.next
	if c.state.Busy || next == nil {
		c.mu.Unlock()
		return
	}
	c.state.Busy = true // a second press has to wait for what this one does
	c.mu.Unlock()
	next()
}

func (c *Controller) install() {
	c.mu.Lock()
	c.state.Busy, c.state.Failed, c.state.Percent = true, false, -1
	c.state.Headline, c.state.Message, c.state.Button = "Installing", "Getting started", "Installing"
	ctx, p := c.newJob(), c.pack
	c.mu.Unlock()
	c.onChange()

	go func() {
		opt := c.opt.Install
		opt.OnProgress = c.progress
		res, err := install.Run(ctx, p, opt)
		c.finish(res, err)
	}()
}

func (c *Controller) launch() {
	c.mu.Lock()
	p := c.pack
	c.mu.Unlock()
	// Whoever played another version last still gets this one from Play.
	_ = install.Choose(p, c.opt.Install)
	if c.opt.OpenLauncher() == nil {
		c.onQuit()
		return
	}
	c.byHand("Open the launcher yourself", fmt.Sprintf("It couldn't be opened from here. Open the Minecraft Launcher, choose %q beside the Play button, then press Play.", p.Name))
}

func (c *Controller) download() {
	if c.opt.OpenPage(c.page) == nil {
		c.onQuit()
		return
	}
	c.byHand("Open the page yourself", "Your browser couldn't be opened from here. Go to "+c.page)
}

func (c *Controller) byHand(headline, message string) {
	c.mu.Lock()
	c.state.Busy = false
	c.state.Headline, c.state.Message, c.state.Button, c.next = headline, message, "Close", c.onQuit
	c.mu.Unlock()
	c.onChange()
}

// Close stops whatever is still running. Whatever was half done is finished
// or cleaned up by the next run.
func (c *Controller) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		c.cancel()
	}
}

func (c *Controller) progress(p install.Progress) {
	percent := -1
	if p.Total > 0 {
		percent = int(p.Done * 100 / p.Total)
	}
	c.mu.Lock()
	changed := c.state.Message != p.Text || c.state.Percent != percent
	c.state.Message, c.state.Percent = p.Text, percent
	c.mu.Unlock()
	if changed {
		c.onChange()
	}
}

// missing offers another try for the settings that couldn't be copied. That is
// only before the game starts, and only once, so that nobody is stuck here.
func (c *Controller) missing() {
	c.asked = true
	c.state.Percent = -1
	c.state.Headline = "Some settings are missing"
	c.state.Message = "The pack is installed, but some mod settings from your usual game couldn't be copied. Try again before you play. If that doesn't help, the mods start with fresh settings."
	c.state.Button, c.next = "Try again", c.install
}

func (c *Controller) finish(res install.Result, err error) {
	c.mu.Lock()
	c.state.Busy = false
	var problem *install.Problem
	switch {
	case err == nil && res.Unsettled > 0 && !c.asked:
		c.missing()
	case err == nil:
		c.state.Done, c.state.Percent = true, 100
		c.state.Headline = "All set"
		does := "start " + c.pack.Name
		if c.pack.Server.Address != "" {
			does = "go straight into " + c.pack.Server.Name
		}
		c.state.Message = fmt.Sprintf("Press Play in the launcher to %s. The first start takes longer, because it downloads Minecraft %s. Keep this installer: open it again whenever there's an update.", does, c.pack.Minecraft)
		c.state.Button, c.next = launcherButton, c.launch
	case errors.As(err, &problem):
		c.state.Failed, c.state.Percent = true, -1
		c.state.Headline, c.state.Message, c.state.Button, c.next = problem.Title, problem.Advice, "Try again", c.install
	default:
		c.state.Failed, c.state.Percent = true, -1
		c.state.Headline, c.state.Message, c.state.Button, c.next = "The install stopped", "Press Try again to pick it up.", "Try again", c.install
	}
	c.mu.Unlock()
	c.onChange()
}
