package ratelimit

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

// Allower is implemented by every limiter the server can use.
type Allower interface {
	// Allow reports whether the client may proceed and, when it may not, how
	// long it should wait.
	Allow(key string) (bool, time.Duration)
}

// RedisOptions configure a limiter shared by several Surfmonkey processes.
type RedisOptions struct {
	Address   string        // host:port of a Redis server (or a redis:// / rediss:// URL)
	Username  string        // optional ACL user
	Password  string        // optional password
	DB        int           // logical database
	KeyPrefix string        // prefix for bucket keys (default "surfmonkey:ratelimit:")
	TLS       bool          // use TLS (implied by rediss:// URLs)
	Timeout   time.Duration // per command timeout (default 200ms)
	// FailOpen lets requests through when Redis is unreachable instead of
	// rejecting them. The in-process Fallback, when set, takes over meanwhile.
	FailOpen bool
	Fallback *Limiter
}

// RedisLimiter is a token bucket limiter whose state lives in Redis, so the
// limit applies across replicas behind a load balancer. The bucket is updated
// atomically by a Lua script (one round trip per decision).
type RedisLimiter struct {
	client   redis.UniversalClient
	rps      float64
	burst    int
	prefix   string
	timeout  time.Duration
	failOpen bool
	fallback *Limiter
	script   *redis.Script
	errors   atomic.Int64
	now      func() time.Time
}

// tokenBucket refills and takes one token. KEYS[1] is the bucket, ARGV: rate
// (tokens/s), burst, now (µs), cost. Returns {allowed, wait_µs}.
const tokenBucket = `
local key = KEYS[1]
local rate = tonumber(ARGV[1])
local burst = tonumber(ARGV[2])
local now = tonumber(ARGV[3])
local cost = tonumber(ARGV[4])
local b = redis.call('HMGET', key, 'tokens', 'ts')
local tokens = tonumber(b[1])
local ts = tonumber(b[2])
if tokens == nil then tokens = burst; ts = now end
local elapsed = math.max(0, now - ts)
tokens = math.min(burst, tokens + elapsed * rate / 1000000)
local allowed = 0
local wait = 0
if tokens >= cost then
  tokens = tokens - cost
  allowed = 1
else
  wait = math.ceil((cost - tokens) * 1000000 / rate)
end
redis.call('HSET', key, 'tokens', tokens, 'ts', now)
local ttl = math.ceil(burst / rate) + 1
if ttl < 1 then ttl = 1 end
redis.call('EXPIRE', key, ttl)
return {allowed, wait}
`

// NewRedis connects to Redis and returns a shared limiter. The connection is
// verified with a PING so misconfiguration surfaces at start-up.
func NewRedis(ctx context.Context, rps float64, burst int, opts RedisOptions) (*RedisLimiter, error) {
	if burst <= 0 {
		burst = 1
	}
	if rps <= 0 {
		return nil, errors.New("redis rate limiter: requestsPerSecond must be positive")
	}
	ropts, err := redisOptions(opts)
	if err != nil {
		return nil, err
	}
	client := redis.NewClient(ropts)
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := client.Ping(pingCtx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("redis rate limiter: connect to %s: %w", opts.Address, err)
	}
	prefix := opts.KeyPrefix
	if prefix == "" {
		prefix = "surfmonkey:ratelimit:"
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 200 * time.Millisecond
	}
	return &RedisLimiter{
		client:   client,
		rps:      rps,
		burst:    burst,
		prefix:   prefix,
		timeout:  timeout,
		failOpen: opts.FailOpen,
		fallback: opts.Fallback,
		script:   redis.NewScript(tokenBucket),
		now:      time.Now,
	}, nil
}

func redisOptions(opts RedisOptions) (*redis.Options, error) {
	addr := strings.TrimSpace(opts.Address)
	if addr == "" {
		return nil, errors.New("redis rate limiter: address is required")
	}
	var ropts *redis.Options
	if strings.Contains(addr, "://") {
		parsed, err := redis.ParseURL(addr)
		if err != nil {
			return nil, fmt.Errorf("redis rate limiter: %w", err)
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
	ropts.MaxRetries = 1
	return ropts, nil
}

// Allow implements Allower. Redis errors are counted; depending on FailOpen
// the request is allowed (optionally rate limited by the in-process
// fallback) or rejected with a one second retry hint.
func (r *RedisLimiter) Allow(key string) (bool, time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), r.timeout)
	defer cancel()
	now := r.now().UnixMicro()
	res, err := r.script.Run(ctx, r.client, []string{r.prefix + key}, r.rps, r.burst, now, 1).Slice()
	if err != nil || len(res) != 2 {
		r.errors.Add(1)
		if r.fallback != nil {
			return r.fallback.Allow(key)
		}
		if r.failOpen {
			return true, 0
		}
		return false, time.Second
	}
	allowed, _ := res[0].(int64)
	waitMicros, _ := res[1].(int64)
	if allowed == 1 {
		return true, 0
	}
	wait := time.Duration(waitMicros) * time.Microsecond
	if wait <= 0 {
		wait = time.Second
	}
	return false, wait
}

// Errors returns how many decisions failed because Redis was unreachable.
func (r *RedisLimiter) Errors() int64 { return r.errors.Load() }

// Close releases the Redis connection.
func (r *RedisLimiter) Close() error { return r.client.Close() }
