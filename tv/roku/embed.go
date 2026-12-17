// Package roku embeds the Riskwatch Roku channel's source, so the server can
// hand out (and install) a sideload package without a build step: a Roku
// channel is just these files zipped, plus the config.json the server adds.
package roku

import (
	"embed"
	"io/fs"
)

//go:embed manifest source components images
var files embed.FS

// Files returns the channel's files (manifest at the root).
func Files() fs.FS { return files }
