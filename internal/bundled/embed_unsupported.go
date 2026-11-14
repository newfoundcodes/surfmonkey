//go:build bundled && !((linux || darwin || windows) && (amd64 || arm64))

package bundled

// No Chrome for Testing build exists for this platform; a "bundled" build
// still compiles but behaves like a build without the tag.
var (
	archive      []byte
	manifestJSON []byte
)
