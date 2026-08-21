package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// jwksStub serves a configurable JWKS document and records fetch counts.
type jwksStub struct {
	server  *httptest.Server
	fetches atomic.Int32
	keyIDs  atomic.Value // []string of key ids to publish
	pub     ed25519.PublicKey
}

func newJWKSStub(t *testing.T, pub ed25519.PublicKey) *jwksStub {
	t.Helper()
	stub := &jwksStub{pub: pub}
	stub.keyIDs.Store([]string{"kid-1"})
	stub.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stub.fetches.Add(1)
		kids := stub.keyIDs.Load().([]string)
		// The ETag tracks the published key set, like a real JWKS endpoint
		// rotating keys would.
		etag := `"keys-` + strings.Join(kids, ",") + `"`
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		doc := map[string]any{"keys": []map[string]string{}}
		for _, kid := range kids {
			doc["keys"] = append(doc["keys"].([]map[string]string), map[string]string{
				"kty": "OKP",
				"crv": "Ed25519",
				"kid": kid,
				"x":   base64.RawURLEncoding.EncodeToString(stub.pub),
			})
		}
		w.Header().Set("ETag", etag)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(doc)
	}))
	t.Cleanup(stub.server.Close)
	return stub
}

// signToken builds a compact EdDSA JWT with the given header mutations and claims.
func signToken(t *testing.T, priv ed25519.PrivateKey, header map[string]any, claims map[string]any) string {
	t.Helper()
	headerJSON, err := json.Marshal(header)
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	head := base64.RawURLEncoding.EncodeToString(headerJSON)
	payload := base64.RawURLEncoding.EncodeToString(claimsJSON)
	signature := ed25519.Sign(priv, []byte(head+"."+payload))
	return head + "." + payload + "." + base64.RawURLEncoding.EncodeToString(signature)
}

func validClaims(issuer string, now time.Time) map[string]any {
	return map[string]any{
		"sub":                "user-123",
		"preferred_username": "ada",
		"aud":                "ontofly",
		"organization_id":    "org-1",
		"application_code":   "ontofly",
		"roles":              []string{"admin"},
		"token_type":         "application_access",
		"iss":                issuer,
		"iat":                now.Unix(),
		"nbf":                now.Add(-time.Second).Unix(),
		"exp":                now.Add(30 * time.Second).Unix(),
	}
}

// runRequest executes one request through the middleware and returns the
// recorded status plus the user context observed by the inner handler.
func runRequest(t *testing.T, middleware func(http.Handler) http.Handler, token string) (int, *UserContext) {
	t.Helper()
	var observed *UserContext
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		observed = UserFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	})
	req := httptest.NewRequest(http.MethodGet, "/rules", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	middleware(inner).ServeHTTP(recorder, req)
	return recorder.Code, observed
}

func TestMiddlewareAcceptsValidToken(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	stub := newJWKSStub(t, pub)
	middleware := JWTMiddleware(stub.server.URL, "ontofly")

	token := signToken(t, priv, map[string]any{"alg": "EdDSA", "typ": "JWT", "kid": "kid-1"}, validClaims(stub.server.URL, time.Now()))
	status, user := runRequest(t, middleware, token)
	if status != http.StatusOK {
		t.Fatalf("expected 200, got %d", status)
	}
	if user == nil {
		t.Fatal("expected user context")
	}
	if user.UserID != "user-123" || user.Username != "ada" || user.OrganizationID != "org-1" || user.Role != "admin" {
		t.Fatalf("unexpected user context: %+v", user)
	}
	if user.RawToken != token {
		t.Fatal("raw token not propagated")
	}
}

func TestMiddlewareAcceptsPlatformAdminWithoutOrganization(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	stub := newJWKSStub(t, pub)
	middleware := JWTMiddleware(stub.server.URL, "ontofly")
	claims := validClaims(stub.server.URL, time.Now())
	claims["roles"] = []string{"platform_admin"}
	claims["organization_id"] = ""

	token := signToken(t, priv, map[string]any{"alg": "EdDSA", "typ": "JWT", "kid": "kid-1"}, claims)
	status, user := runRequest(t, middleware, token)
	if status != http.StatusOK {
		t.Fatalf("expected 200, got %d", status)
	}
	if user == nil || user.Role != "platform_admin" || user.OrganizationID != "" {
		t.Fatalf("unexpected user context: %+v", user)
	}
}

