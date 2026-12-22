// Package fixtures contains synthetic, reproducible test archives.
package fixtures

import "embed"

//go:generate go run ./generate

//go:embed testdata/*.mdz
var Files embed.FS
