package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisStore keeps job records and webhook attempts in Redis so every node
// of a cluster reads the same documents. Records are versioned like the
// other stores; two indexes (creation time, expiry) back listing and purging.
type RedisStore struct {
	rdb       redis.UniversalClient
	prefix    string
	retention time.Duration
	save      *redis.Script
	closed    bool
}

// NewRedisStore builds a store on an existing client. prefix namespaces the
// keys ("surfmonkey:jobs:"); retention bounds the attempt logs.
func NewRedisStore(rdb redis.UniversalClient, prefix string, retention time.Duration) *RedisStore {
	if prefix == "" {
		prefix = "surfmonkey:jobs:"
	}
	if retention <= 0 {
		retention = 24 * time.Hour
	}
	return &RedisStore{rdb: rdb, prefix: prefix, retention: retention, save: redis.NewScript(saveScript)}
}

// saveScript writes a record unless a newer version is stored, and keeps
// the creation and expiry indexes in step.
const saveScript = `
local cur = redis.call('HGET', KEYS[1], 'version')
if cur and tonumber(cur) > tonumber(ARGV[1]) then return 0 end
redis.call('HSET', KEYS[1], 'version', ARGV[1], 'rec', ARGV[2], 'status', ARGV[3])
redis.call('ZADD', KEYS[2], ARGV[4], ARGV[6])
if ARGV[5] ~= '' then redis.call('ZADD', KEYS[3], ARGV[5], ARGV[6]) else redis.call('ZREM', KEYS[3], ARGV[6]) end
return 1
`

func (s *RedisStore) Name() string { return "redis" }

func (s *RedisStore) jobKey(id string) string      { return s.prefix + "job:" + id }
func (s *RedisStore) attemptsKey(id string) string { return s.prefix + "att:" + id }
func (s *RedisStore) indexKey() string             { return s.prefix + "idx" }
func (s *RedisStore) expiryKey() string            { return s.prefix + "exp" }

// Save implements Store.
func (s *RedisStore) Save(ctx context.Context, rec *Record) error {
	if s.closed {
		return ErrStoreClosed
	}
	if rec == nil || rec.Job == nil || rec.Job.ID == "" {
		return errors.New("record without a job")
	}
	data, err := encodeRecord(rec)
	if err != nil {
		return err
	}
	exp := ""
	if rec.Job.ExpiresAt != nil {
		exp = strconv.FormatInt(rec.Job.ExpiresAt.UnixMilli(), 10)
	}
	return s.save.Run(ctx, s.rdb, []string{s.jobKey(rec.Job.ID), s.indexKey(), s.expiryKey()},
		rec.Version, data, string(rec.Job.Status), rec.Job.CreatedAt.UnixMilli(), exp, rec.Job.ID).Err()
}

// Get loads one record; ErrNotFound when it does not exist.
func (s *RedisStore) Get(ctx context.Context, id string) (*Record, error) {
	if s.closed {
		return nil, ErrStoreClosed
	}
	raw, err := s.rdb.HGet(ctx, s.jobKey(id), "rec").Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return decodeRecord(raw)
}

// GetMany loads several records, skipping missing ones.
func (s *RedisStore) GetMany(ctx context.Context, ids []string) ([]*Record, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	pipe := s.rdb.Pipeline()
	cmds := make([]*redis.StringCmd, len(ids))
	for i, id := range ids {
		cmds[i] = pipe.HGet(ctx, s.jobKey(id), "rec")
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return nil, err
	}
	out := make([]*Record, 0, len(ids))
	for _, c := range cmds {
		raw, err := c.Bytes()
		if err != nil {
			continue
		}
		if rec, err := decodeRecord(raw); err == nil {
			out = append(out, rec)
		}
	}
	return out, nil
}

// Delete implements Store.
func (s *RedisStore) Delete(ctx context.Context, id string) error {
	if s.closed {
		return ErrStoreClosed
	}
	pipe := s.rdb.TxPipeline()
	pipe.Del(ctx, s.jobKey(id), s.attemptsKey(id))
	pipe.ZRem(ctx, s.indexKey(), id)
	pipe.ZRem(ctx, s.expiryKey(), id)
	_, err := pipe.Exec(ctx)
	return err
}

// Load implements Store: every record, newest first. Clusters do not
// rebuild local state from it, but tooling may.
func (s *RedisStore) Load(ctx context.Context) ([]*Record, error) {
	ids, err := s.rdb.ZRevRange(ctx, s.indexKey(), 0, -1).Result()
	if err != nil {
		return nil, err
	}
	return s.GetMany(ctx, ids)
}

// IDs returns up to n job ids, newest first.
func (s *RedisStore) IDs(ctx context.Context, n int64) ([]string, error) {
	if n <= 0 {
		n = 1000
	}
	return s.rdb.ZRevRange(ctx, s.indexKey(), 0, n-1).Result()
}

// Expired returns up to n ids whose retention ended before now.
func (s *RedisStore) Expired(ctx context.Context, now time.Time, n int64) ([]string, error) {
	return s.rdb.ZRangeByScore(ctx, s.expiryKey(), &redis.ZRangeBy{Min: "-inf", Max: strconv.FormatInt(now.UnixMilli(), 10), Count: n}).Result()
}

// Claim removes an id from the expiry index and reports whether this caller
// won it, so only one node purges a job.
func (s *RedisStore) Claim(ctx context.Context, id string) (bool, error) {
	n, err := s.rdb.ZRem(ctx, s.expiryKey(), id).Result()
	return n == 1, err
}

// Count reports the retained records.
func (s *RedisStore) Count(ctx context.Context) (int64, error) {
	return s.rdb.ZCard(ctx, s.indexKey()).Result()
}

// RecordAttempt implements Store.
func (s *RedisStore) RecordAttempt(ctx context.Context, a *Attempt) error {
	if s.closed {
		return ErrStoreClosed
	}
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	key := s.attemptsKey(a.JobID)
	pipe := s.rdb.TxPipeline()
	pipe.RPush(ctx, key, data)
	pipe.Expire(ctx, key, 2*s.retention)
	_, err = pipe.Exec(ctx)
	return err
}

// Attempts implements Store.
func (s *RedisStore) Attempts(ctx context.Context, id string) ([]*Attempt, error) {
	if s.closed {
		return nil, ErrStoreClosed
	}
	raws, err := s.rdb.LRange(ctx, s.attemptsKey(id), 0, -1).Result()
	if err != nil {
		return nil, err
	}
	out := make([]*Attempt, 0, len(raws))
	for _, raw := range raws {
		var a Attempt
		if err := json.Unmarshal([]byte(raw), &a); err != nil {
			return nil, fmt.Errorf("decode attempt: %w", err)
		}
		out = append(out, &a)
	}
	return out, nil
}

// Close implements Store; the client is owned by the caller.
func (s *RedisStore) Close() error {
	s.closed = true
	return nil
}
