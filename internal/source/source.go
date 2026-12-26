// Package source finds the newest pack. A saved installer stays useful that
// way: it brings whatever the pack is today, not what it was when the
// installer was built.
package source

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"modpackinstaller/internal/install"
	"modpackinstaller/pack"
)

// Found is the pack to offer.
type Found struct {
	Pack *pack.Pack
	// Fresh is true when it's known to be the newest one.
	Fresh bool
	// NeedsNewer means that the newest pack can't be installed by this
	// installer. Pack is then the best one that can.
	NeedsNewer bool
}

const (
	maxPack = 64 << 20
	patient = 20 * time.Second
	tries   = 2
)

// Newest asks for the newest pack. When that can't be reached, it settles for
// the one installed last or the one built into this installer.
func Newest(ctx context.Context, client *http.Client, builtIn *pack.Pack, minecraftDir string) Found {
	var err error
	for range tries {
		var p *pack.Pack
		if p, err = fetch(ctx, client, builtIn.Updates); err == nil && p.ID == builtIn.ID {
			return Found{Pack: p, Fresh: true}
		}
		if err == nil || errors.Is(err, pack.ErrNewerInstaller) || ctx.Err() != nil {
			break
		}
	}
	best := builtIn
	if kept := install.KeptPack(minecraftDir, builtIn); kept != nil {
		if p, err := pack.Open(kept); err == nil && p.ID == builtIn.ID && !Older(p.VersionID, builtIn.VersionID) {
			best = p
		}
	}
	return Found{Pack: best, NeedsNewer: errors.Is(err, pack.ErrNewerInstaller)}
}

// Older compares the numbers the build gives each new pack.
func Older(a, b string) bool {
	x, errX := strconv.Atoi(a)
	y, errY := strconv.Atoi(b)
	return errX == nil && errY == nil && x < y
}

func fetch(ctx context.Context, client *http.Client, from string) (*pack.Pack, error) {
	if from == "" {
		return nil, errors.New("this installer has nowhere to look for updates")
	}
	ctx, cancel := context.WithTimeout(ctx, patient)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, from, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "fabric-modpack-installer/1.0")
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the server answered %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxPack+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxPack {
		return nil, errors.New("the pack is too big")
	}
	return pack.Open(b)
}
