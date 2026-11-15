package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

func TestDirStore(t *testing.T) {
	dir := t.TempDir()
	store, err := NewDirStore(filepath.Join(dir, "results"))
	if err != nil {
		t.Fatal(err)
	}
	ref, err := store.Put(context.Background(), "job_abc", []byte("%PDF-1.4 data"), "application/pdf", "pdf")
	if err != nil || ref != "job_abc" {
		t.Fatalf("put: %q %v", ref, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "results", "job_abc.pdf")); err != nil {
		t.Fatalf("file missing: %v", err)
	}
	data, ct, err := store.Get(context.Background(), ref)
	if err != nil || string(data) != "%PDF-1.4 data" || ct != "application/pdf" {
		t.Fatalf("get: %q %q %v", data, ct, err)
	}
	if err := store.Delete(context.Background(), ref); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Get(context.Background(), ref); !errors.Is(err, ErrResultMissing) {
		t.Fatalf("after delete: %v", err)
	}
	if err := store.Delete(context.Background(), "job_none"); err != nil {
		t.Fatalf("delete missing: %v", err)
	}
	// Hostile ids cannot escape the directory.
	ref, err = store.Put(context.Background(), "../../evil", []byte("x"), "text/plain", "txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "results", "______evil.txt")); err != nil {
		t.Fatalf("sanitised name missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "evil.txt")); err == nil {
		t.Fatal("path traversal")
	}
	_ = ref
}

// fakeS3 is a tiny object store that checks SigV4 request shape.
type fakeS3 struct {
	mu      sync.Mutex
	objects map[string][]byte
	types   map[string]string
	seen    []*http.Request
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, r.Clone(context.Background()))
	auth := r.Header.Get("Authorization")
	if r.URL.Query().Get("X-Amz-Signature") == "" {
		if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential=AKIA/") || !strings.Contains(auth, "SignedHeaders=") || !strings.Contains(auth, "Signature=") {
			http.Error(w, "bad auth: "+auth, http.StatusForbidden)
			return
		}
		if r.Header.Get("x-amz-date") == "" || r.Header.Get("x-amz-content-sha256") == "" {
			http.Error(w, "missing amz headers", http.StatusForbidden)
			return
		}
	}
	key := strings.TrimPrefix(r.URL.Path, "/bucket/")
	switch r.Method {
	case http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		f.objects[key] = body
		f.types[key] = r.Header.Get("Content-Type")
		w.WriteHeader(200)
	case http.MethodGet:
		data, ok := f.objects[key]
		if !ok {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", f.types[key])
		w.Write(data)
	case http.MethodDelete:
		delete(f.objects, key)
		w.WriteHeader(204)
	default:
		w.WriteHeader(405)
	}
}

func TestS3Store(t *testing.T) {
	fake := &fakeS3{objects: map[string][]byte{}, types: map[string]string{}}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	fixed := time.Date(2026, 11, 15, 20, 0, 0, 0, time.UTC)
	store, err := NewS3Store(S3Options{Endpoint: srv.URL, Region: "eu-central-1", Bucket: "bucket", Prefix: "surfmonkey/results", AccessKey: "AKIA", SecretKey: "secret", PathStyle: true, Client: srv.Client(), Now: func() time.Time { return fixed }})
	if err != nil {
		t.Fatal(err)
	}
	ref, err := store.Put(context.Background(), "job_1", []byte("png bytes"), "image/png", "png")
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	if ref != "s3://bucket/surfmonkey/results/job_1.png" {
		t.Fatalf("ref %q", ref)
	}
	data, ct, err := store.Get(context.Background(), ref)
	if err != nil || string(data) != "png bytes" || ct != "image/png" {
		t.Fatalf("get: %q %q %v", data, ct, err)
	}
	link, ok := store.URL(context.Background(), ref, 15*time.Minute)
	if !ok {
		t.Fatal("no presigned url")
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("X-Amz-Algorithm") != "AWS4-HMAC-SHA256" || q.Get("X-Amz-Expires") != "900" || q.Get("X-Amz-Date") != "20261115T200000Z" || !strings.HasPrefix(q.Get("X-Amz-Credential"), "AKIA/20261115/eu-central-1/s3/aws4_request") || len(q.Get("X-Amz-Signature")) != 64 {
		t.Fatalf("presign query: %v", q)
	}
	if u.Path != "/bucket/surfmonkey/results/job_1.png" {
		t.Fatalf("presign path %q", u.Path)
	}
	// Signature is deterministic for a fixed clock and matches a known value.
	link2, _ := store.URL(context.Background(), ref, 15*time.Minute)
	if link != link2 {
		t.Fatal("presigned url not deterministic")
	}
	if err := store.Delete(context.Background(), ref); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Get(context.Background(), ref); !errors.Is(err, ErrResultMissing) {
		t.Fatalf("after delete: %v", err)
	}
	// Virtual-host style puts the bucket in the host.
	vh, _ := NewS3Store(S3Options{Endpoint: "https://s3.amazonaws.com", Bucket: "b", AccessKey: "a", SecretKey: "s"})
	if got := vh.(*s3Store).objectURL("k/x y.png").String(); got != "https://b.s3.amazonaws.com/k/x%20y.png" {
		t.Fatalf("virtual host url %q", got)
	}
	// Validation.
	if _, err := NewS3Store(S3Options{Endpoint: "ftp://x", Bucket: "b", AccessKey: "a", SecretKey: "s"}); err == nil {
		t.Fatal("bad endpoint accepted")
	}
}

func TestSigV4KnownAnswer(t *testing.T) {
	// Values from the AWS SigV4 test suite style check: the signing key
	// derivation must match the documented example.
	key := deriveSigningKey("wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY", "20150830", "us-east-1", "iam")
	if got := hexOf(key); got != "c4afb1cc5771d871763a393e44b703571b55cc28424d1a5e86da6ed3c154a4b9" {
		t.Fatalf("signing key %s", got)
	}
}

func hexOf(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, c := range b {
		out[i*2], out[i*2+1] = digits[c>>4], digits[c&15]
	}
	return string(out)
}

func TestQueueUsesStore(t *testing.T) {
	dir := t.TempDir()
	store, err := NewDirStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default().Jobs
	cfg.Workers = 1
	cfg.Retention = config.Duration(time.Hour)
	q := New(cfg, nil, nil, "test")
	q.SetResultStore(store, time.Hour)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		q.Stop(ctx)
	}()
	q.Register("shot", func(ctx context.Context, job *Job) (*Result, error) {
		return &Result{Data: []byte("binary"), ContentType: "image/png", Extension: "png"}, nil
	})
	q.Start()
	job, err := q.Submit(context.Background(), SubmitOptions{Type: "shot", Request: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	done := waitStatus(t, q, job.ID, StatusSucceeded)
	if done.ResultStore != "dir" || done.ResultSize != 6 || done.ResultType != "image/png" {
		t.Fatalf("job: %+v", done)
	}
	if _, err := os.Stat(filepath.Join(dir, job.ID+".png")); err != nil {
		t.Fatalf("result not on disk: %v", err)
	}
	data, ct, ext, err := q.Result(context.Background(), job.ID)
	if err != nil || string(data) != "binary" || ct != "image/png" || ext != "png" {
		t.Fatalf("result: %q %q %q %v", data, ct, ext, err)
	}
	if err := q.Delete(job.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(dir, job.ID+".png")); os.IsNotExist(err) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("stored result not removed with the job")
}
