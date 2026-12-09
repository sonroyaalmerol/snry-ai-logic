package snrymwp

import (
	"embed"
	"io/fs"
)

//go:embed workflows/mwp/CONTEXT.md workflows/mwp/stages workflows/mwp/workers adapters/pi/index.ts adapters/pi/scout.ts adapters/pi/limits.ts adapters/pi/bin.ts adapters/pi/package.json adapters/agy/README.md adapters/agy/rules/mwp.md
var FS embed.FS

func Files() fs.FS {
	return FS
}
