package outbound

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// BenchmarkWebhook is what one delivery costs on the loopback: a POST of 2 KiB that the receiver answers with a short
// body. "kept" reads the answer and leaves the connection for the next delivery, which is what the pool does.
// "dropped" closes the answer unread, which is what the webhooks did, and a connection does not survive it. HTTP/2
// does not need the answer to be read: it resets the stream, and the connection stays.
//
// The loopback has no round trips, so a new connection costs less here than it does to a receiver across a network:
// there it also costs the round trips of the TCP and the TLS handshakes, one to two for each of them.
func BenchmarkWebhook(b *testing.B) {
	payload := bytes.Repeat([]byte("x"), 2<<10)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = io.WriteString(w, `{"received":true}`)
	})
	open := httptest.NewServer(handler)
	defer open.Close()
	secure := httptest.NewUnstartedServer(handler)
	secure.StartTLS()
	defer secure.Close()
	multiplexed := httptest.NewUnstartedServer(handler)
	multiplexed.EnableHTTP2 = true
	multiplexed.StartTLS()
	defer multiplexed.Close()
	trust := func(s *httptest.Server) *tls.Config {
		if s.TLS == nil {
			return nil
		}
		roots := x509.NewCertPool()
		roots.AddCert(s.Certificate())
		return &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	}

	for _, c := range []struct {
		name string
		srv  *httptest.Server
		kept bool
	}{
		{"http/kept", open, true},
		{"http/dropped", open, false},
		{"https/kept", secure, true},
		{"https/dropped", secure, false},
		{"https2/kept", multiplexed, true},
		{"https2/dropped", multiplexed, false},
	} {
		b.Run(c.name, func(b *testing.B) {
			pool := New(Options{TLS: trust(c.srv)})
			client := &http.Client{Transport: pool.Open()}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				req, err := http.NewRequest(http.MethodPost, c.srv.URL, bytes.NewReader(payload))
				if err != nil {
					b.Fatal(err)
				}
				resp, err := client.Do(req)
				if err != nil {
					b.Fatal(err)
				}
				if c.kept {
					Discard(resp.Body)
				} else {
					_ = resp.Body.Close()
				}
			}
			b.StopTimer()
			b.ReportMetric(float64(pool.Stats().Dials)/float64(b.N), "dials/op")
			pool.CloseIdleConnections()
		})
	}
}
