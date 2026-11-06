//go:build miloui

package webui

import (
	"embed"
	"io/fs"
	"time"
)

//go:embed all:dist
var bundle embed.FS

var assets = mustSub()

func mustSub() fs.FS {
	sub, err := fs.Sub(bundle, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}

// buildTime keeps conditional requests stable within one process; embedded
// files carry no modification time of their own.
func buildTime() time.Time { return start }

var start = time.Now()
