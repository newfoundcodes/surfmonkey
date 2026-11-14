//go:build bundled

package bundled

import _ "embed"

// Chrome for Testing chrome-headless-shell for linux/arm64, produced by
// `go run ./tools/bundle fetch --os linux --arch arm64`.
var (
	//go:embed assets/linux-arm64/bundle.tar.zst
	archive []byte
	//go:embed assets/linux-arm64/manifest.json
	manifestJSON []byte
)
