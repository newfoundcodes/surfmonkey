package hostcheck

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// seccompProfile is the profile that keeps a syscall filter around the
// container and still lets Chromium build its sandbox.
const seccompProfile = "https://github.com/newfoundcodes/surfmonkey/blob/main/packaging/docker/seccomp.json"

// seccomp reads the seccomp mode of this process: 0 off, 1 strict, 2 filter,
// -1 unknown.
func (c *checker) seccomp() int {
	for _, line := range strings.Split(c.read("/proc/self/status"), "\n") {
		if v, ok := strings.CutPrefix(line, "Seccomp:"); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				return n
			}
		}
	}
	return -1
}

// consequence says what a sandbox that cannot start means for the browser.
func (c *checker) consequence() string {
	if c.opts.SandboxFallback {
		return "Chromium then runs without its sandbox (browser.sandboxFallback is on)"
	}
	return "Chromium will not start while browser.sandboxFallback is off"
}

// sysctlFix is the command that sets a kernel parameter now and after a reboot.
func (c *checker) sysctlFix(key, value string) string {
	lines := []string{
		fmt.Sprintf("%ssysctl -w %s=%s", c.sudo(), key, value),
		fmt.Sprintf("echo '%s = %s' | %stee /etc/sysctl.d/60-surfmonkey.conf   (keeps it across reboots)", key, value, c.sudo()),
	}
	if c.container() != "" {
		lines = append([]string{"on the container host, because containers share its kernel settings:"}, lines...)
	}
	return strings.Join(lines, "\n")
}

// userns checks that Chromium's sandbox can create the namespaces it needs.
func (c *checker) userns(ctx context.Context) []Result {
	if !c.linux() {
		return nil
	}
	if c.opts.NoSandbox {
		return []Result{{Name: "userns", Status: Info, Detail: "not needed: browser.noSandbox is on and Chromium runs without its sandbox"}}
	}
	problem := func(what, fix string) []Result {
		return []Result{{Name: "userns", Status: Warn, Detail: what + "; " + c.consequence(), Fix: fix}}
	}
	maxNS, haveMax := c.readInt("/proc/sys/user/max_user_namespaces")
	clone, haveClone := c.readInt("/proc/sys/kernel/unprivileged_userns_clone")
	switch {
	case haveMax && maxNS == 0:
		return problem("user namespaces are switched off (user.max_user_namespaces is 0)", c.sysctlFix("user.max_user_namespaces", "15000"))
	case haveClone && clone == 0:
		return problem("unprivileged user namespaces are switched off (kernel.unprivileged_userns_clone is 0)", c.sysctlFix("kernel.unprivileged_userns_clone", "1"))
	}
	if c.env.ProbeUserns != nil {
		if err := c.env.ProbeUserns(ctx); err != nil {
			return c.usernsRefused(err)
		}
		return []Result{{Name: "userns", Status: OK, Detail: "a test process created user, PID and network namespaces, as Chromium's sandbox does"}}
	}
	detail := "unprivileged user namespaces are enabled"
	if haveMax {
		detail += fmt.Sprintf(" (user.max_user_namespaces is %d)", maxNS)
	}
	return []Result{{Name: "userns", Status: OK, Detail: detail}}
}

// usernsRefused explains a probe that the kernel turned down although the
// sysctls allow user namespaces: a container's seccomp filter or AppArmor.
func (c *checker) usernsRefused(err error) []Result {
	var why, fix string
	switch {
	case c.read("/proc/sys/kernel/apparmor_restrict_unprivileged_userns") == "1":
		why = "AppArmor restricts unprivileged user namespaces"
		fix = "see the apparmor check below"
	case c.seccomp() == 2 && c.container() != "":
		why = "the container's seccomp filter blocks them, as Docker's default profile does"
		fix = fmt.Sprintf("start the container with --security-opt seccomp=seccomp.json, using the profile from %s: Docker's allow-list plus the four calls the sandbox needs\n"+
			"or keep Docker's default profile and let Chromium run without its sandbox: browser.sandboxFallback: true", seccompProfile)
	default:
		why = "the kernel refused"
		fix = "run Surfmonkey as an unprivileged user on a host that allows user namespaces, or run without the sandbox on purpose with browser.noSandbox: true"
	}
	return []Result{{Name: "userns", Status: Warn, Detail: fmt.Sprintf("a test process could not create user namespaces (%v): %s; %s", err, why, c.consequence()), Fix: fix}}
}

// profileTarget is the executable the AppArmor profile has to name.
func (c *checker) profileTarget() string {
	exe, dir := c.opts.BrowserExe, strings.TrimRight(c.opts.BundleDir, "/")
	switch {
	case dir != "" && (exe == "" || strings.HasPrefix(exe, dir+"/")):
		// Every unpacked version lives in its own directory below dir.
		return dir + "/*/chrome-headless-shell"
	case exe != "":
		return exe
	}
	return "/path/to/chromium"
}

// apparmorFix writes the profile that grants user namespaces to the browser.
func (c *checker) apparmorFix() string {
	target := c.profileTarget()
	if strings.ContainsAny(target, " \t") {
		target = `"` + target + `"`
	}
	return fmt.Sprintf("%stee /etc/apparmor.d/surfmonkey-browser >/dev/null <<'EOF'\n"+
		"abi <abi/4.0>,\n"+
		"include <tunables/global>\n"+
		"profile surfmonkey-browser %s flags=(unconfined) {\n"+
		"  userns,\n"+
		"  include if exists <local/surfmonkey-browser>\n"+
		"}\n"+
		"EOF\n"+
		"%sapparmor_parser -r /etc/apparmor.d/surfmonkey-browser\n"+
		"or lift the restriction for the whole host: %s", c.sudo(), target, c.sudo(), strings.SplitN(c.sysctlFix("kernel.apparmor_restrict_unprivileged_userns", "0"), "\n", 2)[0])
}

// apparmor reports whether AppArmor gets in the way of the sandbox.
func (c *checker) apparmor(context.Context) []Result {
	if !c.linux() {
		return nil
	}
	if c.read("/sys/module/apparmor/parameters/enabled") != "Y" {
		return []Result{{Name: "apparmor", Status: Info, Detail: "not enabled in this kernel"}}
	}
	profile := c.read("/proc/self/attr/apparmor/current")
	if profile == "" {
		profile = c.read("/proc/self/attr/current")
	}
	state := "this process is unconfined"
	if profile != "" && !strings.HasPrefix(profile, "unconfined") {
		state = fmt.Sprintf("this process is confined by %s", profile)
	}
	if c.read("/proc/sys/kernel/apparmor_restrict_unprivileged_userns") != "1" {
		return []Result{{Name: "apparmor", Status: OK, Detail: "enabled, " + state + ", user namespaces are not restricted"}}
	}
	detail := "enabled, " + state + ", and unprivileged user namespaces are restricted (kernel.apparmor_restrict_unprivileged_userns is 1)"
	switch {
	case c.opts.NoSandbox:
		return []Result{{Name: "apparmor", Status: Info, Detail: detail + "; irrelevant while browser.noSandbox is on"}}
	case c.exists("/etc/apparmor.d/surfmonkey-browser"):
		return []Result{{Name: "apparmor", Status: OK, Detail: detail + "; /etc/apparmor.d/surfmonkey-browser grants them to the embedded browser"}}
	}
	return []Result{{Name: "apparmor", Status: Warn, Detail: detail + ", and no profile grants them to the browser; " + c.consequence(), Fix: c.apparmorFix()}}
}
