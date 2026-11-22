package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/newfoundcodes/surfmonkey/internal/mcp"
	"github.com/newfoundcodes/surfmonkey/internal/version"
)

// cmdMCP is "surfmonkey mcp": a Model Context Protocol server on standard
// input and output. Its tools send requests to the one-shot operations of the
// API, either of a private server that lives inside this process or of the
// server at --url.
func cmdMCP(args []string, stdout, stderr io.Writer) int {
	fs, bind := newFlagSet("mcp", stderr)
	var rf remoteFlags
	rf.register(bind, false)
	var maxImage, maxText, concurrency int
	bind.Int(&maxImage, "max-image-bytes")
	bind.Int(&maxText, "max-text-bytes")
	bind.Int(&concurrency, "concurrency")
	cfg, _, err := loadConfig(fs, args)
	if err != nil {
		return configFailure(err, stderr)
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "mcp: unexpected argument %q\n\n%s", fs.Arg(0), helpText(lookupCommand("mcp"), nil))
		return 2
	}
	if maxImage < 0 || maxText < 0 || rf.timeout < 0 || concurrency < 1 {
		fmt.Fprintln(stderr, "mcp: --max-image-bytes, --max-text-bytes and --timeout cannot be negative, and --concurrency is at least 1")
		return 2
	}

	// Standard output belongs to the protocol. Whatever else in this process
	// prints to it (a library, an audit log that writes to standard output)
	// goes to standard error instead, where a client keeps the log.
	protocol := stdout
	if f, ok := stdout.(*os.File); ok && f == os.Stdout {
		os.Stdout = os.Stderr
		defer func() { os.Stdout = f }()
	}

	log, _ := newLogger(cfg.Logging, stderr)
	remoteURL := strings.TrimSpace(rf.url)
	if remoteURL == "" {
		remoteURL = strings.TrimSpace(os.Getenv("SURFMONKEY_URL"))
	}
	key := strings.TrimSpace(rf.key)
	if key == "" {
		key = strings.TrimSpace(os.Getenv("SURFMONKEY_API_KEY"))
	}
	if key == "" && len(cfg.Security.APIKeys) > 0 {
		key = cfg.Security.APIKeys[0]
	}
	header := cfg.Security.APIKeyHeader
	if header == "" {
		header = "X-API-Key"
	}

	var caller mcp.Caller
	mode := "in-process"
	if remoteURL != "" {
		u, err := url.Parse(remoteURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			fmt.Fprintf(stderr, "mcp: --url must be an http or https address such as https://render.example.com, not %q\n", remoteURL)
			return 2
		}
		transport := http.DefaultTransport.(*http.Transport).Clone()
		if rf.insecure {
			transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // explicit operator choice
		}
		caller = &mcp.HTTPCaller{BaseURL: remoteURL, Key: key, KeyHeader: header, Client: &http.Client{Transport: transport}, UserAgent: version.UserAgent()}
		mode = "remote"
	} else {
		if err := cfg.Validate(); err != nil {
			fmt.Fprintf(stderr, "invalid configuration:\n%v\n", err)
			return 2
		}
		proc := &inProcessServer{cfg: cfg, log: log, name: "mcp", keepKeys: true}
		defer proc.close()
		caller = &mcp.HandlerCaller{Handler: proc.handler, Key: key, KeyHeader: header, UserAgent: version.UserAgent()}
	}

	limits := mcp.DefaultLimits()
	limits.MaxImageBytes, limits.MaxTextBytes = maxImage, maxText
	server := &mcp.Server{
		Name:        "surfmonkey",
		Title:       "Surfmonkey",
		Version:     version.Version,
		Caller:      caller,
		Limits:      limits,
		Concurrency: concurrency,
		CallTimeout: rf.timeout,
		Log:         log,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if mode == "remote" {
		log.Info("mcp server ready", "mode", mode, "server", remoteURL, "tools", len(mcp.DefaultTools()))
	} else {
		log.Info("mcp server ready", "mode", mode, "tools", len(mcp.DefaultTools()), "browser", "starts with the first tool call")
	}
	if err := server.Serve(ctx, stdinReader, protocol); err != nil {
		fmt.Fprintf(stderr, "mcp: %v\n", err)
		return 1
	}
	return 0
}
