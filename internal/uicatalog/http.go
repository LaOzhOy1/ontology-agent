package uicatalog

import (
	"encoding/json"
	"net/http"
)

// Handler serves the backend-owned localized UI metadata catalog.
type Handler struct {
	apiKey  string
	catalog *Catalog
}

// NewHandler creates a UI catalog handler.
func NewHandler(apiKey string, catalog *Catalog) *Handler {
	return &Handler{apiKey: apiKey, catalog: catalog}
}

// ServeHTTP returns the complete small catalog so switching locale needs no refetch.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.setCORSHeaders(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodGet {
		h.writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if h.apiKey != "" && r.Header.Get("X-API-Key") != h.apiKey {
		h.writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if h.catalog == nil {
		h.writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "ui catalog is unavailable"})
		return
	}
	h.writeJSON(w, http.StatusOK, h.catalog)
}

func (h *Handler) setCORSHeaders(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-API-Key, Accept")
	w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
}

func (h *Handler) writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
