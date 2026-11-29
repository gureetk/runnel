// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"embed"
	"io/fs"
)

// dist is the web interface as `npm run build` in web/ wrote it. In a tree
// where it was not built, dist holds only its README.md, and the server says
// so at its address (docs/02-architecture.md, section 12).
//
//go:embed dist
var dist embed.FS

// Files is the embedded web interface.
func Files() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // dist is always there: its README.md is in the repository
	}
	return sub
}
