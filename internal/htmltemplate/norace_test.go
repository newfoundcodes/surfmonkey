//go:build !race

package htmltemplate

// raceBuild is false when the tests run without the race detector; see race_test.go.
const raceBuild = false
