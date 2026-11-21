// Package redisx builds Redis clients from the server's configuration. The
// rate limiter, the quota counters and the distributed job queue share it so
// one block of settings (address, credentials, TLS, timeouts) serves all.
package redisx

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// Options describe a Redis connection.
type Options struct {
	Address  string        // host:port or a redis:// / rediss:// URL
	Username string        // optional ACL user
	Password string        // optional password
	DB       int           // logical database
	TLS      bool          // use TLS (implied by rediss:// URLs)
	Timeout  time.Duration // per command timeout
}

// ClientOptions converts Options into go-redis options.
func ClientOptions(opts Options) (*redis.Options, error) {
	addr := strings.TrimSpace(opts.Address)
	if addr == "" {
		return nil, errors.New("redis: address is required")
	}
	var ropts *redis.Options
	if strings.Contains(addr, "://") {
		parsed, err := redis.ParseURL(addr)
		if err != nil {
			return nil, fmt.Errorf("redis: %w", err)
		}
		ropts = parsed
	} else {
		ropts = &redis.Options{Addr: addr}
	}
	if opts.Username != "" {
		ropts.Username = opts.Username
	}
	if opts.Password != "" {
		ropts.Password = opts.Password
	}
	if opts.DB != 0 {
		ropts.DB = opts.DB
	}
	if opts.TLS && ropts.TLSConfig == nil {
		ropts.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	ropts.DialTimeout = 3 * time.Second
	ropts.ReadTimeout = 500 * time.Millisecond
	ropts.WriteTimeout = 500 * time.Millisecond
	if opts.Timeout > 0 && opts.Timeout > ropts.ReadTimeout {
		ropts.ReadTimeout = opts.Timeout
		ropts.WriteTimeout = opts.Timeout
	}
	ropts.MaxRetries = 1
	return ropts, nil
}

// Connect opens a client and verifies the connection with a ping.
func Connect(ctx context.Context, opts Options) (*redis.Client, error) {
	ropts, err := ClientOptions(opts)
	if err != nil {
		return nil, err
	}
	client := redis.NewClient(ropts)
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := client.Ping(pingCtx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("redis: connect to %s: %w", Redact(opts.Address), err)
	}
	return client, nil
}

// Redact hides credentials embedded in a redis:// style URL.
func Redact(addr string) string {
	if i := strings.Index(addr, "://"); i >= 0 {
		if at := strings.LastIndex(addr, "@"); at > i {
			return addr[:i+3] + "***@" + addr[at+1:]
		}
	}
	return addr
}
