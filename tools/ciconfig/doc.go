// Package ciconfig holds the configuration of the CI, in .github/, to the rules that a review does not reliably
// catch: every job that downloads a browser caches it, and the others that docs/src/content/docs/project/release-process.md
// states about the workflows. It has tests only; `go test ./tools/ciconfig/` runs them, and so does `go test ./...`.
package ciconfig
