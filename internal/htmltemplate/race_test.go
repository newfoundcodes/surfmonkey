//go:build race

package htmltemplate

// raceBuild is true when the tests run under the race detector, which makes the template engine 10 to 20 times
// slower: a test of how long something takes is not run with it.
const raceBuild = true
