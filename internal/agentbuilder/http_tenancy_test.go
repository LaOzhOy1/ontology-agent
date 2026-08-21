package agentbuilder

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	agentdto "ontofly/internal/agentdsl/dto"
	"ontofly/internal/auth"
	"ontofly/internal/mcpserver"
	"ontofly/internal/tenancy"
	"ontofly/internal/uicatalog"
)

type tenantCheckingAgentService struct {
	owners      map[string]string
	updateCount int
}

func (s *tenantCheckingAgentService) GetDraft(ctx context.Context, agentID string) (*agentdto.AgentDefinition, error) {
	if err := s.requireOwner(ctx, agentID); err != nil {
		return nil, err
	}
	return &agentdto.AgentDefinition{ID: agentID}, nil
}

func (s *tenantCheckingAgentService) GetRunnableDraft(ctx context.Context, agentID string) (*agentdto.AgentDefinition, error) {
	return s.GetDraft(ctx, agentID)
}

func (s *tenantCheckingAgentService) UpdateDraft(
	ctx context.Context,
	agentID string,
	request agentdto.UpdateDraftRequest,
) (*agentdto.AgentDefinition, error) {
	if err := s.requireOwner(ctx, agentID); err != nil {
		return nil, err
	}
	s.updateCount++
	return &request.Definition, nil
}

func (s *tenantCheckingAgentService) Publish(ctx context.Context, agentID string) (*agentdto.Version, error) {
	if err := s.requireOwner(ctx, agentID); err != nil {
		return nil, err
	}
	return &agentdto.Version{AgentID: agentID}, nil
}

func (s *tenantCheckingAgentService) ListAgents(context.Context) ([]agentdto.AgentSummary, error) {
	return nil, nil
}

func (s *tenantCheckingAgentService) requireOwner(ctx context.Context, agentID string) error {
	user := auth.UserFromContext(ctx)
	if user == nil || s.owners[agentID] != user.UserID {
		return tenancy.ErrNotFound
	}
	return nil
}

func TestBuilderMCPJWTCannotModifyAnotherUsersAgent(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate Ed25519 key: %v", err)
	}
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "OKP",
			"crv": "Ed25519",
			"kid": "builder-test-key",
			"x":   base64.RawURLEncoding.EncodeToString(publicKey),
		}}})
	}))
	defer jwks.Close()

	service := &tenantCheckingAgentService{owners: map[string]string{"user-b-agent": "user-b"}}
	mcpHandler := mcpserver.New("", Tools(service, &uicatalog.Catalog{})...)
	server := httptest.NewServer(auth.JWTMiddleware(jwks.URL, "ontofly")(mcpHandler))
	defer server.Close()

	token := signBuilderJWT(t, privateKey, jwks.URL, "user-a", "org-a")
	body := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "save_agent_draft",
			"arguments": map[string]any{
				"agent_id": "user-b-agent",
				"definition": map[string]any{
					"id":    "user-b-agent",
					"nodes": []any{},
					"edges": []any{},
				},
			},
		},
	}
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal JSON-RPC request: %v", err)
	}
	request, err := http.NewRequest(http.MethodPost, server.URL, bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("build HTTP request: %v", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("call Builder MCP: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
	var rpcResponse struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.NewDecoder(response.Body).Decode(&rpcResponse); err != nil {
		t.Fatalf("decode JSON-RPC response: %v", err)
	}
	if !rpcResponse.Result.IsError {
		t.Fatalf("Builder MCP unexpectedly modified another user's Agent")
	}
	if service.updateCount != 0 {
		t.Fatalf("update count = %d, want 0", service.updateCount)
	}
}

func signBuilderJWT(
	t *testing.T,
	privateKey ed25519.PrivateKey,
	issuer string,
	userID string,
	organizationID string,
) string {
	t.Helper()
	now := time.Now()
	header := map[string]any{"alg": "EdDSA", "typ": "JWT", "kid": "builder-test-key"}
	claims := map[string]any{
		"sub":                userID,
		"preferred_username": userID,
		"aud":                "ontofly",
		"organization_id":    organizationID,
		"application_code":   "ontofly",
		"roles":              []string{"user"},
		"token_type":         "application_access",
		"iss":                issuer,
		"iat":                now.Unix(),
		"nbf":                now.Add(-time.Second).Unix(),
		"exp":                now.Add(30 * time.Second).Unix(),
	}
	headerJSON, err := json.Marshal(header)
	if err != nil {
		t.Fatalf("marshal JWT header: %v", err)
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal JWT claims: %v", err)
	}
	head := base64.RawURLEncoding.EncodeToString(headerJSON)
	payload := base64.RawURLEncoding.EncodeToString(claimsJSON)
	signature := ed25519.Sign(privateKey, []byte(head+"."+payload))
	return head + "." + payload + "." + base64.RawURLEncoding.EncodeToString(signature)
}
