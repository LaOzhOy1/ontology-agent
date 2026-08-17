// Package repo persists business rules independently of ontology versions.
package repo

import (
	"context"

	"ontofly/internal/rule/model"
)

// Repository is the storage contract for business rules.
type Repository interface {
	List(ctx context.Context) ([]model.Rule, error)
	ListActive(ctx context.Context) ([]model.Rule, error)
	Get(ctx context.Context, id string) (*model.Rule, error)
	Create(ctx context.Context, rule *model.Rule) error
	Update(ctx context.Context, rule *model.Rule) error
	Delete(ctx context.Context, id string) error
}
