package hostcheck

import (
	"context"
	"fmt"
	"strings"
)

// minOpenFiles is the least a server with the default settings needs.
const minOpenFiles = 4096

// files checks the limit of open files, which every client connection, every
// browser connection and every stored file uses one of.
func (c *checker) files(context.Context) []Result {
	if c.env.Nofile == nil {
		return nil
	}
	soft, hard, err := c.env.Nofile()
	if err != nil {
		return nil
	}
	want := uint64(minOpenFiles)
	if n := uint64(max(c.opts.MaxSessions, 0))*8 + 1024; n > want {
		want = n
	}
	detail := fmt.Sprintf("%d open files allowed (hard limit %d)", soft, hard)
	if soft >= want {
		return []Result{{Name: "files", Status: OK, Detail: detail}}
	}
	return []Result{{Name: "files", Status: Warn, Fix: c.nofileFix(),
		Detail: fmt.Sprintf("%s; with sessions.max at %d the server wants at least %d, and connections fail with \"too many open files\" when it runs out", detail, c.opts.MaxSessions, want)}}
}

// nofileFix says how to raise the limit where this process runs.
func (c *checker) nofileFix() string {
	switch {
	case c.container() != "":
		return "start the container with --ulimit nofile=65536:65536 (Compose: ulimits: {nofile: {soft: 65536, hard: 65536}}); Kubernetes takes the limit from the container runtime, raise LimitNOFILE of its service on the node"
	case c.systemd():
		return strings.Join([]string{
			c.sudo() + "systemctl edit surfmonkey   and add\n[Service]\nLimitNOFILE=65536",
			c.sudo() + "systemctl restart surfmonkey",
		}, "\n")
	}
	return strings.Join([]string{
		"ulimit -n 65536   before starting Surfmonkey, in the same shell",
		"raise the hard limit if that is refused: echo 'surfmonkey - nofile 65536' | " + c.sudo() + "tee /etc/security/limits.d/surfmonkey.conf, then log in again",
	}, "\n")
}
