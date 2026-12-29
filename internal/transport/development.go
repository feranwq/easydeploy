//go:build !embedded

package transport

import "embed"

// Unit tests and local discovery can run before the release build.
var binaries embed.FS
