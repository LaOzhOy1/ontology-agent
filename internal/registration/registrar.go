package registration

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"strings"
	"time"

	"ontofly/pkg/logger"
)

// Permanent registration failures: retrying cannot fix them.
var (
	// ErrRejected indicates a 400 response: the request body is invalid and
	// needs a code or configuration fix.
	ErrRejected = errors.New("registration rejected by manager")
	// ErrConflict indicates a 409 response: another instance owns a
	// conflicting spec_revision and manual coordination is required.
	ErrConflict = errors.New("registration spec conflict")
)

const (
	// protocolVersion is the registration protocol version OntoFly speaks.
	protocolVersion = 1

	defaultInitialBackoff = 1 * time.Second
	defaultMaxBackoff     = 30 * time.Second
	// licenseRetryInterval is how often a 422 (license) rejection is
	// retried while waiting for the license to change.
	licenseRetryInterval = 30 * time.Second
	// maxResponseLogBytes bounds how much of an error response is logged.
	maxResponseLogBytes = 256
)

// Config describes the OntoFly application registration.
type Config struct {
	ManagerOrigin   string // e.g. https://alitasense-manager.<ns>.svc:8444
	ApplicationCode string // "ontofly"
	DisplayName     string // "OntoFly"
	UpstreamOrigin  string // address of this pod reachable by the Manager
	HealthPath      string // defaults to HealthPath
	SpecRevision    uint64 // incremented when the registration content changes
}

// registrationRequest is the POST body of the registration call.
type registrationRequest struct {
	ApplicationCode string `json:"application_code"`
	DisplayName     string `json:"display_name"`
	UpstreamOrigin  string `json:"upstream_origin"`
	HealthPath      string `json:"health_path"`
	ProtocolVersion int    `json:"protocol_version"`
	SpecRevision    uint64 `json:"spec_revision"`
}

// Registrar registers OntoFly with the AlitaSense Manager and handles the
// retry policy per response class.
type Registrar struct {
	config Config
	client *http.Client
	log    *logger.Logger

	// sleep is injectable for tests; it reports false when ctx is done.
	sleep func(ctx context.Context, d time.Duration) bool
}

// NewRegistrar creates a Registrar with production retry settings.
func NewRegistrar(config Config, log *logger.Logger) *Registrar {
	return &Registrar{
		config: config,
		client: registrationHTTPClient(),
		log:    log,
		sleep:  contextSleep,
	}
}

// registrationHTTPClient builds an HTTP client that trusts the platform CA
// when ALITASENSE_SSO_CA_FILE points to a PEM file. When
// ALITASENSE_SSO_INSECURE is "true", TLS verification is skipped (dev only).
func registrationHTTPClient() *http.Client {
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

// IdempotencyKey is stable within one spec_revision so Manager-side retries
// of the same registration are deduplicated.
func (r *Registrar) IdempotencyKey() string {
	return fmt.Sprintf("%s-reg-%d", r.config.ApplicationCode, r.config.SpecRevision)
}

// Register attempts registration until success, a permanent failure, or ctx
// cancellation. It is designed to run in a background goroutine.
func (r *Registrar) Register(ctx context.Context) error {
	healthPath := r.config.HealthPath
	if healthPath == "" {
		healthPath = HealthPath
	}
	body, err := json.Marshal(registrationRequest{
		ApplicationCode: r.config.ApplicationCode,
		DisplayName:     r.config.DisplayName,
		UpstreamOrigin:  r.config.UpstreamOrigin,
		HealthPath:      healthPath,
		ProtocolVersion: protocolVersion,
		SpecRevision:    r.config.SpecRevision,
	})
	if err != nil {
		return fmt.Errorf("marshal registration request: %w", err)
	}
	url := strings.TrimSuffix(r.config.ManagerOrigin, "/") + "/internal/applications/registration"

	backoff := defaultInitialBackoff
	for {
		status, responseBody, err := r.post(ctx, url, body)
		switch {
		case err != nil:
			// Timeout or transport error: retry with jittered backoff.
			r.logInfo(ctx, "registration request failed, retrying", "error", err.Error(), "backoff", backoff.String())
		case status == http.StatusCreated:
			r.logInfo(ctx, "application registered", "application_code", r.config.ApplicationCode)
			return nil
		case status == http.StatusBadRequest:
			return fmt.Errorf("%w: %s", ErrRejected, trimForLog(responseBody))
		case status == http.StatusConflict:
			return fmt.Errorf("%w: spec_revision %d needs coordination: %s", ErrConflict, r.config.SpecRevision, trimForLog(responseBody))
		case status == http.StatusUnprocessableEntity:
			// License missing or insufficient: log the reason and poll.
			r.logInfo(ctx, "registration blocked by license, retrying", "reason", trimForLog(responseBody))
			if !r.sleep(ctx, licenseRetryInterval) {
				return ctx.Err()
			}
			continue
		case status >= 500:
			r.logInfo(ctx, "registration temporarily unavailable, retrying", "status", status, "backoff", backoff.String())
		default:
			return fmt.Errorf("%w: unexpected status %d: %s", ErrRejected, status, trimForLog(responseBody))
		}

		if !r.sleep(ctx, jitter(backoff)) {
			return ctx.Err()
		}
		if backoff < defaultMaxBackoff {
			backoff *= 2
			if backoff > defaultMaxBackoff {
				backoff = defaultMaxBackoff
			}
		}
	}
}

// post issues one registration attempt and returns the status code and a
// bounded response body.
func (r *Registrar) post(ctx context.Context, url string, body []byte) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, nil, fmt.Errorf("build registration request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", r.IdempotencyKey())
	resp, err := r.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseLogBytes))
	if err != nil {
		return resp.StatusCode, nil, nil
	}
	return resp.StatusCode, responseBody, nil
}

// logInfo logs through the configured logger when present.
func (r *Registrar) logInfo(ctx context.Context, message string, fields ...any) {
	if r.log != nil {
		r.log.Info(ctx, message, fields...)
	}
}

// jitter applies ±25% jitter to a backoff duration.
func jitter(d time.Duration) time.Duration {
	factor := 0.75 + rand.Float64()*0.5
	return time.Duration(float64(d) * factor)
}

// contextSleep waits for d or ctx cancellation, returning false on cancel.
func contextSleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// trimForLog bounds and normalizes a response body for logging.
func trimForLog(body []byte) string {
	text := strings.TrimSpace(string(body))
	if len(text) > maxResponseLogBytes {
		text = text[:maxResponseLogBytes]
	}
	return text
}
