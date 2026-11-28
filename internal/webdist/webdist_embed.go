//go:build webdist

package webdist

import (
	"embed"
	"io/fs"
)

// dist is filled by scripts/build-console.sh before a release build.
//
//go:embed all:dist
var dist embed.FS

// FS returns the embedded console rooted at dist/.
func FS() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		return nil
	}
	return sub
}
