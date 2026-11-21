package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/version"
)

// remote is the client the operator commands (sessions, jobs, keys, reload,
// profile) use to talk to a running server. The address and key come from
// flags, then SURFMONKEY_URL / SURFMONKEY_ADMIN_KEY / SURFMONKEY_API_KEY, then
// the configuration file (its listen address and, when readable, its keys),
// so on the host itself `surfmonkey sessions list` needs no flags.
type remote struct {
	base     string
	key      string
	header   string
	client   *http.Client
	insecure bool
}

// remoteFlags registers the shared connection flags.
type remoteFlags struct {
	url      string
	key      string
	timeout  time.Duration
	insecure bool
	json     bool
}

func (f *remoteFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&f.url, "url", "", "server base URL (default SURFMONKEY_URL, then the configured listen address)")
	fs.StringVar(&f.key, "key", "", "admin API key (default SURFMONKEY_ADMIN_KEY, SURFMONKEY_API_KEY, then the configuration)")
	fs.DurationVar(&f.timeout, "timeout", 30*time.Second, "request timeout")
	fs.BoolVar(&f.insecure, "insecure", false, "skip TLS certificate verification")
	fs.BoolVar(&f.json, "json", false, "print the server's JSON instead of a table")
}

// connect resolves the flags into a client.
func (f *remoteFlags) connect(cfg *config.Config) *remote {
	base := strings.TrimSpace(f.url)
	if base == "" {
		base = strings.TrimSpace(os.Getenv("SURFMONKEY_URL"))
	}
	if base == "" && cfg != nil {
		host := cfg.Server.Host
		if host == "0.0.0.0" || host == "::" || host == "" {
			host = "127.0.0.1"
		}
		scheme := "http"
		if cfg.Server.TLS.Enabled {
			scheme = "https"
		}
		base = fmt.Sprintf("%s://%s", scheme, net.JoinHostPort(host, fmt.Sprint(cfg.Server.Port)))
	}
	base = strings.TrimRight(base, "/")
	key := strings.TrimSpace(f.key)
	if key == "" {
		key = strings.TrimSpace(os.Getenv("SURFMONKEY_ADMIN_KEY"))
	}
	if key == "" {
		key = strings.TrimSpace(os.Getenv("SURFMONKEY_API_KEY"))
	}
	if key == "" && cfg != nil {
		switch {
		case len(cfg.Security.AdminKeys) > 0:
			key = cfg.Security.AdminKeys[0]
		case len(cfg.Security.APIKeys) > 0:
			key = cfg.Security.APIKeys[0]
		}
	}
	header := "X-API-Key"
	if cfg != nil && cfg.Security.APIKeyHeader != "" {
		header = cfg.Security.APIKeyHeader
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if f.insecure {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // explicit operator choice
	}
	return &remote{base: base, key: key, header: header, client: &http.Client{Timeout: f.timeout, Transport: transport}, insecure: f.insecure}
}

// remoteError is a problem document returned by the server.
type remoteError struct {
	Status int
	Code   string
	Detail string
	Body   string
}

func (e *remoteError) Error() string {
	switch {
	case e.Code != "" && e.Detail != "":
		return fmt.Sprintf("%s: %s (HTTP %d)", e.Code, e.Detail, e.Status)
	case e.Code != "":
		return fmt.Sprintf("%s (HTTP %d)", e.Code, e.Status)
	default:
		return fmt.Sprintf("HTTP %d: %s", e.Status, strings.TrimSpace(e.Body))
	}
}

// do performs a request with a JSON body and returns the response body.
func (r *remote) do(ctx context.Context, method, path string, body any) ([]byte, http.Header, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, r.base+path, rd) //nolint:gosec // G704: the operator names the server to talk to
	if err != nil {
		return nil, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", version.UserAgent())
	if r.key != "" {
		req.Header.Set(r.header, r.key)
	}
	resp, err := r.client.Do(req) //nolint:gosec // G704: the operator names the server to talk to
	if err != nil {
		return nil, nil, fmt.Errorf("%s %s: %w", method, r.base+path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, resp.Header, err
	}
	if resp.StatusCode >= 400 {
		re := &remoteError{Status: resp.StatusCode, Body: string(data)}
		var p struct {
			Code   string `json:"code"`
			Detail string `json:"detail"`
		}
		if json.Unmarshal(data, &p) == nil {
			re.Code, re.Detail = p.Code, p.Detail
		}
		return data, resp.Header, re
	}
	return data, resp.Header, nil
}

// download streams a GET response into w.
func (r *remote) download(ctx context.Context, path string, w io.Writer) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.base+path, nil) //nolint:gosec // G704: the operator names the server to talk to
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", version.UserAgent())
	if r.key != "" {
		req.Header.Set(r.header, r.key)
	}
	resp, err := r.client.Do(req) //nolint:gosec // G704: the operator names the server to talk to
	if err != nil {
		return 0, fmt.Errorf("GET %s: %w", r.base+path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		re := &remoteError{Status: resp.StatusCode, Body: string(data)}
		var p struct {
			Code   string `json:"code"`
			Detail string `json:"detail"`
		}
		if json.Unmarshal(data, &p) == nil {
			re.Code, re.Detail = p.Code, p.Detail
		}
		return 0, re
	}
	return io.Copy(w, resp.Body)
}

// explain turns a remote error into advice for the operator.
func explain(err error) string {
	var re *remoteError
	if errors.As(err, &re) {
		switch re.Status {
		case http.StatusUnauthorized:
			return err.Error() + "\nhint: pass --key, set SURFMONKEY_ADMIN_KEY, or run on the host where the configuration file holds the keys"
		case http.StatusForbidden:
			return err.Error() + "\nhint: this needs a key with the admin scope"
		case http.StatusNotFound:
			if re.Code == "" {
				return err.Error() + "\nhint: is --url pointing at a Surfmonkey server? admin routes may be disabled (security.disableAdminApi)"
			}
		}
	}
	return err.Error()
}

// prettyJSON writes indented JSON.
func prettyJSON(w io.Writer, data []byte) {
	var buf bytes.Buffer
	if json.Indent(&buf, data, "", "  ") == nil {
		buf.WriteByte('\n')
		_, _ = w.Write(buf.Bytes())
		return
	}
	_, _ = w.Write(data)
}
