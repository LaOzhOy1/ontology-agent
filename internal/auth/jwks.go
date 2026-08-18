package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// DefaultJWKSTTL is how long a fetched JWKS document is trusted before a
// refresh is attempted.
const DefaultJWKSTTL = 5 * time.Minute

// jwksDocument is the subset of the JWKS format OntoFly consumes.
type jwksDocument struct {
	Keys []jwkKey `json:"keys"`
}

type jwkKey struct {
	KeyType string `json:"kty"`
	Curve   string `json:"crv"`
	KeyID   string `json:"kid"`
	X       string `json:"x"`
}

// JWKSCache caches the Ed25519 public keys published by the AlitaSense SSO at
// <sso_endpoint>/keys. It supports ETag conditional refresh and fails closed:
// when the cache is stale and a refresh fails, lookups return an error.
// It is safe for concurrent use.
type JWKSCache struct {
	keysURL string
	client  *http.Client
	ttl     time.Duration

	mu        sync.Mutex
	keys      map[string]ed25519.PublicKey
	etag      string
	fetchedAt time.Time
}

// NewJWKSCache creates a cache for the given SSO endpoint with the default
// TTL and HTTP client. If ALITASENSE_SSO_CA_FILE is set, its contents are
// appended to the system CA pool so self-signed dev certificates are trusted.
func NewJWKSCache(ssoEndpoint string) *JWKSCache {
	return &JWKSCache{
		keysURL: strings.TrimSuffix(ssoEndpoint, "/") + "/keys",
		client:  ssoHTTPClient(),
		ttl:     DefaultJWKSTTL,
		keys:    map[string]ed25519.PublicKey{},
	}
}

// ssoHTTPClient builds an HTTP client that trusts the platform CA when
// ALITASENSE_SSO_CA_FILE points to a PEM file. When ALITASENSE_SSO_INSECURE
// is "true", TLS certificate verification is skipped entirely (dev only).
func ssoHTTPClient() *http.Client {
	insecure := strings.EqualFold(strings.TrimSpace(os.Getenv("ALITASENSE_SSO_INSECURE")), "true")
	caFile := strings.TrimSpace(os.Getenv("ALITASENSE_SSO_CA_FILE"))

	if !insecure && caFile == "" {
		return &http.Client{Timeout: 10 * time.Second}
	}

	tlsConfig := &tls.Config{}
	if insecure {
		tlsConfig.InsecureSkipVerify = true
	} else if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err == nil {
			pool, poolErr := x509.SystemCertPool()
			if poolErr != nil {
				pool = x509.NewCertPool()
			}
			pool.AppendCertsFromPEM(pem)
			tlsConfig.RootCAs = pool
		}
	}
	return &http.Client{
		Timeout:   10 * time.Second,
		Transport: &http.Transport{TLSClientConfig: tlsConfig},
	}
}

// SetTTL overrides the cache TTL. Intended for tests and deployments that
// need a different refresh cadence.
func (c *JWKSCache) SetTTL(ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ttl = ttl
}

// PublicKey returns the Ed25519 public key for kid. A single refresh is
// attempted when the cache is stale or the kid is unknown; if the kid is
// still unknown afterwards, or the refresh fails with an expired cache, an
// error is returned (fail closed).
func (c *JWKSCache) PublicKey(ctx context.Context, kid string) (ed25519.PublicKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	fresh := time.Since(c.fetchedAt) < c.ttl
	if key, ok := c.keys[kid]; ok && fresh {
		return key, nil
	}
	if err := c.refreshLocked(ctx); err != nil {
		return nil, err
	}
	key, ok := c.keys[kid]
	if !ok {
		return nil, fmt.Errorf("unknown signing key %q", kid)
	}
	return key, nil
}

// refreshLocked fetches the JWKS document once, using the cached ETag for a
// conditional request. The caller must hold c.mu.
func (c *JWKSCache) refreshLocked(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.keysURL, nil)
	if err != nil {
		return fmt.Errorf("build JWKS request: %w", err)
	}
	if c.etag != "" {
		req.Header.Set("If-None-Match", c.etag)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("fetch JWKS: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusNotModified:
		c.fetchedAt = time.Now()
		return nil
	case http.StatusOK:
		var doc jwksDocument
		if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
			return fmt.Errorf("decode JWKS: %w", err)
		}
		keys := map[string]ed25519.PublicKey{}
		for _, jwk := range doc.Keys {
			if jwk.KeyType != "OKP" || jwk.Curve != "Ed25519" || jwk.KeyID == "" {
				continue
			}
			raw, err := base64.RawURLEncoding.DecodeString(jwk.X)
			if err != nil || len(raw) != ed25519.PublicKeySize {
				continue
			}
			keys[jwk.KeyID] = ed25519.PublicKey(raw)
		}
		c.keys = keys
		c.etag = resp.Header.Get("ETag")
		c.fetchedAt = time.Now()
		return nil
	default:
		return fmt.Errorf("fetch JWKS: unexpected status %d", resp.StatusCode)
	}
}