func TestMiddlewareRejectsInvalidTokens(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	otherPub, otherPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	_ = otherPub
	stub := newJWKSStub(t, pub)
	now := time.Now()

	mutate := func(claims map[string]any, key string, value any) map[string]any {
		claims[key] = value
		return claims
	}

	cases := []struct {
		name    string
		header  map[string]any
		claims  map[string]any
		key     ed25519.PrivateKey
		noToken bool
	}{
		{name: "missing token", noToken: true},
		{
			name:   "wrong signature key",
			header: map[string]any{"alg": "EdDSA", "kid": "kid-1"},
			claims: validClaims(stub.server.URL, now),
			key:    otherPriv,
		},
		{
			name:   "wrong algorithm",
			header: map[string]any{"alg": "HS256", "kid": "kid-1"},
			claims: validClaims(stub.server.URL, now),
		},
		{
			name:   "missing kid",
			header: map[string]any{"alg": "EdDSA"},
			claims: validClaims(stub.server.URL, now),
		},
		{
			name:   "wrong issuer",
			header: map[string]any{"alg": "EdDSA", "kid": "kid-1"},
			claims: mutate(validClaims(stub.server.URL, now), "iss", "https://evil.example.com"),
		},
		{
			name:   "wrong audience",
			header: map[string]any{"alg": "EdDSA", "kid": "kid-1"},
			claims: mutate(validClaims(stub.server.URL, now), "aud", "other-app"),
		},
		{
			name:   "wrong application code",
			header: map[string]any{"alg": "EdDSA", "kid": "kid-1"},
			claims: mutate(validClaims(stub.server.URL, now), "application_code", "other-app"),
		},
		{
			name:   "wrong token type",
			header: map[string]any{"alg": "EdDSA", "kid": "kid-1"},
			claims: mutate(validClaims(stub.server.URL, now), "token_type", "user_refresh"),
		},
		{
			name:   "expired",
			header: map[string]any{"alg": "EdDSA", "kid": "kid-1"},
			claims: mutate(validClaims(stub.server.URL, now), "exp", now.Add(-time.Second).Unix()),
		},
		{
			name:   "nbf in future",
			header: map[string]any{"alg": "EdDSA", "kid": "kid-1"},
			claims: mutate(validClaims(stub.server.URL, now), "nbf", now.Add(time.Minute).Unix()),
		},
		{
			name:   "lifetime over 60 seconds",
			header: map[string]any{"alg": "EdDSA", "kid": "kid-1"},
			claims: mutate(validClaims(stub.server.URL, now), "exp", now.Add(2*time.Minute).Unix()),
		},
		{
			name:   "no roles",
			header: map[string]any{"alg": "EdDSA", "kid": "kid-1"},
			claims: mutate(validClaims(stub.server.URL, now), "roles", []string{}),
		},
		{
			name:   "two roles",
			header: map[string]any{"alg": "EdDSA", "kid": "kid-1"},
			claims: mutate(validClaims(stub.server.URL, now), "roles", []string{"admin", "user"}),
		},
		{
			name:   "unknown role",
			header: map[string]any{"alg": "EdDSA", "kid": "kid-1"},
			claims: mutate(validClaims(stub.server.URL, now), "roles", []string{"superadmin"}),
		},
		{
			name:   "missing subject",
			header: map[string]any{"alg": "EdDSA", "kid": "kid-1"},
			claims: mutate(validClaims(stub.server.URL, now), "sub", ""),
		},
		{
			name:   "user without organization",
			header: map[string]any{"alg": "EdDSA", "kid": "kid-1"},
			claims: mutate(validClaims(stub.server.URL, now), "organization_id", ""),
		},
		{
			name:   "unknown kid persists",
			header: map[string]any{"alg": "EdDSA", "kid": "kid-unknown"},
			claims: validClaims(stub.server.URL, now),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			middleware := JWTMiddleware(stub.server.URL, "ontofly")
			key := tc.key
			if key == nil {
				key = priv
			}
			token := ""
			if !tc.noToken {
				token = signToken(t, key, tc.header, tc.claims)
			}
			status, user := runRequest(t, middleware, token)
			if status != http.StatusUnauthorized {
				t.Fatalf("expected 401, got %d", status)
			}
			if user != nil {
				t.Fatal("user context must not be set on rejection")
			}
		})
	}
}

