// The installer friends open. It shows one window with one button.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"

	"modpackinstaller/internal/install"
	"modpackinstaller/internal/platform"
	"modpackinstaller/internal/source"
	"modpackinstaller/internal/ui"
	"modpackinstaller/pack"
)

func main() {
	headless := flag.Bool("headless", false, "install without a window and print what happens")
	dir := flag.String("minecraft-dir", "", "use this Minecraft folder instead of the usual one")
	flag.Parse()

	p, err := pack.Embedded()
	if err != nil {
		fatal(err)
	}
	if *dir == "" {
		if *dir, err = platform.MinecraftDir(); err != nil {
			fatal(err)
		}
	}
	opt := install.Options{MinecraftDir: *dir, LauncherOpen: platform.LauncherOpen, Client: install.NewClient()}
	newest := func(ctx context.Context) source.Found { return source.Newest(ctx, opt.Client, p, *dir) }

	if !*headless {
		if err := showWindow(p, ui.Options{Install: opt, Newest: newest, OpenLauncher: platform.OpenLauncher, OpenPage: platform.OpenPage}); err != nil {
			fatal(err)
		}
		return
	}
	found := newest(context.Background())
	switch {
	case found.NeedsNewer:
		fmt.Println("The newest version of the pack needs a newer installer. Get it at", p.Home)
		os.Exit(1)
	case !found.Fresh:
		fmt.Println("Updates couldn't be checked just now.")
	}
	fmt.Printf("%s version %s\n", found.Pack.Name, found.Pack.VersionID)
	last := ""
	opt.OnProgress = func(p install.Progress) {
		if p.Text != last {
			fmt.Println(p.Text)
			last = p.Text
		}
	}
	res, err := install.Run(context.Background(), found.Pack, opt)
	if err != nil {
		var problem *install.Problem
		if errors.As(err, &problem) {
			fmt.Printf("%s\n%s\n(%v)\n", problem.Title, problem.Advice, problem.Err)
		} else {
			fmt.Println(err)
		}
		os.Exit(1)
	}
	fmt.Printf("Done: %d downloaded, %d already there, %d removed, %d mod settings brought over\n%s\n", res.Downloaded, res.Kept, res.Removed, res.Settings, res.GameDir)
	if res.Unsettled > 0 {
		fmt.Printf("%d mod settings couldn't be copied. Run this again before you play to give them another try.\n", res.Unsettled)
	}
}
