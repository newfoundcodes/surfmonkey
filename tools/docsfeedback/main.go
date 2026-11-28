// Command docsfeedback is the collector behind the "Was this page helpful?" buttons and the search statistics of the
// documentation, and the tool that reads what it kept.
//
//	docsfeedback serve  [-addr ADDR] [-db FILE] [-origin ORIGINS] [-retention DAYS] [-rate N] [-ip-header NAME]
//	docsfeedback report [-db FILE] [-days N] [-min-votes N] [-limit N] [-json]
//
// The site is static, so something has to take the votes; this is that something, and it is made to keep as little as it can:
// the page that was voted on, yes or no, an optional comment, the words that were searched for and whether the search found
// anything, each with the day and nothing else. No address, no cookie, no identifier, no user agent. A browser that sends Do
// Not Track or Global Privacy Control is answered and not kept, and so is a search that looks like a key or an address of
// e-mail. The page does not load a script of anybody else's: it sends one request to this server, and only when the site was
// built to (DOCS_FEEDBACK_URL).
//
// It is not deployed by this repository. README.md says how to run it and what to put in front of it.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func main() { os.Exit(runUntilSignalled()) }

// runUntilSignalled is main without the exit, so that what main defers runs.
func runUntilSignalled() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return run(ctx, os.Args[1:], os.Stdout, os.Stderr)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	var err error
	switch args[0] {
	case "serve":
		err = cmdServe(ctx, args[1:], stdout, stderr)
	case "report":
		err = cmdReport(args[1:], stdout, stderr)
	case "help", "-h", "-help", "--help":
		usage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "docsfeedback: unknown command %q\n", args[0])
		usage(stderr)
		return 2
	}
	switch {
	case err == nil:
		return 0
	case errors.Is(err, flag.ErrHelp):
		return 0
	default:
		fmt.Fprintf(stderr, "docsfeedback: %v\n", err)
		return 1
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `usage:
  docsfeedback serve  [-addr ADDR] [-db FILE] [-origin ORIGINS] [-retention DAYS] [-rate N] [-ip-header NAME]
  docsfeedback report [-db FILE] [-days N] [-min-votes N] [-limit N] [-json]

serve   takes votes and searches from the pages of the documentation and keeps them (see README.md)
report  says where readers found the documentation of no use, what they wrote, and what they searched for in vain
`)
}

func newFlags(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("docsfeedback "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

// origins reads a list of origins, as https://example.com separated by commas, and refuses what is not one: an origin has a
// scheme and a host and no path, which is what a browser puts in the Origin header.
func origins(list string) ([]string, error) {
	var out []string
	for _, item := range strings.Split(list, ",") {
		item = strings.TrimRight(strings.TrimSpace(item), "/")
		if item == "" {
			continue
		}
		u, err := url.Parse(item)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return nil, fmt.Errorf("%q is not an origin (a scheme and a host, such as https://surfmonkey.newfoundcodes.com)", item)
		}
		out = append(out, u.Scheme+"://"+u.Host)
	}
	if len(out) == 0 {
		return nil, errors.New("-origin needs at least one origin")
	}
	return out, nil
}

func cmdServe(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := newFlags("serve", stderr)
	addr := fs.String("addr", "127.0.0.1:8088", "address to listen on")
	dbPath := fs.String("db", "docsfeedback.db", "SQLite file to keep what is sent in")
	origin := fs.String("origin", "https://surfmonkey.newfoundcodes.com", "origins of the sites that may send, separated by commas")
	retention := fs.Int("retention", 180, "days to keep what is sent; older rows are deleted")
	rate := fs.Int("rate", 30, "events that one client may send in a minute")
	ipHeader := fs.String("ip-header", "", "header in which a proxy in front of this server puts the address of the client (for the rate limit only; the address is never kept)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if *retention < 1 {
		return errors.New("-retention is at least one day")
	}
	list, err := origins(*origin)
	if err != nil {
		return err
	}
	store, err := OpenStore(*dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	logger := log.New(stderr, "docsfeedback: ", log.LstdFlags|log.LUTC)
	collector := NewCollector(store, Config{Origins: list, IPHeader: *ipHeader, PerMinute: *rate, Logf: logger.Printf})
	fmt.Fprintf(stdout, "docsfeedback: listening on %s, keeping what it is sent for %d days in %s, for %s\n", ln.Addr(), *retention, *dbPath, strings.Join(list, ", "))
	return serve(ctx, ln, collector, store, time.Duration(*retention)*24*time.Hour, logger)
}

// serve runs the collector on ln until ctx ends, and deletes what is older than the retention when it starts and once a day.
func serve(ctx context.Context, ln net.Listener, c *Collector, store *Store, retention time.Duration, logger *log.Logger) error {
	srv := &http.Server{
		Handler:           c,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          logger,
	}
	purge := func() {
		n, err := store.Purge(ctx, day(c.now().Add(-retention)))
		if err != nil {
			logger.Printf("could not delete what is old: %v", err)
		} else if n > 0 {
			logger.Printf("deleted %d rows older than the retention", n)
		}
	}
	purge()
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(24 * time.Hour)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				purge()
			}
		}
	}()
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	err := srv.Shutdown(shutdown)
	<-done
	return err
}

func cmdReport(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("report", stderr)
	dbPath := fs.String("db", "docsfeedback.db", "SQLite file that serve keeps what is sent in")
	days := fs.Int("days", 30, "how many days back to read")
	minVotes := fs.Int("min-votes", 3, "list a page when it has this many votes or more")
	limit := fs.Int("limit", 15, "lines in each list")
	asJSON := fs.Bool("json", false, "write JSON instead of text")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if *days < 1 || *minVotes < 1 || *limit < 1 {
		return errors.New("-days, -min-votes and -limit are at least 1")
	}
	if _, err := os.Stat(*dbPath); err != nil {
		return fmt.Errorf("there is no database at %s (docsfeedback serve makes it)", *dbPath)
	}
	store, err := OpenStore(*dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	report, err := store.Report(context.Background(), day(time.Now().Add(-time.Duration(*days-1)*24*time.Hour)), *minVotes, *limit)
	if err != nil {
		return err
	}
	if *asJSON {
		return report.WriteJSON(stdout)
	}
	return report.WriteText(stdout, *minVotes)
}
