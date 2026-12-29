//go:build embedded

package transport

import "embed"

//go:embed runner-amd64.gz runner-arm64.gz
var binaries embed.FS
