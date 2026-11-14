//go:build bundled

package bundled

import _ "embed"

// Chrome for Testing chrome-headless-shell for windows/arm64, produced by
// `go run ./tools/bundle fetch --os windows --arch arm64`.
var (
	//go:embed assets/windows-arm64/bundle.tar.zst
	archive []byte
	//go:embed assets/windows-arm64/manifest.json
	manifestJSON []byte
)
