package registration

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// managerStub records registration attempts and serves scripted statuses.
type managerStub struct {
	server *httptest.Server

	mu       sync.Mutex
	statuses []int // served in order; last one repeats
	keys     []string
	bodies   []registrationRequest
}

func newManagerStub(t *testing.T, statuses ...int) *managerStub {
	t.Helper()
	stub := &managerStub{statuses: statuses}
	stub.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stub.mu.Lock()
		index := len(stub.keys)
		stub.keys = append(stub.keys, r.Header.Get("Idempotency-Key"))
		var body registrationRequest
		_ = json.NewDecoder(r.Body).Decode(&body)
		stub.bodies = append(stub.bodies, body)
		status := stub.statuses[len(stub.statuses)-1]
		if index < len(stub.statuses) {
			status = stub.statuses[index]
		}
		stub.mu.Unlock()
		if r.URL.Path != "/internal/applications/registration" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"reason":"license seat limit reached"}`))
	}))
	t.Cleanup(stub.server.Close)
	return stub
}

func (s *managerStub) attempts() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.keys)
}

// noSleep returns a sleep stub that records durations without waiting.
func noSleep(durations *[]time.Duration) func(ctx context.Context, d time.Duration) bool {
	var mu sync.Mutex
	return func(ctx context.Context, d time.Duration) bool {
		mu.Lock()
		*durations = append(*durations, d)
		mu.Unlock()
		return true
	}
}

func testRegistrar(stub *managerStub) *Registrar {
	registrar := NewRegistrar(Config{
		ManagerOrigin:   stub.server.URL,
		ApplicationCode: "ontofly",
		DisplayName:     "OntoFly",
		UpstreamOrigin:  "http://ontofly.default.svc:8080",
		SpecRevision:    7,
	}, nil)
	return registrar
}

func TestRegisterSuccess(t *testing.T) {
	stub := newManagerStub(t, http.StatusCreated)
	registrar := testRegistrar(stub)

	if err := registrar.Register(context.Background()); err != nil {
		t.Fatalf("register: %v", err)
	}
	if stub.attempts() != 1 {
		t.Fatalf("expected 1 attempt, got %d", stub.attempts())
	}
	body := stub.bodies[0]
	if body.ApplicationCode != "ontofly" || body.DisplayName != "OntoFly" {
		t.Fatalf("unexpected body identity: %+v", body)
	}
	if body.HealthPath != HealthPath || body.ProtocolVersion != 1 || body.SpecRevision != 7 {
		t.Fatalf("unexpected body fields: %+v", body)
	}
	if body.UpstreamOrigin != "http://ontofly.default.svc:8080" {
		t.Fatalf("unexpected upstream origin: %+v", body)
	}
}

func TestRegisterIdempotencyKeyStable(t *testing.T) {
	stub := newManagerStub(t, http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusCreated)
	registrar := testRegistrar(stub)
	var durations []time.Duration
	registrar.sleep = noSleep(&durations)

	if err := registrar.Register(context.Background()); err != nil {
		t.Fatalf("register: %v", err)
	}
	if got, want := registrar.IdempotencyKey(), "ontofly-reg-7"; got != want {
		t.Fatalf("idempotency key = %q, want %q", got, want)
	}
	for i, key := range stub.keys {
		if key != "ontofly-reg-7" {
			t.Fatalf("attempt %d used key %q", i, key)
		}
	}
	if len(durations) != 2 {
		t.Fatalf("expected 2 backoff sleeps, got %d", len(durations))
	}
}

func TestRegisterBadRequestStops(t *testing.T) {
	stub := newManagerStub(t, http.StatusBadRequest)
	registrar := testRegistrar(stub)
	registrar.sleep = noSleep(&[]time.Duration{})

	err := registrar.Register(context.Background())
	if !errors.Is(err, ErrRejected) {
		t.Fatalf("expected ErrRejected, got %v", err)
	}
	if stub.attempts() != 1 {
		t.Fatalf("expected no retries after 400, got %d attempts", stub.attempts())
	}
}

func TestRegisterConflictStops(t *testing.T) {
	stub := newManagerStub(t, http.StatusConflict)
	registrar := testRegistrar(stub)
	registrar.sleep = noSleep(&[]time.Duration{})

	err := registrar.Register(context.Background())
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict, got %v", err)
	}
	if stub.attempts() != 1 {
		t.Fatalf("expected no retries after 409, got %d attempts", stub.attempts())
	}
}

func TestRegisterLicensePendingRetries(t *testing.T) {
	stub := newManagerStub(t, http.StatusUnprocessableEntity, http.StatusUnprocessableEntity, http.StatusCreated)
	registrar := testRegistrar(stub)
	var durations []time.Duration
	registrar.sleep = noSleep(&durations)

	if err := registrar.Register(context.Background()); err != nil {
		t.Fatalf("register: %v", err)
	}
	if stub.attempts() != 3 {
		t.Fatalf("expected 3 attempts, got %d", stub.attempts())
	}
	for _, d := range durations {
		if d != licenseRetryInterval {
			t.Fatalf("expected license retry interval %v, got %v", licenseRetryInterval, d)
		}
	}
}

func TestRegisterBackoffCaps(t *testing.T) {
	// Enough 503s to push the backoff well past the cap, then succeed.
	statuses := make([]int, 12)
	for i := range statuses {
		statuses[i] = http.StatusServiceUnavailable
	}
	statuses = append(statuses, http.StatusCreated)
	stub := newManagerStub(t, statuses...)
	registrar := testRegistrar(stub)
	var durations []time.Duration
	registrar.sleep = noSleep(&durations)

	if err := registrar.Register(context.Background()); err != nil {
		t.Fatalf("register: %v", err)
	}
	maxWithJitter := time.Duration(float64(defaultMaxBackoff) * 1.26)
	for i, d := range durations {
		if d <= 0 {
			t.Fatalf("sleep %d not positive: %v", i, d)
		}
		if d > maxWithJitter {
			t.Fatalf("sleep %d exceeds jittered cap: %v > %v", i, d, maxWithJitter)
		}
	}
	// With 12 retries the backoff must have reached the cap region.
	if durations[len(durations)-1] < defaultMaxBackoff/2 {
		t.Fatalf("backoff did not reach cap region, last sleep %v", durations[len(durations)-1])
	}
}

// errTransport simulates a transport failure without touching the network.
type errTransport struct{}

func (errTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("connection refused")
}

func TestRegisterNetworkErrorRetries(t *testing.T) {
	stub := newManagerStub(t, http.StatusCreated)

	registrar := testRegistrar(stub)
	registrar.client = &http.Client{Transport: errTransport{}}
	calls := 0
	registrar.sleep = func(ctx context.Context, d time.Duration) bool {
		calls++
		if calls == 1 {
			// Restore a working transport for the retry.
			registrar.client = &http.Client{Timeout: 10 * time.Second}
		}
		return true
	}

	if err := registrar.Register(context.Background()); err != nil {
		t.Fatalf("register: %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected 1 backoff sleep, got %d", calls)
	}
}

func TestRegisterContextCancelled(t *testing.T) {
	stub := newManagerStub(t, http.StatusServiceUnavailable)
	registrar := testRegistrar(stub)
	ctx, cancel := context.WithCancel(context.Background())
	registrar.sleep = func(ctx context.Context, d time.Duration) bool {
		cancel()
		return contextSleep(ctx, d)
	}

	err := registrar.Register(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestHealthHandler(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, HealthPath, nil)
	recorder := httptest.NewRecorder()
	HealthHandler(recorder, req)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", recorder.Code)
	}
	if recorder.Body.Len() != 0 {
		t.Fatalf("expected empty body, got %q", recorder.Body.String())
	}
}
