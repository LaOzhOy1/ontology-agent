package metrics

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandlerExportsProcessCounters(t *testing.T) {
	IncIdempotencyHit()
	IncAuthDenial()
	AddStaleRecoveries(2)
	IncQuotaDenial()
	response := httptest.NewRecorder()
	NewHandler(nil).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
	for _, metric := range []string{
		"ontofly_idempotency_hits_total",
		"ontofly_auth_denials_total",
		"ontofly_stale_run_recoveries_total",
		"ontofly_quota_denials_total",
	} {
		if !strings.Contains(response.Body.String(), metric) {
			t.Fatalf("missing %s in %q", metric, response.Body.String())
		}
	}
}
