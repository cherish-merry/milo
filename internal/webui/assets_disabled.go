//go:build !miloui

package webui

import (
	"io/fs"
	"time"
)

var assets fs.FS

func buildTime() time.Time { return time.Time{} }
