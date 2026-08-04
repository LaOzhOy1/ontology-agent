package modelprovider

import (
	"context"
	"errors"

	agentrundto "ontofly/internal/agentrun/dto"
)

type fakeManifestProvider struct {
	Base
}

func (f fakeManifestProvider) ListModels(context.Context) ([]string, error) {
	return nil, errors.New("not configured")
}

func (f fakeManifestProvider) Invoke(context.Context, agentrundto.InvokeRequest) (*agentrundto.RunAgentResponse, error) {
	return nil, errors.New("not implemented")
}
