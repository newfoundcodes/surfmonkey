package api

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
}

func newTestCA(t *testing.T, name string) *testCA {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), IsCA: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	return &testCA{cert: cert, key: key, pem: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

func (ca *testCA) issue(t *testing.T, cn string, dns []string, uris []string, server bool) tls.Certificate {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: cn}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, DNSNames: dns}
	for _, u := range uris {
		pu, _ := url.Parse(u)
		tmpl.URIs = append(tmpl.URIs, pu)
	}
	if server {
		tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		tmpl.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
	} else {
		tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func TestAPIMutualTLSIdentities(t *testing.T) {
	ca := newTestCA(t, "surfmonkey test ca")
	other := newTestCA(t, "another ca")
	dir := t.TempDir()
	caFile := filepath.Join(dir, "clients.pem")
	if err := os.WriteFile(caFile, ca.pem, 0o600); err != nil {
		t.Fatal(err)
	}
	const apiKey = "plain-key-0123456789"
	h := startAPIWith(t, func(c *config.Config) {
		c.Server.TLS = config.TLSConfig{Enabled: true, CertFile: "unused", KeyFile: "unused", ClientCAs: []string{caFile}, ClientAuth: "optional", MinVersion: "1.3"}
		c.Security.APIKeys = []string{apiKey}
		c.Security.Tenants = []config.TenantConfig{{Name: "mesh", Keys: []string{"mesh-tenant-key-0123456789"}, AllowedHosts: []string{"127.0.0.1", "localhost"}}}
		c.Security.ClientCertificates = []config.ClientCertConfig{
			{Name: "renderer", Subjects: []string{"spiffe://cluster.local/ns/render/*"}, Scopes: []string{"capture"}, Tenant: "mesh"},
			{Name: "operator", Subjects: []string{"ops.internal"}, Scopes: []string{"admin"}},
		}
	})
	tc, err := h.srv.TLSConfig()
	if err != nil {
		t.Fatal(err)
	}
	if tc.ClientAuth != tls.VerifyClientCertIfGiven || tc.MinVersion != tls.VersionTLS13 {
		t.Fatalf("tls config: %+v", tc)
	}
	ts := httptest.NewUnstartedServer(h.srv.Handler())
	serverCert := ca.issue(t, "localhost", []string{"localhost"}, nil, true)
	tc.Certificates = []tls.Certificate{serverCert}
	ts.TLS = tc
	ts.StartTLS()
	defer ts.Close()
	roots := x509.NewCertPool()
	roots.AddCert(ca.cert)
	client := func(cert *tls.Certificate) *http.Client {
		cfg := &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}
		if cert != nil {
			// Always offer the certificate, even when the server's acceptable
			// CA list does not name its issuer (Go would otherwise withhold it).
			cfg.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return cert, nil }
		}
		return &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}, Timeout: 30 * time.Second}
	}
	call := func(cl *http.Client, method, path, key string, body string) (int, string) {
		var rd *strings.Reader
		if body != "" {
			rd = strings.NewReader(body)
		} else {
			rd = strings.NewReader("")
		}
		req, _ := http.NewRequest(method, ts.URL+path, rd)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if key != "" {
			req.Header.Set("X-API-Key", key)
		}
		resp, err := cl.Do(req)
		if err != nil {
			return 0, err.Error()
		}
		defer resp.Body.Close()
		buf := make([]byte, 4096)
		n, _ := resp.Body.Read(buf)
		return resp.StatusCode, string(buf[:n])
	}

	// No certificate, no key: refused like any unauthenticated request.
	if st, _ := call(client(nil), "GET", "/api/v1/quota", "", ""); st != 401 {
		t.Fatalf("anonymous over tls: %d", st)
	}
	// A key still works over mTLS-optional connections.
	if st, _ := call(client(nil), "GET", "/api/v1/quota", apiKey, ""); st != 200 {
		t.Fatalf("key over tls: %d", st)
	}
	// A certificate from the trusted CA whose SAN matches an identity
	// authenticates by itself, with that identity's scopes and tenant.
	renderer := ca.issue(t, "renderer-7", nil, []string{"spiffe://cluster.local/ns/render/sa/default"}, false)
	st, body := call(client(&renderer), "POST", "/api/v1/content", "", `{"html":"<p>mtls</p>"}`)
	if st != 200 {
		t.Fatalf("certificate identity rendering: %d %s", st, body)
	}
	if st, body := call(client(&renderer), "POST", "/api/v1/sessions", "", `{}`); st != 403 || !strings.Contains(body, "insufficient_scope") {
		t.Fatalf("certificate identity beyond its scope: %d %s", st, body)
	}
	if st, body := call(client(&renderer), "POST", "/api/v1/content", "", `{"url":"http://example.invalid.test/"}`); st != 403 || !strings.Contains(body, "url_denied") {
		t.Fatalf("tenant allow-list through the certificate: %d %s", st, body)
	}
	// An admin identity by common name.
	operator := ca.issue(t, "ops.internal", nil, nil, false)
	if st, _ := call(client(&operator), "GET", "/api/v1/admin/keys", "", ""); st != 200 {
		t.Fatalf("admin by certificate: %d", st)
	}
	// Valid chain but unknown subject: refused with a clear reason.
	stranger := ca.issue(t, "stranger", nil, nil, false)
	if st, body := call(client(&stranger), "GET", "/api/v1/quota", "", ""); st != 401 || !strings.Contains(body, "matches no identity") {
		t.Fatalf("unknown certificate: %d %s", st, body)
	}
	// With a key, the certificate is transport only (the key's identity wins).
	if st, _ := call(client(&stranger), "GET", "/api/v1/quota", apiKey, ""); st != 200 {
		t.Fatalf("key with unknown certificate: %d", st)
	}
	// A certificate from another CA fails the handshake, whatever its name.
	rogue := other.issue(t, "ops.internal", nil, nil, false)
	if st, body := call(client(&rogue), "GET", "/api/v1/quota", "", ""); st != 0 {
		t.Fatalf("rogue certificate accepted: %d %s", st, body)
	}

	// clientAuth: require refuses connections without a certificate at the
	// handshake, before any request is read.
	h.srv.cfg.Server.TLS.ClientAuth = "require"
	strict, err := h.srv.TLSConfig()
	if err != nil {
		t.Fatal(err)
	}
	if strict.ClientAuth != tls.RequireAndVerifyClientCert {
		t.Fatalf("strict client auth: %v", strict.ClientAuth)
	}
	strict.Certificates = []tls.Certificate{serverCert}
	ts2 := httptest.NewUnstartedServer(h.srv.Handler())
	ts2.TLS = strict
	ts2.StartTLS()
	defer ts2.Close()
	req, _ := http.NewRequest("GET", ts2.URL+"/api/v1/quota", nil)
	req.Header.Set("X-API-Key", apiKey)
	if resp, err := client(nil).Do(req); err == nil {
		resp.Body.Close()
		t.Fatal("connection without a client certificate accepted in require mode")
	}
	req, _ = http.NewRequest("GET", ts2.URL+"/api/v1/quota", nil)
	resp, err := client(&operator).Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("operator in require mode: %v %v", err, resp)
	}
	resp.Body.Close()

	// Missing or empty CA files are configuration errors, not silent no-ops.
	h.srv.cfg.Server.TLS.ClientCAs = []string{filepath.Join(dir, "missing.pem")}
	if _, err := h.srv.TLSConfig(); err == nil {
		t.Fatal("missing CA file accepted")
	}
	empty := filepath.Join(dir, "empty.pem")
	_ = os.WriteFile(empty, []byte("not pem"), 0o600)
	h.srv.cfg.Server.TLS.ClientCAs = []string{empty}
	if _, err := h.srv.TLSConfig(); err == nil || !strings.Contains(err.Error(), "no certificates") {
		t.Fatalf("empty CA file: %v", err)
	}
}

func TestCertificateSubjectMatching(t *testing.T) {
	cases := []struct {
		pattern, subject string
		want             bool
	}{
		{"ops.internal", "OPS.internal", true},
		{"*.render.svc", "a.render.svc", true},
		{"*.render.svc", "render.svc", false},
		{"spiffe://cluster.local/ns/render/*", "spiffe://cluster.local/ns/render/sa/default", true},
		{"spiffe://cluster.local/ns/render/*", "spiffe://cluster.local/ns/other/sa/default", false},
		{"node-?", "node-7", true},
		{"node-?", "node-77", false},
	}
	for _, c := range cases {
		if got := matchSubject(c.pattern, c.subject); got != c.want {
			t.Errorf("matchSubject(%q, %q) = %v", c.pattern, c.subject, got)
		}
	}
}
