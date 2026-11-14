//go:build bundled

package bundled

import _ "embed"

// Chrome for Testing chrome-headless-shell for windows/amd64, produced by
// `go run ./tools/bundle fetch --os windows --arch amd64`.
var (
	//go:embed assets/windows-amd64/bundle.tar.zst
	archive []byte
	//go:embed assets/windows-amd64/manifest.json
	manifestJSON []byte
)
