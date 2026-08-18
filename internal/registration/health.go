// Package registration implements the AlitaSense application registration
// flow and the platform health endpoint.
package registration

import "net/http"

// HealthPath is the health endpoint path the Manager probes. It must be
// reachable before registration succeeds.
const HealthPath = "/_alitasense/v1/health"

// HealthHandler answers the AlitaSense health probe with exactly
// 204 No Content. It has no dependencies and never blocks.
func HealthHandler(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}
