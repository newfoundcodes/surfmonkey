//go:build bundled

package bundled

import _ "embed"

// Chrome for Testing chrome-headless-shell for darwin/arm64, produced by
// `go run ./tools/bundle fetch --os darwin --arch arm64`.
var (
	//go:embed assets/darwin-arm64/bundle.tar.zst
	archive []byte
	//go:embed assets/darwin-arm64/manifest.json
	manifestJSON []byte
)
