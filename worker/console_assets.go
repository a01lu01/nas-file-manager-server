package main

import (
	"embed"
	"io/fs"
)

// The embedded web client requires no extra processes or public asset host.
// Regenerate with npm ci && npm run build in worker/console.
//
//go:embed console/dist
var mediaConsoleAssets embed.FS

func consoleAssets() fs.FS {
	assets, err := fs.Sub(mediaConsoleAssets, "console/dist")
	if err != nil {
		panic(err)
	}
	return assets
}
