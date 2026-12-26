//go:build e2e

package pack

// Only test builds have this file. It points downloads at a server on the same
// machine, because the build machine may not be able to reach Modrinth.
const downloadScheme = "http"

var allowedHosts = map[string]bool{"127.0.0.1": true}
