package api

import (
	"errors"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/keys"
)

// errAnonymousProduction is why a production server does not start without
// a way to tell its callers apart.
var errAnonymousProduction = errors.New("the production profile does not serve anonymous requests: configure an API key (security.apiKeys, security.keys or security.tenants, or surfmonkey keys create NAME), or require client certificates (server.tls.clientCAs); use another profile for a server that needs no key")

// CheckProfile reports what the profile of the configuration needs and the
// configuration does not provide. store holds the keys of the keys file, or
// is nil when there is none to read. The production profile needs a key or
// required client certificates, so that no request is answered anonymously.
func CheckProfile(cfg *config.Config, store *keys.Store) error {
	if cfg.Profile != config.ProfileProduction {
		return nil
	}
	if cfg.AuthRequired() || cfg.RequiresClientCertificate() || (store != nil && store.Count() > 0) {
		return nil
	}
	return errAnonymousProduction
}
