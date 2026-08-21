// Package proxy exposes the internal ontology management API through the
// authenticated Agent service.
package proxy

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"ontofly/internal/auth"
	"ontofly/internal/requestidentity"
)

const defaultTimeout = 30 * time.Second

// Config defines the internal ontology service connection.
type Config struct {
	BaseURL        string
	APIKey         string
	Timeout        time.Duration
	AllowAnonymous bool // skip user check when AlitaSense is disabled
}

// Handler authorizes ontology management requests before forwarding them to
// the internal service. Authentication itself is performed by the outer
// AlitaSense JWT middleware.
type Handler struct {
	proxy          *httputil.ReverseProxy
	allowAnonymous bool
}

// New creates an authenticated ontology management proxy.
func New(config Config) (*Handler, error) {
	target, err := url.Parse(strings.TrimSpace(config.BaseURL))
	if err != nil {
		return nil, fmt.Errorf("parse ontology service base URL: %w", err)
	}
	if (target.Scheme != "http" && target.Scheme != "https") || target.Host == "" {
		return nil, fmt.Errorf("ontology service base URL must be an absolute HTTP URL")
	}
	if target.User != nil || target.RawQuery != "" || target.Fragment != "" {
		return nil, fmt.Errorf("ontology service base URL must not contain user info, query, or fragment")
	}
	apiKey := strings.TrimSpace(config.APIKey)
	if apiKey == "" {
		return nil, fmt.Errorf("ontology service API key is required")
	}

	timeout := config.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	reverseProxy := httputil.NewSingleHostReverseProxy(target)
	reverseProxy.Transport = &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          20,
		MaxIdleConnsPerHost:   10,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: timeout,
	}
	reverseProxy.Director = func(request *http.Request) {
		upstreamPath := strings.TrimPrefix(request.URL.Path, "/api")
		request.URL.Scheme = target.Scheme
		request.URL.Host = target.Host
		request.URL.Path = joinURLPath(target.Path, upstreamPath)
		request.URL.RawPath = ""
		request.Host = target.Host

		request.Header.Del("Authorization")
		request.Header.Del("Cookie")
		request.Header.Del("X-API-Key")
		request.Header.Del(requestidentity.HeaderUsername)
		request.Header.Del(requestidentity.HeaderToken)
		request.Header.Set("X-API-Key", apiKey)
	}
	reverseProxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, err error) {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "ontology service unavailable"})
	}
	return &Handler{proxy: reverseProxy, allowAnonymous: config.AllowAnonymous}, nil
}

// ServeHTTP requires a verified AlitaSense user. Admins may use every
// management endpoint; users are restricted to read-only requests.
// When AllowAnonymous is set (local dev without AlitaSense), all requests
// are forwarded without user check.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.allowAnonymous {
		user := auth.UserFromContext(r.Context())
		if user == nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		switch user.Role {
		case "admin", "platform_admin":
		case "user":
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "admin role required"})
				return
			}
		default:
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
			return
		}
	}
	h.proxy.ServeHTTP(w, r)
}

func joinURLPath(basePath, requestPath string) string {
	return strings.TrimRight(basePath, "/") + "/" + strings.TrimLeft(requestPath, "/")
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
