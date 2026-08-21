// Package service enforces administrative tenant boundaries.
package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"ontofly/internal/admin/model"
	"ontofly/internal/httpapi"
	"ontofly/internal/tenancy"
)

type Repository interface {
	ListAgents(context.Context, string, uint64, int) ([]model.Agent, error)
	ListConversations(context.Context, string, string, uint64, int) ([]model.Conversation, error)
	ListAuditEvents(context.Context, model.Query) ([]model.AuditEvent, error)
	RecordAccess(context.Context, tenancy.AccessScope, string, string, string, string) error
}

type Service struct {
	repository Repository
}

func New(repository Repository) *Service {
	return &Service{repository: repository}
}

func (s *Service) ListAgents(
	ctx context.Context,
	organizationID,
	cursor string,
	limit int,
) (model.Page[model.Agent], error) {
	scope, organizationID, beforeID, limit, err := s.queryScope(ctx, organizationID, cursor, limit)
	if err != nil {
		return model.Page[model.Agent]{}, err
	}
	agents, err := s.repository.ListAgents(ctx, organizationID, beforeID, limit+1)
	if err != nil {
		return model.Page[model.Agent]{}, err
	}
	page := makePage(agents, limit, func(item model.Agent) uint64 { return item.ID })
	err = s.repository.RecordAccess(
		ctx, auditScope(scope, organizationID), "admin.agents.list",
		"organization", organizationID, httpapi.RequestIDFromContext(ctx),
	)
	return page, err
}

func (s *Service) ListConversations(
	ctx context.Context,
	organizationID,
	conversationType,
	cursor string,
	limit int,
) (model.Page[model.Conversation], error) {
	scope, organizationID, beforeID, limit, err := s.queryScope(ctx, organizationID, cursor, limit)
	if err != nil {
		return model.Page[model.Conversation]{}, err
	}
	conversations, err := s.repository.ListConversations(
		ctx, organizationID, conversationType, beforeID, limit+1,
	)
	if err != nil {
		return model.Page[model.Conversation]{}, err
	}
	page := makePage(conversations, limit, func(item model.Conversation) uint64 { return item.ID })
	err = s.repository.RecordAccess(
		ctx, auditScope(scope, organizationID), "admin."+conversationType+".list",
		conversationType, organizationID, httpapi.RequestIDFromContext(ctx),
	)
	return page, err
}

func (s *Service) ListAuditEvents(
	ctx context.Context,
	query model.Query,
	cursor string,
) (model.Page[model.AuditEvent], error) {
	scope, organizationID, beforeID, limit, err := s.queryScope(
		ctx, query.OrganizationID, cursor, query.Limit,
	)
	if err != nil {
		return model.Page[model.AuditEvent]{}, err
	}
	query.OrganizationID = organizationID
	query.BeforeID = beforeID
	query.Limit = limit + 1
	events, err := s.repository.ListAuditEvents(ctx, query)
	if err != nil {
		return model.Page[model.AuditEvent]{}, err
	}
	page := makePage(events, limit, func(item model.AuditEvent) uint64 { return item.ID })
	err = s.repository.RecordAccess(
		ctx, auditScope(scope, organizationID), "admin.audit.list",
		"audit_event", organizationID, httpapi.RequestIDFromContext(ctx),
	)
	return page, err
}

func (s *Service) queryScope(
	ctx context.Context,
	organizationID,
	cursor string,
	limit int,
) (tenancy.AccessScope, string, uint64, int, error) {
	scope, err := tenancy.RequireOrgAdmin(ctx)
	if err != nil {
		return tenancy.AccessScope{}, "", 0, 0, err
	}
	organizationID = strings.TrimSpace(organizationID)
	switch scope.Role {
	case tenancy.RoleAdmin:
		if organizationID == "" {
			organizationID = scope.OrganizationID
		}
		if organizationID != scope.OrganizationID {
			return tenancy.AccessScope{}, "", 0, 0, tenancy.ErrNotFound
		}
	case tenancy.RolePlatformAdmin:
		if organizationID == "" {
			return tenancy.AccessScope{}, "", 0, 0, tenancy.ErrForbidden
		}
	default:
		return tenancy.AccessScope{}, "", 0, 0, tenancy.ErrForbidden
	}
	beforeID, err := decodeCursor(cursor)
	if err != nil {
		return tenancy.AccessScope{}, "", 0, 0, err
	}
	if limit < 1 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	return scope, organizationID, beforeID, limit, nil
}

func decodeCursor(cursor string) (uint64, error) {
	cursor = strings.TrimSpace(cursor)
	if cursor == "" {
		return 0, nil
	}
	value, err := strconv.ParseUint(cursor, 10, 64)
	if err != nil || value == 0 {
		return 0, fmt.Errorf("invalid cursor")
	}
	return value, nil
}

func makePage[T any](
	items []T,
	limit int,
	id func(T) uint64,
) model.Page[T] {
	page := model.Page[T]{Items: items[:min(len(items), limit)]}
	if len(items) > limit {
		page.NextCursor = strconv.FormatUint(id(items[limit-1]), 10)
	}
	return page
}

func auditScope(scope tenancy.AccessScope, organizationID string) tenancy.AccessScope {
	if scope.Role == tenancy.RolePlatformAdmin {
		scope.OrganizationID = organizationID
	}
	return scope
}
