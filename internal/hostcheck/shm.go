package hostcheck

import (
	"context"
	"fmt"
	"strings"
)

// recommendedShm is the /dev/shm size below which large pages and several
// tabs start to crash renderers. Docker's default is 64 MiB.
const recommendedShm = 512 << 20

// shm checks the shared memory Chromium keeps its rendering buffers in.
func (c *checker) shm(context.Context) []Result {
	if !c.linux() || c.env.Statfs == nil {
		return nil
	}
	for _, arg := range c.opts.BrowserArgs {
		if arg == "--disable-dev-shm-usage" {
			return []Result{{Name: "shm", Status: Info, Detail: "not used: browser.args has --disable-dev-shm-usage, so Chromium keeps its buffers in /tmp"}}
		}
	}
	total, free, err := c.env.Statfs("/dev/shm")
	if err != nil {
		return []Result{{Name: "shm", Status: Warn, Detail: fmt.Sprintf("/dev/shm is not available (%v); Chromium keeps its rendering buffers there", err), Fix: c.shmFix()}}
	}
	detail := fmt.Sprintf("/dev/shm has %s, %s free", humanBytes(total), humanBytes(free))
	switch {
	case total < recommendedShm:
		return []Result{{Name: "shm", Status: Warn, Fix: c.shmFix(), Detail: fmt.Sprintf("%s; large pages and several tabs crash renderers when it runs out (use %s or more)", detail, humanBytes(recommendedShm))}}
	case c.opts.MinFreeShmBytes > 0 && free < uint64(c.opts.MinFreeShmBytes):
		return []Result{{Name: "shm", Status: Warn, Detail: fmt.Sprintf("%s; that is below limits.guards.minFreeShmBytes (%s), so the server refuses new work with insufficient_resources", detail, humanBytes(uint64(c.opts.MinFreeShmBytes))),
			Fix: "see what fills it with `ls -lhS /dev/shm | head`; leftovers of crashed browsers (org.chromium.*) can be deleted while Surfmonkey is stopped\n" + c.shmFix()}}
	}
	return []Result{{Name: "shm", Status: OK, Detail: detail}}
}

// shmFix says how to get a larger /dev/shm where this process runs.
func (c *checker) shmFix() string {
	var lines []string
	switch kind := c.container(); kind {
	case "":
		lines = append(lines, fmt.Sprintf("%smount -o remount,size=1g /dev/shm   (keep it across reboots with `tmpfs /dev/shm tmpfs defaults,size=1g 0 0` in /etc/fstab)", c.sudo()))
	case "kubernetes":
		lines = append(lines, "mount a memory volume at /dev/shm: volumes: [{name: dshm, emptyDir: {medium: Memory, sizeLimit: 1Gi}}], volumeMounts: [{name: dshm, mountPath: /dev/shm}]")
	default:
		lines = append(lines, "start the container with --shm-size=1g (Compose: shm_size: 1gb)")
	}
	lines = append(lines, `or set browser.args: ["--disable-dev-shm-usage"] so Chromium keeps its buffers in /tmp instead`)
	return strings.Join(lines, "\n")
}
