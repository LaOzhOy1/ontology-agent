package auth

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"ontofly/internal/metrics"
	"ontofly/pkg/logger"
)

// tokenHeader is the subset of the JOSE header OntoFly accepts.
type tokenHeader struct {
	Algorithm string `json:"alg"`
	Type      string `json:"typ"`
	KeyID     string `json:"kid"`
}

// JWTMiddleware returns middleware that verifies AlitaSense application JWTs
// from the Authorization: Bearer header and stores a UserContext in the
// request context. Rejected requests receive a 401 JSON response; rejection
// reasons are logged without the token itself.
func JWTMiddleware(ssoEndpoint, applicationCode string) func(http.Handler) http.Handler {
	return MiddlewareWithCache(NewJWKSCache(ssoEndpoint), ssoEndpoint, applicationCode, nil)
}

// MiddlewareWithCache is JWTMiddleware with an explicit JWKS cache and
// logger, allowing tests and the server wiring to share configuration.
func MiddlewareWithCache(cache *JWKSCache, ssoEndpoint, applicationCode string, log *logger.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, err := bearerToken(r)
			if err != nil {
				metrics.IncAuthDenial()
				reject(w, log, r, err)
				return
			}
			claims, err := verifyToken(r.Context(), cache, token, ssoEndpoint, applicationCode)
			if err != nil {
				metrics.IncAuthDenial()
				reject(w, log, r, err)
				return
			}
			user := &UserContext{
				UserID:         claims.Subject,
				Username:       claims.PreferredUsername,
				OrganizationID: claims.OrganizationID,
				Role:           claims.Roles[0],
				RawToken:       token,
				ExpiresAt:      time.Unix(claims.ExpiresAt, 0),
			}
			next.ServeHTTP(w, r.WithContext(ContextWithUser(r.Context(), user)))
		})
	}
}

// bearerToken extracts the token from the Authorization header.
func bearerToken(r *http.Request) (string, error) {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	if header == "" {
		return "", errors.New("missing authorization header")
	}
	scheme, token, found := strings.Cut(header, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(token) == "" {
		return "", errors.New("invalid authorization header")
	}
	return strings.TrimSpace(token), nil
}

// verifyToken parses, verifies, and validates an AlitaSense application JWT.
func verifyToken(ctx context.Context, cache *JWKSCache, token, ssoEndpoint, applicationCode string) (Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return Claims{}, errors.New("malformed token")
	}
	headerRaw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return Claims{}, errors.New("malformed token header")
	}
	var header tokenHeader
	if err := json.Unmarshal(headerRaw, &header); err != nil {
		return Claims{}, errors.New("malformed token header")
	}
	if header.Algorithm != "EdDSA" {
		return Claims{}, errors.New("unsupported signing algorithm")
	}
	if header.Type != "JWT" {
		return Claims{}, errors.New("unexpected token header typ")
	}
	if header.KeyID == "" {
		return Claims{}, errors.New("missing kid")
	}

	publicKey, err := cache.PublicKey(ctx, header.KeyID)
	if err != nil {
		return Claims{}, err
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return Claims{}, errors.New("malformed token signature")
	}
	if !ed25519.Verify(publicKey, []byte(parts[0]+"."+parts[1]), signature) {
		return Claims{}, errors.New("invalid signature")
	}

	payloadRaw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Claims{}, errors.New("malformed token payload")
	}
	var claims Claims
	if err := json.Unmarshal(payloadRaw, &claims); err != nil {
		return Claims{}, errors.New("malformed token payload")
	}
	claims.KeyID = header.KeyID
	if err := claims.Validate(time.Now(), ssoEndpoint, applicationCode); err != nil {
		return Claims{}, err
	}
	return claims, nil
}

// reject writes the 401 response and logs the reason without token material.
func reject(w http.ResponseWriter, log *logger.Logger, r *http.Request, err error) {
	if log != nil {
		log.Info(r.Context(), "jwt rejected", "path", r.URL.Path, "reason", err.Error())
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized"})
}
