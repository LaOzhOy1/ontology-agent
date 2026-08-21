package service

import (
	"context"
	"errors"
	"testing"

	"ontofly/internal/admin/model"
	"ontofly/internal/auth"
	"ontofly/internal/tenancy"
)

func TestAdministrativeOrganizationScope(t *testing.T) {
	repository := &fakeRepository{agents: []model.Agent{{ID: 2, AgentUID: "agent-a"}}}
	service := New(repository)
	tests := []struct {
		name           string
		user           *auth.UserContext
		organizationID string
		wantErr        error
	}{
		{
			name: "organization admin defaults to own organization",
			user: &auth.UserContext{
				UserID: "admin-a", OrganizationID: "org-a", Role: tenancy.RoleAdmin,
			},
		},
		{
			name: "organization admin cross organization is hidden",
			user: &auth.UserContext{
				UserID: "admin-a", OrganizationID: "org-a", Role: tenancy.RoleAdmin,
			},
			organizationID: "org-b",
			wantErr:        tenancy.ErrNotFound,
		},
		{
			name: "platform admin requires explicit organization",
			user: &auth.UserContext{
				UserID: "platform-a", Role: tenancy.RolePlatformAdmin,
			},
			wantErr: tenancy.ErrForbidden,
		},
		{
			name: "regular user is forbidden",
			user: &auth.UserContext{
				UserID: "user-a", OrganizationID: "org-a", Role: tenancy.RoleUser,
			},
			wantErr: tenancy.ErrForbidden,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := auth.ContextWithUser(context.Background(), tc.user)
			page, err := service.ListAgents(ctx, tc.organizationID, "", 10)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("ListAgents() error = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr == nil {
				if len(page.Items) != 1 || repository.organizationID != "org-a" {
					t.Fatalf("page = %+v organization_id = %q", page, repository.organizationID)
				}
			}
		})
	}
}

func TestPlatformAdminUsesExplicitOrganization(t *testing.T) {
	repository := &fakeRepository{}
	service := New(repository)
	ctx := auth.ContextWithUser(context.Background(), &auth.UserContext{
		UserID: "platform-a", Role: tenancy.RolePlatformAdmin,
	})
	if _, err := service.ListConversations(
		ctx, "org-b", tenancy.ConversationTypeChat, "", 20,
	); err != nil {
		t.Fatalf("ListConversations() error = %v", err)
	}
	if repository.organizationID != "org-b" || repository.access.Scope.OrganizationID != "org-b" {
		t.Fatalf("organization = %q audit = %+v", repository.organizationID, repository.access)
	}
}

type accessRecord struct {
	Scope     tenancy.AccessScope
	Action    string
	RequestID string
}

type fakeRepository struct {
	agents         []model.Agent
	organizationID string
	access         accessRecord
}

func (r *fakeRepository) ListAgents(
	_ context.Context, organizationID string, _ uint64, _ int,
) ([]model.Agent, error) {
	r.organizationID = organizationID
	return r.agents, nil
}

func (r *fakeRepository) ListConversations(
	_ context.Context, organizationID, _ string, _ uint64, _ int,
) ([]model.Conversation, error) {
	r.organizationID = organizationID
	return nil, nil
}

func (r *fakeRepository) ListAuditEvents(
	_ context.Context, query model.Query,
) ([]model.AuditEvent, error) {
	r.organizationID = query.OrganizationID
	return nil, nil
}

func (r *fakeRepository) RecordAccess(
	_ context.Context,
	scope tenancy.AccessScope,
	action, _, _, requestID string,
) error {
	r.access = accessRecord{Scope: scope, Action: action, RequestID: requestID}
	return nil
}
