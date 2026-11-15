package jobs

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// S3Options configure the S3-compatible result store. Only the operations
// the store needs (PutObject, GetObject, DeleteObject and pre-signed GET
// URLs) are implemented, with AWS Signature Version 4, so no SDK is required
// and MinIO, Ceph, R2, B2 and friends work the same way.
type S3Options struct {
	Endpoint     string // https://s3.eu-central-1.amazonaws.com or http://minio:9000
	Region       string
	Bucket       string
	Prefix       string
	AccessKey    string
	SecretKey    string
	SessionToken string
	PathStyle    bool // bucket in the path instead of the host
	PublicBase   string
	Client       *http.Client
	Now          func() time.Time
}

type s3Store struct {
	o        S3Options
	client   *http.Client
	endpoint *url.URL
	now      func() time.Time
}

// NewS3Store validates the options and returns the store.
func NewS3Store(o S3Options) (ResultStore, error) {
	if o.Endpoint == "" || o.Bucket == "" {
		return nil, errors.New("s3 endpoint and bucket are required")
	}
	if o.AccessKey == "" || o.SecretKey == "" {
		return nil, errors.New("s3 access key and secret key are required")
	}
	u, err := url.Parse(o.Endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid s3 endpoint %q", o.Endpoint)
	}
	if o.Region == "" {
		o.Region = "us-east-1"
	}
	o.Prefix = strings.Trim(o.Prefix, "/")
	st := &s3Store{o: o, endpoint: u, client: o.Client, now: o.Now}
	if st.client == nil {
		st.client = &http.Client{Timeout: 60 * time.Second}
	}
	if st.now == nil {
		st.now = time.Now
	}
	return st, nil
}

func (s *s3Store) Name() string { return "s3" }

// key builds the object key for a job id.
func (s *s3Store) key(id, extension string) string {
	name := id
	if extension != "" {
		name += "." + extension
	}
	if s.o.Prefix != "" {
		return s.o.Prefix + "/" + name
	}
	return name
}

// objectURL builds the request URL for a key.
func (s *s3Store) objectURL(key string) *url.URL {
	u := *s.endpoint
	escaped := escapeKey(key)
	if s.o.PathStyle {
		u.Path = "/" + s.o.Bucket + "/" + key
		u.RawPath = "/" + s.o.Bucket + "/" + escaped
	} else {
		u.Host = s.o.Bucket + "." + s.endpoint.Host
		u.Path = "/" + key
		u.RawPath = "/" + escaped
	}
	return &u
}

// escapeKey percent-encodes an object key per the S3 canonical rules
// (slashes kept).
func escapeKey(key string) string {
	parts := strings.Split(key, "/")
	for i, p := range parts {
		parts[i] = awsEscape(p)
	}
	return strings.Join(parts, "/")
}

// awsEscape is URI encoding as AWS wants it: unreserved characters stay,
// everything else becomes %XX with upper-case hex.
func awsEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}

func (s *s3Store) Put(ctx context.Context, id string, data []byte, contentType, extension string) (string, error) {
	key := s.key(id, extension)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, s.objectURL(key).String(), bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.ContentLength = int64(len(data))
	req.Header.Set("x-amz-meta-surfmonkey-job", id)
	s.sign(req, data)
	resp, err := s.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("s3 put: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("s3 put %s: %s: %s", key, resp.Status, strings.TrimSpace(string(msg)))
	}
	return "s3://" + s.o.Bucket + "/" + key, nil
}

// Get fetches an object by the reference Put returned.
func (s *s3Store) Get(ctx context.Context, ref string) ([]byte, string, error) {
	key := s.keyFromRef(ref)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.objectURL(key).String(), nil)
	if err != nil {
		return nil, "", err
	}
	s.sign(req, nil)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("s3 get: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return nil, "", ErrResultMissing
	}
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, "", fmt.Errorf("s3 get %s: %s: %s", key, resp.Status, strings.TrimSpace(string(msg)))
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("s3 read: %w", err)
	}
	return data, resp.Header.Get("Content-Type"), nil
}

// Delete removes an object by reference.
func (s *s3Store) Delete(ctx context.Context, ref string) error {
	key := s.keyFromRef(ref)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, s.objectURL(key).String(), nil)
	if err != nil {
		return err
	}
	s.sign(req, nil)
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("s3 delete: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("s3 delete %s: %s", key, resp.Status)
	}
	return nil
}

// keyFromRef turns "s3://bucket/key" (or a bare key) into the object key.
func (s *s3Store) keyFromRef(ref string) string {
	if strings.HasPrefix(ref, "s3://") {
		rest := strings.TrimPrefix(ref, "s3://")
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			return rest[i+1:]
		}
		return rest
	}
	return ref
}

