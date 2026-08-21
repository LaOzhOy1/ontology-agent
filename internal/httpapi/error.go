package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"ontofly/internal/tenancy"
)

const (
	CodeInvalidRequest  = "invalid_request"
	CodeUnauthorized    = "unauthorized"
	CodeForbidden       = "forbidden"
	CodeNotFound        = "not_found"
	CodeConflict        = "conflict"
	CodeQuotaExceeded   = "quota_exceeded"
	CodePayloadTooLarge = "payload_too_large"
	CodeInternal        = "internal_error"
)

// ErrorResponse is the stable error envelope for new APIs.
type ErrorResponse struct {
	Error ErrorDetail `json:"error"`
}

// ErrorDetail contains a machine-readable code and request correlation ID.
type ErrorDetail struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

// WriteError writes the stable JSON error contract.
func WriteError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(ErrorResponse{Error: ErrorDetail{
		Code: code, Message: message, RequestID: RequestIDFromContext(r.Context()),
	}})
}

// WriteServiceError maps shared service errors to the stable HTTP contract
// without exposing internal error details.
func WriteServiceError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, tenancy.ErrUnauthenticated):
		WriteError(w, r, http.StatusUnauthorized, CodeUnauthorized, "unauthorized")
	case errors.Is(err, tenancy.ErrForbidden):
		WriteError(w, r, http.StatusForbidden, CodeForbidden, "forbidden")
	case errors.Is(err, tenancy.ErrNotFound):
		WriteError(w, r, http.StatusNotFound, CodeNotFound, "resource not found")
	case errors.Is(err, tenancy.ErrConflict):
		WriteError(w, r, http.StatusConflict, CodeConflict, "resource conflict")
	default:
		WriteError(w, r, http.StatusInternalServerError, CodeInternal, "internal server error")
	}
}
