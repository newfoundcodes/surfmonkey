package main

import (
	"io"

	"github.com/newfoundcodes/surfmonkey/tools/internal/prcomment"
)

// comment tells the pull requests of a commit what the benchmarks found. A run that finds a hot path that got slower writes
// the comment, or rewrites the one that is there; a run that finds none rewrites the comment that is there so that it does
// not go on warning, and writes none where there is none.
func comment(rows []Row, hot HotPaths, rules Rules, sha, runURL string, api prcomment.API, log io.Writer) error {
	slower := slowerHot(rows, hot, rules)
	return prcomment.Sync(api, sha, renderComment(slower, rules, sha, runURL), len(slower) > 0, log)
}
