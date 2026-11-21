package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/api"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/jobs"
)

// clock is replaced in tests so that ages are stable.
var clock = time.Now

// connectionHelp closes the usage text of every operator command.
const connectionHelp = `
Connection flags (every command that talks to a server):
  --url URL        Server base URL (default SURFMONKEY_URL, then the configured listen address)
  --key KEY        Admin API key (default SURFMONKEY_ADMIN_KEY, SURFMONKEY_API_KEY, then the configuration)
  --config FILE    Configuration file to take the address and keys from
  --timeout D      Request timeout (default 30s)
  --insecure       Skip TLS certificate verification
  --json           Print the server's JSON instead of a table

On the host that runs the server no flag is needed: the address and the
admin key come from the configuration file. Exit status: 0 on success, 1 when
the server refuses or cannot be reached, 2 on a usage error.
`

const sessionsUsage = `Usage: surfmonkey sessions <command> [flags]

Inspect and close the browser sessions of a running server (admin API).

Commands:
  list [--all]              List open sessions with their age, idle time and pages;
                            --all includes the short-lived sessions of one-shot requests
  kill ID...                Close sessions by id
  kill --all --yes          Close every session
` + connectionHelp

const jobsUsage = `Usage: surfmonkey jobs <command> [flags]

Inspect and cancel the asynchronous jobs of a running server.

Commands:
  list [--status S] [--type T] [-q TEXT] [--limit N]
                            List jobs, newest first (default 50; --limit 0 lists all)
  get ID                    Show one job
  cancel ID...              Cancel queued or running jobs
  delete ID...              Delete finished jobs and their results
  stats                     Queue counters: queued, running, workers, outcomes
` + connectionHelp

const reloadUsage = `Usage: surfmonkey reload [--dry-run] [flags]

Ask a running server to re-read its configuration and apply what can change
without a restart: the URL policy, limits, resource guard thresholds, log
level, request sampling, named keys and registered scripts. Sessions are not
touched. The answer lists what was applied and what still needs a restart.

  --dry-run                 Validate the configuration and show what a reload
                            would change, without applying anything
` + connectionHelp

// opsCall is a parsed operator command: the client, the positional arguments
// and the streams.
type opsCall struct {
	rem    *remote
	json   bool
	args   []string
	flags  *flag.FlagSet
	stdout io.Writer
	stderr io.Writer
}

// isSet reports whether a flag was given on the command line, which tells an
// omitted flag from one set to its zero value.
func (c *opsCall) isSet(name string) bool {
	found := false
	c.flags.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

// opsSetup parses the arguments of an operator command: the shared
// connection flags, the flags register adds and the positional arguments, in
// any order. When done is true the command is over with the returned status
// (help, or a usage or configuration error).
func opsSetup(name, usage string, args []string, stdout, stderr io.Writer, register func(*flag.FlagSet)) (call *opsCall, code int, done bool) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	var rf remoteFlags
	rf.register(fs)
	if register != nil {
		register(fs)
	}
	cfg, pos, err := loadConfigInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, 0, true
		}
		fmt.Fprintf(stderr, "configuration error: %v\n", err)
		return nil, 2, true
	}
	return &opsCall{rem: rf.connect(cfg), json: rf.json, args: pos, flags: fs, stdout: stdout, stderr: stderr}, 0, false
}

// fail reports an error of the server or the transport.
func (c *opsCall) fail(err error) int {
	fmt.Fprintln(c.stderr, explain(err))
	return 1
}

// call performs a request and decodes the answer into v (when not nil).
func (c *opsCall) call(method, path string, body, v any) ([]byte, error) {
	data, _, err := c.rem.do(context.Background(), method, path, body)
	if err != nil {
		return data, err
	}
	if v != nil {
		if err := json.Unmarshal(data, v); err != nil {
			return data, fmt.Errorf("unexpected answer from %s: %w", path, err)
		}
	}
	return data, nil
}

// needOperand checks that at least one operand was given.
func (c *opsCall) needOperand(what string) bool {
	if len(c.args) == 0 {
		fmt.Fprintf(c.stderr, "%s is required\n", what)
		return false
	}
	return true
}

func newTable(w io.Writer) *tabwriter.Writer { return tabwriter.NewWriter(w, 0, 4, 2, ' ', 0) }

