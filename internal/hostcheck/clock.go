package hostcheck

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// clockSkew is how far the clock may be off NTP time before it is reported.
const clockSkew = time.Second

// clock checks that the system clock is set and kept in sync. TLS
// certificates, tokens, signed webhooks and key expiry all depend on it.
func (c *checker) clock(ctx context.Context) []Result {
	if !c.linux() || c.env.Now == nil {
		return nil
	}
	now := c.env.Now()
	if c.env.ExeModTime != nil {
		if built, err := c.env.ExeModTime(); err == nil && now.Before(built.Add(-24*time.Hour)) {
			return []Result{{Name: "clock", Status: Warn, Fix: c.clockFix(false),
				Detail: fmt.Sprintf("the clock says %s, which is before this executable was built (%s): it is probably not set, and TLS certificates will look not yet valid", now.UTC().Format("2006-01-02"), built.UTC().Format("2006-01-02"))}}
		}
	}
	state, detail, offset := c.syncState(ctx)
	switch {
	case state == syncYes && offset > clockSkew:
		return []Result{{Name: "clock", Status: Warn, Detail: fmt.Sprintf("%s, but %s off NTP time", detail, offset.Round(time.Millisecond)), Fix: c.clockFix(strings.Contains(detail, "chrony"))}}
	case state == syncYes:
		return []Result{{Name: "clock", Status: OK, Detail: detail}}
	case state == syncNo:
		return []Result{{Name: "clock", Status: Warn, Fix: c.clockFix(strings.Contains(detail, "chrony")),
			Detail: detail + "; TLS certificates, tokens, signed webhooks and key expiry depend on the clock"}}
	case c.container() != "":
		return []Result{{Name: "clock", Status: Info, Detail: "containers use the host's clock; keep NTP running on the host"}}
	}
	return []Result{{Name: "clock", Status: Info, Detail: "cannot tell whether the clock is synchronised (neither timedatectl nor chronyc answered)"}}
}

type syncResult int

const (
	syncUnknown syncResult = iota
	syncYes
	syncNo
)

// syncState asks systemd, then chrony, whether the clock follows NTP time.
// offset is only known for chrony.
func (c *checker) syncState(ctx context.Context) (state syncResult, detail string, offset time.Duration) {
	if c.env.Run == nil || c.env.LookPath == nil {
		return syncUnknown, "", 0
	}
	if _, err := c.env.LookPath("timedatectl"); err == nil {
		if out, err := c.env.Run(ctx, "timedatectl", "show", "-p", "NTPSynchronized"); err == nil {
			switch strings.TrimSpace(out) {
			case "NTPSynchronized=yes":
				return syncYes, "synchronised with NTP (timedatectl)", 0
			case "NTPSynchronized=no":
				return syncNo, "not synchronised with NTP (timedatectl: NTPSynchronized=no)", 0
			}
		}
	}
	if _, err := c.env.LookPath("chronyc"); err == nil {
		if out, err := c.env.Run(ctx, "chronyc", "tracking"); err == nil {
			leap, off := parseChrony(out)
			switch {
			case strings.EqualFold(leap, "Normal") || strings.EqualFold(leap, "Insert second") || strings.EqualFold(leap, "Delete second"):
				return syncYes, "synchronised with NTP (chrony)", off
			case leap != "":
				return syncNo, fmt.Sprintf("not synchronised with NTP (chrony: %s)", strings.ToLower(leap)), 0
			}
		}
	}
	if c.exists("/run/systemd/timesync/synchronized") {
		return syncYes, "synchronised with NTP (systemd-timesyncd)", 0
	}
	return syncUnknown, "", 0
}

// parseChrony reads the leap status and the size of the clock error from the
// output of `chronyc tracking`.
func parseChrony(out string) (leap string, offset time.Duration) {
	for _, line := range strings.Split(out, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		switch strings.TrimSpace(key) {
		case "Leap status":
			leap = val
		case "System time":
			if f := strings.Fields(val); len(f) > 0 {
				if secs, err := strconv.ParseFloat(f[0], 64); err == nil {
					offset = time.Duration(math.Abs(secs) * float64(time.Second))
				}
			}
		}
	}
	return leap, offset
}

// clockFix says how to set the clock and keep it synchronised.
func (c *checker) clockFix(chrony bool) string {
	var lines []string
	if c.container() != "" {
		lines = append(lines, "on the container host, which provides the clock:")
	}
	if chrony {
		return strings.Join(append(lines, c.sudo()+"chronyc makestep   (steps the clock now)", c.sudo()+"systemctl enable --now chrony   (chronyd on RHEL and Fedora)"), "\n")
	}
	return strings.Join(append(lines, c.sudo()+"timedatectl set-ntp true", "or install an NTP client: apt-get install -y chrony   (dnf install -y chrony on RHEL and Fedora)"), "\n")
}
