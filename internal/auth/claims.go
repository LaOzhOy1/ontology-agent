// Package auth implements the AlitaSense application JWT verification
// middleware used when OntoFly runs as a managed sub-application.
package auth

import (
	"errors"
	"fmt"
	"time"
)

// TokenTypeApplicationAccess is the only accepted token_type claim value.
const TokenTypeApplicationAccess = "application_access"

// MaxTokenLifetime bounds the total token lifetime (exp - iat). AlitaSense
// issues short-lived application tokens; anything longer is rejected.
const MaxTokenLifetime = 60 * time.Second

// clockSkew tolerates small clock differences between the Manager issuer and
// this service when evaluating future-dated nbf/iat claims. Expiry stays
// strict (fail closed).
const clockSkew = 30 * time.Second

// Claims mirrors the AlitaSense application access token payload. KeyID is
// carried in the JWT header and copied here during parsing for convenience.
type Claims struct {
	Subject           string   `json:"sub"`
	PreferredUsername string   `json:"preferred_username"`
	Audience          string   `json:"aud"`
	OrganizationID    string   `json:"organization_id"`
	ApplicationCode   string   `json:"application_code"`
	Roles             []string `json:"roles"`
	TokenType         string   `json:"token_type"`
	Issuer            string   `json:"iss"`
	JTI               string   `json:"jti"`
	ExpiresAt         int64    `json:"exp"`
	NotBefore         int64    `json:"nbf"`
	IssuedAt          int64    `json:"iat"`
	KeyID             string   `json:"-"`
}

// Validate checks the claims against the AlitaSense contract: exact issuer
// and audience match, application token type, temporal validity, a total
// lifetime of at most 60 seconds, and exactly one well-known role.
func (c Claims) Validate(now time.Time, ssoEndpoint, applicationCode string) error {
	if c.Issuer != ssoEndpoint {
		return errors.New("issuer mismatch")
	}
	if c.Audience != applicationCode {
		return errors.New("audience mismatch")
	}
	if c.ApplicationCode != applicationCode {
		return errors.New("application_code mismatch")
	}
	if c.TokenType != TokenTypeApplicationAccess {
		return fmt.Errorf("unexpected token_type %q", c.TokenType)
	}
	if c.ExpiresAt <= 0 {
		return errors.New("missing exp claim")
	}
	if !now.Before(time.Unix(c.ExpiresAt, 0)) {
		return errors.New("token expired")
	}
	if c.NotBefore > 0 && now.Add(clockSkew).Before(time.Unix(c.NotBefore, 0)) {
		return errors.New("token not yet valid")
	}
	if c.IssuedAt <= 0 {
		return errors.New("missing iat claim")
	}
	if now.Add(clockSkew).Before(time.Unix(c.IssuedAt, 0)) {
		return errors.New("token issued in the future")
	}
	if time.Unix(c.ExpiresAt, 0).Sub(time.Unix(c.IssuedAt, 0)) > MaxTokenLifetime {
		return errors.New("token lifetime exceeds 60 seconds")
	}
	if c.Subject == "" {
		return errors.New("missing sub claim")
	}
	if len(c.Roles) != 1 ||
		(c.Roles[0] != "admin" && c.Roles[0] != "user" && c.Roles[0] != "platform_admin") {
		return errors.New("roles must contain exactly one of admin, user, or platform_admin")
	}
	if c.Roles[0] != "platform_admin" && c.OrganizationID == "" {
		return errors.New("organization_id is required for user and admin roles")
	}
	return nil
}