// shortDuration renders a duration compactly: 45s, 12m, 3h12m, 2d4h.
func shortDuration(d time.Duration) string {
	if d < 0 {
		d = -d
	}
	d = d.Round(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 48*time.Hour:
		h, m := int(d/time.Hour), int(d%time.Hour/time.Minute)
		if m == 0 {
			return fmt.Sprintf("%dh", h)
		}
		return fmt.Sprintf("%dh%dm", h, m)
	}
	days, h := int(d/(24*time.Hour)), int(d%(24*time.Hour)/time.Hour)
	if h == 0 {
		return fmt.Sprintf("%dd", days)
	}
	return fmt.Sprintf("%dd%dh", days, h)
}

// ago renders how long ago a time was, or - when unset.
func ago(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return shortDuration(clock().Sub(t))
}

// until renders when a time comes: "in 2h", "expired 3m ago", or - when unset.
func until(t *time.Time) string {
	if t == nil || t.IsZero() {
		return "-"
	}
	if d := t.Sub(clock()); d > 0 {
		return "in " + shortDuration(d)
	}
	return "expired " + shortDuration(clock().Sub(*t)) + " ago"
}

// agoPtr renders how long ago an optional time was.
func agoPtr(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return ago(*t)
}

// dash replaces an empty string.
func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// listOrDash joins a list, or - when empty.
func listOrDash(l []string) string {
	if len(l) == 0 {
		return "-"
	}
	return strings.Join(l, ",")
}

// ---- sessions --------------------------------------------------------------

func cmdSessions(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, sessionsUsage)
		return 2
	}
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Fprint(stdout, sessionsUsage)
		return 0
	case "list", "ls":
		return sessionsList(args[1:], stdout, stderr)
	case "kill", "close", "rm", "delete":
		return sessionsKill(args[1:], stdout, stderr)
	}
	fmt.Fprintf(stderr, "sessions: unknown command %q\n\n%s", args[0], sessionsUsage)
	return 2
}

func sessionsList(args []string, stdout, stderr io.Writer) int {
	var all bool
	call, code, done := opsSetup("sessions list", sessionsUsage, args, stdout, stderr, func(fs *flag.FlagSet) {
		fs.BoolVar(&all, "all", false, "include the short-lived sessions of one-shot requests")
	})
	if done {
		return code
	}
	var resp api.AdminSessionsResponse
	data, err := call.call(http.MethodGet, "/api/v1/admin/sessions", nil, &resp)
	if err != nil {
		return call.fail(err)
	}
	if call.json {
		prettyJSON(stdout, data)
		return 0
	}
	hidden := 0
	tw := newTable(stdout)
	rows := 0
	for _, s := range resp.Sessions {
		if s.Ephemeral && !all {
			hidden++
			continue
		}
		if rows == 0 {
			fmt.Fprintln(tw, "ID\tNAME\tOWNER\tPAGES\tAGE\tIDLE\tEXPIRES\tNODE\tBROWSER")
		}
		rows++
		name := dash(s.Name)
		if s.Ephemeral {
			name += " (one-shot)"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\t%s\t%s\t%s\t%d\n", s.ID, name, dash(s.Owner), s.PageCount, ago(s.CreatedAt), ago(s.LastActivity), until(&s.ExpiresAt), dash(s.Node), s.Instance)
	}
	if rows == 0 {
		fmt.Fprintln(stdout, "no open sessions")
	}
	_ = tw.Flush()
	if hidden > 0 {
		fmt.Fprintf(stdout, "%d short-lived session(s) of one-shot requests not shown; --all lists them\n", hidden)
	}
	return 0
}

func sessionsKill(args []string, stdout, stderr io.Writer) int {
	var all, yes bool
	call, code, done := opsSetup("sessions kill", sessionsUsage, args, stdout, stderr, func(fs *flag.FlagSet) {
		fs.BoolVar(&all, "all", false, "close every session")
		fs.BoolVar(&yes, "yes", false, "confirm --all")
	})
	if done {
		return code
	}
	if all {
		if !yes {
			fmt.Fprintln(stderr, "sessions kill --all closes every session of the server; add --yes to confirm")
			return 2
		}
		var res api.CountResult
		data, err := call.call(http.MethodDelete, "/api/v1/admin/sessions", nil, &res)
		if err != nil {
			return call.fail(err)
		}
		if call.json {
			prettyJSON(stdout, data)
			return 0
		}
		fmt.Fprintf(stdout, "closed %d session(s)\n", res.Count)
		return 0
	}
	if !call.needOperand("a session id (or --all --yes)") {
		return 2
	}
	status := 0
	for _, id := range call.args {
		data, err := call.call(http.MethodDelete, "/api/v1/sessions/"+url.PathEscape(id), nil, nil)
		switch {
		case err != nil:
			var re *remoteError
			if errors.As(err, &re) && re.Status == http.StatusNotFound {
				fmt.Fprintf(stderr, "%s: no such session\n", id)
			} else {
				fmt.Fprintf(stderr, "%s: %s\n", id, explain(err))
			}
			status = 1
		case call.json:
			prettyJSON(stdout, data)
		default:
			fmt.Fprintf(stdout, "closed %s\n", id)
		}
	}
	return status
}

// ---- jobs ------------------------------------------------------------------

func cmdJobs(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, jobsUsage)
		return 2
	}
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Fprint(stdout, jobsUsage)
		return 0
	case "list", "ls":
		return jobsList(args[1:], stdout, stderr)
	case "get", "show", "info":
		return jobsGet(args[1:], stdout, stderr)
	case "cancel", "stop":
		return jobsCancel(args[1:], stdout, stderr, false)
	case "delete", "rm":
		return jobsCancel(args[1:], stdout, stderr, true)
	case "stats":
		return jobsStats(args[1:], stdout, stderr)
	}
	fmt.Fprintf(stderr, "jobs: unknown command %q\n\n%s", args[0], jobsUsage)
	return 2
}

