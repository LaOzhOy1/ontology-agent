package service

import (
	"context"

	"ontofly/internal/agentrun/dto"
)

// Adapter is the provider-neutral contract consumed by the Agent runtime.
// Concrete vendor protocols live under internal/modelprovider.
type Adapter interface {
	Invoke(ctx context.Context, request dto.InvokeRequest) (*dto.RunAgentResponse, error)
}