func TestMiddlewareRefreshesOnceForUnknownKid(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	stub := newJWKSStub(t, pub)
	// Publish a different kid first; the token uses kid-new which appears only
	// after the middleware forces a refresh.
	stub.keyIDs.Store([]string{"kid-old"})

	cache := NewJWKSCache(stub.server.URL)
	// Prime the cache so the first lookup sees a fresh document without kid-new.
	if _, err := cache.PublicKey(t.Context(), "kid-old"); err != nil {
		t.Fatalf("prime cache: %v", err)
	}
	stub.keyIDs.Store([]string{"kid-old", "kid-new"})
	fetchesBefore := stub.fetches.Load()

	middleware := MiddlewareWithCache(cache, stub.server.URL, "ontofly", nil)
	token := signToken(t, priv, map[string]any{"alg": "EdDSA", "typ": "JWT", "kid": "kid-new"}, validClaims(stub.server.URL, time.Now()))
	status, user := runRequest(t, middleware, token)
	if status != http.StatusOK {
		t.Fatalf("expected 200 after single refresh, got %d", status)
	}
	if user == nil || user.UserID != "user-123" {
		t.Fatalf("unexpected user context: %+v", user)
	}
	if got := stub.fetches.Load() - fetchesBefore; got != 1 {
		t.Fatalf("expected exactly one refresh, got %d", got)
	}
}

func TestMiddlewareFailsClosedWhenJWKSUnavailable(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	stub := newJWKSStub(t, pub)
	cache := NewJWKSCache(stub.server.URL)
	cache.SetTTL(time.Millisecond)

	// Warm the cache, then kill the JWKS endpoint and let the cache expire.
	token := signToken(t, priv, map[string]any{"alg": "EdDSA", "typ": "JWT", "kid": "kid-1"}, validClaims(stub.server.URL, time.Now()))
	middleware := MiddlewareWithCache(cache, stub.server.URL, "ontofly", nil)
	if status, _ := runRequest(t, middleware, token); status != http.StatusOK {
		t.Fatalf("expected 200 with warm cache, got %d", status)
	}
	stub.server.Close()
	time.Sleep(5 * time.Millisecond)

	if status, _ := runRequest(t, middleware, token); status != http.StatusUnauthorized {
		t.Fatalf("expected 401 when JWKS unavailable and cache expired, got %d", status)
	}
}

func TestJWKSCacheConditionalRefresh(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	stub := newJWKSStub(t, pub)
	cache := NewJWKSCache(stub.server.URL)
	cache.SetTTL(time.Millisecond)

	ctx := t.Context()
	if _, err := cache.PublicKey(ctx, "kid-1"); err != nil {
		t.Fatalf("first fetch: %v", err)
	}
	time.Sleep(5 * time.Millisecond)
	if _, err := cache.PublicKey(ctx, "kid-1"); err != nil {
		t.Fatalf("second fetch: %v", err)
	}
	if got := stub.fetches.Load(); got != 2 {
		t.Fatalf("expected two fetches (second one a 304), got %d", got)
	}
}

func ExampleUserFromContext() {
	user := &UserContext{UserID: "user-123", Username: "ada", Role: "admin"}
	ctx := ContextWithUser(context.Background(), user)
	fmt.Println(UserFromContext(ctx).Username)
	// Output: ada
}

func TestMiddlewareEnforcesHeaderTyp(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	stub := newJWKSStub(t, pub)
	middleware := JWTMiddleware(stub.server.URL, "ontofly")

	for _, typ := range []string{"", "at+jwt", "opaque"} {
		header := map[string]any{"alg": "EdDSA", "kid": "kid-1"}
		if typ != "" {
			header["typ"] = typ
		}
		token := signToken(t, priv, header, validClaims(stub.server.URL, time.Now()))
		if status, _ := runRequest(t, middleware, token); status != http.StatusUnauthorized {
			t.Fatalf("typ %q: expected 401, got %d", typ, status)
		}
	}
}

func TestMiddlewareToleratesClockSkew(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	stub := newJWKSStub(t, pub)
	middleware := JWTMiddleware(stub.server.URL, "ontofly")
	header := map[string]any{"alg": "EdDSA", "typ": "JWT", "kid": "kid-1"}
	now := time.Now()

	// nbf/iat 20s in the future: within the 30s skew window, accepted.
	nearFuture := validClaims(stub.server.URL, now)
	nearFuture["iat"] = now.Add(20 * time.Second).Unix()
	nearFuture["nbf"] = now.Add(20 * time.Second).Unix()
	token := signToken(t, priv, header, nearFuture)
	status, user := runRequest(t, middleware, token)
	if status != http.StatusOK {
		t.Fatalf("expected 200 within skew, got %d", status)
	}
	if user == nil || !user.ExpiresAt.Equal(time.Unix(now.Add(30*time.Second).Unix(), 0)) {
		t.Fatalf("unexpected user context: %+v", user)
	}

	// nbf 45s in the future: beyond the skew window, rejected.
	farFuture := validClaims(stub.server.URL, now)
	farFuture["nbf"] = now.Add(45 * time.Second).Unix()
	token = signToken(t, priv, header, farFuture)
	if status, _ := runRequest(t, middleware, token); status != http.StatusUnauthorized {
		t.Fatalf("expected 401 beyond skew, got %d", status)
	}
}
