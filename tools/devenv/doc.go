// Package devenv has no code. Its tests keep the developer environment of the repository honest:
// the dev container, the VS Code tasks and launch configurations, the git hooks and the make
// targets that they and the workflows name. None of those can be run by `go test`, and each of
// them breaks silently (a task that names a target that was renamed, a container that has an old
// Go in it, a hook that accepts a commit that CI rejects), so the tests read the files and compare
// them with the things they refer to.
package devenv
