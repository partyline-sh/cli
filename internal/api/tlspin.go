package api

// Self-hosted instances overwhelmingly serve Caddy's own internal CA (a LAN IP has no public
// certificate to get), and Go's client rightly refuses an unknown authority. The answer is
// the SSH answer: trust-on-first-use. On the first refusal, `ptln login` fetches the served
// chain, shows the leaf's SHA-256 fingerprint, and — with the human's explicit yes — pins the
// chain for THIS control plane (ConfigDir is per-endpoint). Every later connection verifies
// against system roots PLUS that pin, so a swapped certificate fails loudly again.
//
// Public-CA instances never see any of this: the system pool verifies them and no pin exists.

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

func pinPath() string { return filepath.Join(ConfigDir(), "tls-pin.pem") }

// rootPool: system roots plus this endpoint's pinned chain, when one exists.
func rootPool() *x509.CertPool {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if b, err := os.ReadFile(pinPath()); err == nil {
		pool.AppendCertsFromPEM(b)
	}
	return pool
}

// HTTPClient is the one constructor every API call should use: timeout plus the pin-aware
// trust store. With no pin on disk it behaves exactly like a default client.
func HTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: rootPool()},
		},
	}
}
