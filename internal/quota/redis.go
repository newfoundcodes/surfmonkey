package quota

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

// Redis keeps the counters in Redis so every replica sees the same usage.
// Each window is one key (<prefix><subject>:d:<yyyymmdd>, …:m:<yyyymm>)
// that expires shortly after the window ends; a Lua script checks both
// limits and increments both counters atomically.
type Redis struct {
	client   redis.UniversalClient
	prefix   string
	timeout  time.Duration
	failOpen bool
	fallback Counter
	script   *redis.Script
	errors   atomic.Int64
}

// RedisOptions configure the Redis counter.
type RedisOptions struct {
	KeyPrefix string        // default "surfmonkey:quota:"
	Timeout   time.Duration // per command (default 200ms)
	// FailOpen lets operations through when Redis is unreachable; the
	// in-process Fallback counts them meanwhile when set.
	FailOpen bool
	Fallback Counter
}

const takeScript = `
local day = redis.call('INCRBY', KEYS[1], ARGV[3])
if day == tonumber(ARGV[3]) then redis.call('EXPIREAT', KEYS[1], ARGV[4]) end
local month = redis.call('INCRBY', KEYS[2], ARGV[3])
if month == tonumber(ARGV[3]) then redis.call('EXPIREAT', KEYS[2], ARGV[5]) end
local dl = tonumber(ARGV[1])
local ml = tonumber(ARGV[2])
local n = tonumber(ARGV[3])
if (dl > 0 and day > dl) or (ml > 0 and month > ml) then
  redis.call('DECRBY', KEYS[1], n)
  redis.call('DECRBY', KEYS[2], n)
  return {day - n, month - n, 0}
end
return {day, month, 1}
`

// NewRedis builds a counter on an existing client.
func NewRedis(client redis.UniversalClient, opts RedisOptions) *Redis {
	prefix := opts.KeyPrefix
	if prefix == "" {
		prefix = "surfmonkey:quota:"
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 200 * time.Millisecond
	}
	return &Redis{client: client, prefix: prefix, timeout: timeout, failOpen: opts.FailOpen, fallback: opts.Fallback, script: redis.NewScript(takeScript)}
}

func (r *Redis) Name() string { return "redis" }

// Errors counts failed Redis operations.
func (r *Redis) Errors() int64 { return r.errors.Load() }

func (r *Redis) keys(subject string, now time.Time) (string, string) {
	base := r.prefix + strings.ReplaceAll(subject, " ", "_")
	return base + ":d:" + dayKey(now), base + ":m:" + monthKey(now)
}

func (r *Redis) Take(ctx context.Context, subject string, limits Limits, n int64, now time.Time) (Status, bool, error) {
	if n <= 0 {
		n = 1
	}
	dk, mk := r.keys(subject, now)
	cctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	res, err := r.script.Run(cctx, r.client, []string{dk, mk}, limits.Daily, limits.Monthly, n, dayEnd(now).Add(time.Hour).Unix(), monthEnd(now).Add(time.Hour).Unix()).Slice()
	if err != nil {
		r.errors.Add(1)
		if !r.failOpen {
			return Status{Subject: subject}, false, fmt.Errorf("quota counter: %w", err)
		}
		if r.fallback != nil {
			return r.fallback.Take(ctx, subject, limits, n, now)
		}
		return Status{Subject: subject, Windows: windows(limits, 0, 0, now)}, true, nil
	}
	if len(res) != 3 {
		return Status{Subject: subject}, false, fmt.Errorf("quota counter: unexpected reply %v", res)
	}
	day, _ := res[0].(int64)
	month, _ := res[1].(int64)
	allowed, _ := res[2].(int64)
	st := Status{Subject: subject, Windows: windows(limits, day, month, now)}
	if allowed != 1 {
		switch {
		case limits.Daily > 0 && day+n > limits.Daily:
			st.Exceeded = st.Windows[0]
		default:
			st.Exceeded = st.Windows[len(st.Windows)-1]
		}
		return st, false, nil
	}
	return st, true, nil
}

func (r *Redis) Peek(ctx context.Context, subject string, limits Limits, now time.Time) (Status, error) {
	dk, mk := r.keys(subject, now)
	cctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	vals, err := r.client.MGet(cctx, dk, mk).Result()
	if err != nil {
		r.errors.Add(1)
		if r.failOpen && r.fallback != nil {
			return r.fallback.Peek(ctx, subject, limits, now)
		}
		return Status{Subject: subject}, fmt.Errorf("quota counter: %w", err)
	}
	parse := func(v any) int64 {
		s, _ := v.(string)
		var n int64
		for _, ch := range s {
			if ch < '0' || ch > '9' {
				return 0
			}
			n = n*10 + int64(ch-'0')
		}
		return n
	}
	return Status{Subject: subject, Windows: windows(limits, parse(vals[0]), parse(vals[1]), now)}, nil
}

func (r *Redis) Reset(ctx context.Context, subject string, now time.Time) error {
	dk, mk := r.keys(subject, now)
	cctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	if err := r.client.Del(cctx, dk, mk).Err(); err != nil {
		r.errors.Add(1)
		return fmt.Errorf("quota counter: %w", err)
	}
	if r.fallback != nil {
		_ = r.fallback.Reset(ctx, subject, now)
	}
	return nil
}

// Subjects scans the current month's keys; fine for admin views, not for
// hot paths.
func (r *Redis) Subjects(ctx context.Context, now time.Time) ([]string, error) {
	suffix := ":m:" + monthKey(now)
	var out []string
	iter := r.client.Scan(ctx, 0, r.prefix+"*"+suffix, 500).Iterator()
	for iter.Next(ctx) {
		k := iter.Val()
		out = append(out, strings.TrimSuffix(strings.TrimPrefix(k, r.prefix), suffix))
	}
	if err := iter.Err(); err != nil {
		return nil, fmt.Errorf("quota counter: %w", err)
	}
	return out, nil
}

func (r *Redis) Close() error { return nil }
