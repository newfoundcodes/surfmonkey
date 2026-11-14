//go:build bundled

package bundled

import _ "embed"

// Chrome for Testing chrome-headless-shell for linux/amd64, produced by
// `go run ./tools/bundle fetch --os linux --arch amd64`.
var (
	//go:embed assets/linux-amd64/bundle.tar.zst
	archive []byte
	//go:embed assets/linux-amd64/manifest.json
	manifestJSON []byte
)
