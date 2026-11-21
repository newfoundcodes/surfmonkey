package api

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/keys"
	"github.com/newfoundcodes/surfmonkey/internal/urlpolicy"
)

// TLSConfig builds the server's TLS settings: minimum version and, with
// server.tls.clientCAs, mutual TLS.
func (s *Server) TLSConfig() (*tls.Config, error) {
	cfg := s.cfg.Server.TLS
	tc := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.MinVersion == "1.3" {
		tc.MinVersion = tls.VersionTLS13
	}
	if len(cfg.ClientCAs) == 0 {
		return tc, nil
	}
	pool := x509.NewCertPool()
	for _, path := range cfg.ClientCAs {
		pem, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("server.tls.clientCAs: %w", err)
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("server.tls.clientCAs: %s holds no certificates", path)
		}
	}
	tc.ClientCAs = pool
	tc.ClientAuth = tls.RequireAndVerifyClientCert
	if strings.EqualFold(cfg.ClientAuth, "optional") {
		tc.ClientAuth = tls.VerifyClientCertIfGiven
	}
	return tc, nil
}

// clientCertificate returns the verified leaf certificate of a request.
func clientCertificate(r *http.Request) *x509.Certificate {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.VerifiedChains[0]) == 0 {
		return nil
	}
	return r.TLS.VerifiedChains[0][0]
}

// certificateSubjects lists the names a certificate can be matched by.
func certificateSubjects(cert *x509.Certificate) []string {
	var out []string
	if cn := cert.Subject.CommonName; cn != "" {
		out = append(out, cn)
	}
	out = append(out, cert.DNSNames...)
	for _, u := range cert.URIs {
		out = append(out, u.String())
	}
	for _, e := range cert.EmailAddresses {
		out = append(out, e)
	}
	return out
}

// matchSubject matches a subject against a pattern: exact, or a glob with
// * and ? (URI patterns are matched on the whole string).
func matchSubject(pattern, subject string) bool {
	pattern, subject = strings.ToLower(pattern), strings.ToLower(subject)
	if pattern == subject {
		return true
	}
	if !strings.ContainsAny(pattern, "*?") {
		return false
	}
	return urlpolicy.Glob(pattern, subject)
}

var errNoCertIdentity = errors.New("no identity for this client certificate")

// certificateIdentity maps a verified client certificate to an identity.
func (s *Server) certificateIdentity(cert *x509.Certificate) (*Identity, error) {
	subjects := certificateSubjects(cert)
	for i := range s.cfg.Security.ClientCertificates {
		cc := &s.cfg.Security.ClientCertificates[i]
		for _, pat := range cc.Subjects {
			for _, sub := range subjects {
				if matchSubject(pat, sub) {
					return s.identityForCertificate(cc), nil
				}
			}
		}
	}
	return nil, errNoCertIdentity
}

func (s *Server) identityForCertificate(cc *config.ClientCertConfig) *Identity {
	scopes, _ := keys.NormaliseScopes(cc.Scopes)
	admin := false
	for _, sc := range scopes {
		if sc == keys.ScopeAdmin {
			admin = true
		}
	}
	if len(scopes) == 0 {
		scopes = append([]string{}, keys.DefaultScopes...)
	}
	id := &Identity{Name: cc.Name, Kind: "mtls", Scopes: scopes, Admin: admin, ID: "cert:" + cc.Name, Tenant: cc.Tenant}
	if admin {
		id.Scopes = nil
	}
	if t := s.cfg.TenantByName(cc.Tenant); t != nil && len(t.AllowedHosts) > 0 {
		id.HostLists = [][]string{append([]string{}, t.AllowedHosts...)}
	}
	return id
}