// URL returns a pre-signed GET URL valid for ttl.
func (s *s3Store) URL(_ context.Context, ref string, ttl time.Duration) (string, bool) {
	key := s.keyFromRef(ref)
	if ttl <= 0 {
		ttl = time.Hour
	}
	if ttl > 7*24*time.Hour {
		ttl = 7 * 24 * time.Hour
	}
	u := s.objectURL(key)
	now := s.now().UTC()
	amzDate := now.Format("20060102T150405Z")
	scope := now.Format("20060102") + "/" + s.o.Region + "/s3/aws4_request"
	q := url.Values{}
	q.Set("X-Amz-Algorithm", "AWS4-HMAC-SHA256")
	q.Set("X-Amz-Credential", s.o.AccessKey+"/"+scope)
	q.Set("X-Amz-Date", amzDate)
	q.Set("X-Amz-Expires", strconv.Itoa(int(ttl.Seconds())))
	q.Set("X-Amz-SignedHeaders", "host")
	if s.o.SessionToken != "" {
		q.Set("X-Amz-Security-Token", s.o.SessionToken)
	}
	canonicalQuery := canonicalQueryString(q)
	canonical := strings.Join([]string{http.MethodGet, u.EscapedPath(), canonicalQuery, "host:" + u.Host + "\n", "host", "UNSIGNED-PAYLOAD"}, "\n")
	stringToSign := strings.Join([]string{"AWS4-HMAC-SHA256", amzDate, scope, hexSHA256([]byte(canonical))}, "\n")
	sig := hex.EncodeToString(hmacSHA256(s.signingKey(now), []byte(stringToSign)))
	u.RawQuery = canonicalQuery + "&X-Amz-Signature=" + sig
	if s.o.PublicBase != "" {
		if pub, err := url.Parse(s.o.PublicBase); err == nil {
			u.Scheme, u.Host = pub.Scheme, pub.Host
		}
	}
	return u.String(), true
}

// sign adds AWS Signature Version 4 headers to req.
func (s *s3Store) sign(req *http.Request, body []byte) {
	now := s.now().UTC()
	amzDate := now.Format("20060102T150405Z")
	payloadHash := hexSHA256(body)
	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("x-amz-content-sha256", payloadHash)
	req.Header.Set("host", req.URL.Host)
	if s.o.SessionToken != "" {
		req.Header.Set("x-amz-security-token", s.o.SessionToken)
	}
	var names []string
	canonicalHeaders := map[string]string{}
	for name, vals := range req.Header {
		lower := strings.ToLower(name)
		if lower == "host" || strings.HasPrefix(lower, "x-amz-") || lower == "content-type" {
			names = append(names, lower)
			canonicalHeaders[lower] = strings.TrimSpace(strings.Join(vals, ","))
		}
	}
	sort.Strings(names)
	var ch strings.Builder
	for _, n := range names {
		ch.WriteString(n + ":" + canonicalHeaders[n] + "\n")
	}
	signedHeaders := strings.Join(names, ";")
	canonical := strings.Join([]string{req.Method, req.URL.EscapedPath(), canonicalQueryString(req.URL.Query()), ch.String(), signedHeaders, payloadHash}, "\n")
	scope := now.Format("20060102") + "/" + s.o.Region + "/s3/aws4_request"
	stringToSign := strings.Join([]string{"AWS4-HMAC-SHA256", amzDate, scope, hexSHA256([]byte(canonical))}, "\n")
	sig := hex.EncodeToString(hmacSHA256(s.signingKey(now), []byte(stringToSign)))
	req.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s", s.o.AccessKey, scope, signedHeaders, sig))
	req.Header.Del("host")
}

func (s *s3Store) signingKey(now time.Time) []byte {
	return deriveSigningKey(s.o.SecretKey, now.Format("20060102"), s.o.Region, "s3")
}

// deriveSigningKey implements the SigV4 key derivation chain.
func deriveSigningKey(secret, date, region, service string) []byte {
	k := hmacSHA256([]byte("AWS4"+secret), []byte(date))
	k = hmacSHA256(k, []byte(region))
	k = hmacSHA256(k, []byte(service))
	return hmacSHA256(k, []byte("aws4_request"))
}

func canonicalQueryString(q url.Values) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		vals := append([]string{}, q[k]...)
		sort.Strings(vals)
		for _, v := range vals {
			parts = append(parts, awsEscape(k)+"="+awsEscape(v))
		}
	}
	return strings.Join(parts, "&")
}

func hexSHA256(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return mac.Sum(nil)
}
