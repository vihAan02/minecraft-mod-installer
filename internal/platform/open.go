package platform

import "errors"

// ErrNoLauncher means that the launcher has to be opened by hand.
var ErrNoLauncher = errors.New("the Minecraft Launcher wasn't found")
