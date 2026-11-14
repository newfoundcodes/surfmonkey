//go:build bundled

package bundled

import _ "embed"

// Chrome for Testing chrome-headless-shell for darwin/amd64, produced by
// `go run ./tools/bundle fetch --os darwin --arch amd64`.
var (
	//go:embed assets/darwin-amd64/bundle.tar.zst
	archive []byte
	//go:embed assets/darwin-amd64/manifest.json
	manifestJSON []byte
)