func jobsList(args []string, stdout, stderr io.Writer) int {
	var status, kind, text string
	limit := 50
	call, code, done := opsSetup("jobs list", jobsUsage, args, stdout, stderr, func(fs *flag.FlagSet) {
		fs.StringVar(&status, "status", "", "comma separated statuses: queued, running, succeeded, failed, canceled")
		fs.StringVar(&kind, "type", "", "comma separated job types, e.g. screenshot,pdf")
		fs.StringVar(&text, "q", "", "text matched against id, type, callback URL, metadata and error")
		fs.IntVar(&limit, "limit", 50, "how many jobs to list (0 lists them all)")
	})
	if done {
		return code
	}
	if limit < 0 {
		fmt.Fprintln(stderr, "--limit must not be negative")
		return 2
	}
	var all []*jobs.Job
	var first api.JobListResponse
	var raw []byte
	cursor := ""
	for pages := 0; ; pages++ {
		q := url.Values{}
		if status != "" {
			q.Set("status", status)
		}
		if kind != "" {
			q.Set("type", kind)
		}
		if text != "" {
			q.Set("q", text)
		}
		want := 1000
		if limit > 0 && limit-len(all) < want {
			want = limit - len(all)
		}
		q.Set("limit", strconv.Itoa(want))
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page api.JobListResponse
		data, err := call.call(http.MethodGet, "/api/v1/jobs?"+q.Encode(), nil, &page)
		if err != nil {
			return call.fail(err)
		}
		if pages == 0 {
			first, raw = page, data
		}
		all = append(all, page.Jobs...)
		if !page.HasMore || page.NextCursor == "" || (limit > 0 && len(all) >= limit) {
			break
		}
		cursor = page.NextCursor
	}
	if limit > 0 && len(all) > limit {
		all = all[:limit]
	}
	if call.json {
		// One page keeps the server's document as it is; several pages are
		// merged into one document.
		if first.HasMore || len(all) > len(first.Jobs) {
			first.Jobs, first.Count = all, len(all)
			first.HasMore, first.NextCursor = false, ""
			merged, _ := json.Marshal(first)
			prettyJSON(stdout, merged)
		} else {
			prettyJSON(stdout, raw)
		}
		return 0
	}
	if len(all) == 0 {
		fmt.Fprintln(stdout, "no jobs match")
	} else {
		tw := newTable(stdout)
		fmt.Fprintln(tw, "ID\tTYPE\tSTATUS\tAGE\tRUN TIME\tOWNER\tERROR")
		for _, j := range all {
			errCode := "-"
			if j.Error != nil {
				errCode = j.Error.Code
			}
			run := "-"
			if j.DurationMs > 0 {
				run = (time.Duration(j.DurationMs) * time.Millisecond).Round(time.Millisecond).String()
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", j.ID, j.Type, j.Status, ago(j.CreatedAt), run, dash(j.Owner), errCode)
		}
		_ = tw.Flush()
	}
	fmt.Fprintf(stdout, "%d shown of %d matching; queue: %d queued, %d running, %d workers\n", len(all), first.Total, first.Stats.Queued, first.Stats.Running, first.Stats.Workers)
	return 0
}

func jobsGet(args []string, stdout, stderr io.Writer) int {
	call, code, done := opsSetup("jobs get", jobsUsage, args, stdout, stderr, nil)
	if done {
		return code
	}
	if !call.needOperand("a job id") {
		return 2
	}
	status := 0
	for _, id := range call.args {
		var j jobs.Job
		data, err := call.call(http.MethodGet, "/api/v1/jobs/"+url.PathEscape(id), nil, &j)
		if err != nil {
			fmt.Fprintf(stderr, "%s: %s\n", id, explain(err))
			status = 1
			continue
		}
		if call.json {
			prettyJSON(stdout, data)
			continue
		}
		printJob(stdout, &j)
	}
	return status
}

func printJob(w io.Writer, j *jobs.Job) {
	tw := newTable(w)
	row := func(k, v string) { fmt.Fprintf(tw, "%s:\t%s\n", k, v) }
	row("ID", j.ID)
	row("Type", j.Type)
	row("Status", string(j.Status))
	row("Created", fmt.Sprintf("%s ago", ago(j.CreatedAt)))
	if j.StartedAt != nil {
		row("Started", fmt.Sprintf("%s ago", ago(*j.StartedAt)))
	}
	if j.FinishedAt != nil {
		row("Finished", fmt.Sprintf("%s ago", ago(*j.FinishedAt)))
	}
	if j.DurationMs > 0 {
		row("Run time", (time.Duration(j.DurationMs) * time.Millisecond).String())
	}
	if j.Owner != "" {
		row("Owner", j.Owner)
	}
	if j.Node != "" {
		row("Node", j.Node)
	}
	if j.Attempt > 0 {
		row("Attempt", strconv.Itoa(j.Attempt))
	}
	if j.NotBefore != nil {
		row("Not before", until(j.NotBefore))
	}
	if j.Deadline != nil {
		row("Deadline", until(j.Deadline))
	}
	if j.ResultType != "" {
		row("Result", fmt.Sprintf("%s, %d bytes", j.ResultType, j.ResultSize))
	}
	if j.CallbackURL != "" {
		state := ""
		if cb := j.Callback; cb != nil {
			switch {
			case cb.Delivered:
				state = fmt.Sprintf(" (delivered after %d attempt(s))", cb.Attempts)
			case cb.Attempts > 0:
				state = fmt.Sprintf(" (not delivered after %d attempt(s): %s)", cb.Attempts, dash(cb.LastError))
			}
		}
		row("Callback", j.CallbackURL+state)
	}
	if j.Error != nil {
		row("Error", fmt.Sprintf("%s: %s", j.Error.Code, j.Error.Message))
	}
	for k, v := range j.Metadata {
		row("Metadata "+k, v)
	}
	_ = tw.Flush()
}

func jobsCancel(args []string, stdout, stderr io.Writer, remove bool) int {
	name := "jobs cancel"
	if remove {
		name = "jobs delete"
	}
	call, code, done := opsSetup(name, jobsUsage, args, stdout, stderr, nil)
	if done {
		return code
	}
	if !call.needOperand("a job id") {
		return 2
	}
	status := 0
	for _, id := range call.args {
		path := "/api/v1/jobs/" + url.PathEscape(id)
		if !remove {
			// DELETE also removes a finished job and its result; cancelling is
			// only for jobs that have not finished.
			var j jobs.Job
			if _, err := call.call(http.MethodGet, path, nil, &j); err != nil {
				fmt.Fprintf(stderr, "%s: %s\n", id, explain(err))
				status = 1
				continue
			}
			if j.Status != jobs.StatusQueued && j.Status != jobs.StatusRunning {
				fmt.Fprintf(stderr, "%s: already %s; nothing to cancel (surfmonkey jobs delete %s removes it)\n", id, j.Status, id)
				status = 1
				continue
			}
		}
		var after jobs.Job
		data, err := call.call(http.MethodDelete, path, nil, &after)
		switch {
		case err != nil:
			fmt.Fprintf(stderr, "%s: %s\n", id, explain(err))
			status = 1
		case call.json:
			prettyJSON(stdout, data)
		case remove:
			fmt.Fprintf(stdout, "deleted %s\n", id)
		default:
			fmt.Fprintf(stdout, "%s: %s\n", id, after.Status)
		}
	}
	return status
}

func jobsStats(args []string, stdout, stderr io.Writer) int {
	call, code, done := opsSetup("jobs stats", jobsUsage, args, stdout, stderr, nil)
	if done {
		return code
	}
	var st jobs.Stats
	data, err := call.call(http.MethodGet, "/api/v1/jobs/stats", nil, &st)
	if err != nil {
		return call.fail(err)
	}
	if call.json {
		prettyJSON(stdout, data)
		return 0
	}
	tw := newTable(stdout)
	fmt.Fprintf(tw, "Queued:\t%d\nRunning:\t%d\nWorkers:\t%d\n", st.Queued, st.Running, st.Workers)
	fmt.Fprintf(tw, "Submitted:\t%d\nSucceeded:\t%d\nFailed:\t%d\nCanceled:\t%d\n", st.Submitted, st.Succeeded, st.Failed, st.Canceled)
	if st.Paused {
		fmt.Fprintf(tw, "Paused:\ttrue (a resource guard is tripped; queued jobs wait)\n")
	}
	if st.Store != "" {
		fmt.Fprintf(tw, "Store:\t%s\n", st.Store)
	}
	_ = tw.Flush()
	return 0
}

// ---- reload ----------------------------------------------------------------

func cmdReload(args []string, stdout, stderr io.Writer) int {
	var dry bool
	call, code, done := opsSetup("reload", reloadUsage, args, stdout, stderr, func(fs *flag.FlagSet) {
		fs.BoolVar(&dry, "dry-run", false, "validate and show the changes without applying them")
	})
	if done {
		return code
	}
	path := "/api/v1/admin/reload"
	if dry {
		path += "?dryRun=true"
	}
	var resp api.ReloadResponse
	data, err := call.call(http.MethodPost, path, nil, &resp)
	if err != nil {
		return call.fail(err)
	}
	if call.json {
		prettyJSON(stdout, data)
		return 0
	}
	verb := "reloaded"
	if resp.DryRun {
		verb = "dry run (nothing applied)"
	}
	src := ""
	if resp.Config != "" {
		src = " from " + resp.Config
	}
	fmt.Fprintf(stdout, "%s%s: %d key(s), %d script(s)\n", verb, src, resp.Keys, resp.Scripts)
	printChanges(stdout, "applied", resp.Applied)
	printChanges(stdout, "needs a restart", resp.RestartRequired)
	if len(resp.Applied) == 0 && len(resp.RestartRequired) == 0 {
		fmt.Fprintln(stdout, "no setting changed")
	}
	return 0
}

func printChanges(w io.Writer, title string, changes []config.Change) {
	if len(changes) == 0 {
		return
	}
	fmt.Fprintf(w, "%s:\n", title)
	tw := newTable(w)
	for _, c := range changes {
		switch {
		case c.Secret:
			fmt.Fprintf(tw, "  %s\tchanged (value hidden)\n", c.Path)
		case c.Old == nil && c.New == nil:
			// Lists of objects such as security.keys are reported without values.
			fmt.Fprintf(tw, "  %s\tchanged\n", c.Path)
		default:
			fmt.Fprintf(tw, "  %s\t%s\t->\t%s\n", c.Path, formatSetting(c.Old), formatSetting(c.New))
		}
	}
	_ = tw.Flush()
}

// formatSetting renders a value of a changed setting.
func formatSetting(v any) string {
	switch x := v.(type) {
	case nil:
		return "(none)"
	case string:
		if x == "" {
			return `""`
		}
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}
