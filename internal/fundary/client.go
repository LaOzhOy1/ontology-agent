// Package fundary provides the gRPC client used to load pipeline capability catalogs.
package fundary

import (
	"context"
	"crypto/tls"
	"fmt"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	"ontofly/internal/auth"
	pipelinev1 "ontofly/internal/fundary/pb"
)

const defaultTimeout = 30 * time.Second

// CatalogResponse contains the compiled catalog and its source metadata.
type CatalogResponse struct {
	PipelineID      string
	SchemaID        string
	CatalogJSON     []byte
	CompilerVersion string
	OntologySHA256  string
	MappingSHA256   string
	CapabilityCount int32
	TermCount       int32
	QueryPathCount  int32
}

// Client wraps FundaryPipelineService.
type Client struct {
	conn    *grpc.ClientConn
	client  pipelinev1.FundaryPipelineServiceClient
	timeout time.Duration
}

// New creates a Fundary client. Plain addresses and grpc:// targets use
// plaintext, grpcs:// targets use verified TLS, and grpcs+insecure:// targets
// use encrypted transport without certificate verification as required by the
// Manager 8543 application RPC contract.
func New(address string) (*Client, error) {
	target, dialOption, err := dialTarget(address)
	if err != nil {
		return nil, err
	}
	conn, err := grpc.NewClient(target, dialOption)
	if err != nil {
		return nil, fmt.Errorf("create fundary gRPC client: %w", err)
	}
	return &Client{
		conn:    conn,
		client:  pipelinev1.NewFundaryPipelineServiceClient(conn),
		timeout: defaultTimeout,
	}, nil
}

func dialTarget(address string) (string, grpc.DialOption, error) {
	address = strings.TrimSpace(address)
	if address == "" {
		return "", nil, fmt.Errorf("fundary gRPC address is required")
	}
	if target, found := strings.CutPrefix(address, "grpcs+insecure://"); found {
		if strings.TrimSpace(target) == "" {
			return "", nil, fmt.Errorf("fundary gRPC address is required")
		}
		creds := credentials.NewTLS(&tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: true, // Manager 8543 uses a process-local self-signed certificate.
		})
		return target, grpc.WithTransportCredentials(creds), nil
	}
	if target, found := strings.CutPrefix(address, "grpcs://"); found {
		if strings.TrimSpace(target) == "" {
			return "", nil, fmt.Errorf("fundary gRPC address is required")
		}
		creds := credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12})
		return target, grpc.WithTransportCredentials(creds), nil
	}
	if target, found := strings.CutPrefix(address, "grpc://"); found {
		address = target
	}
	if strings.TrimSpace(address) == "" {
		return "", nil, fmt.Errorf("fundary gRPC address is required")
	}
	return address, grpc.WithTransportCredentials(insecure.NewCredentials()), nil
}

// Close releases the underlying gRPC connection.
func (c *Client) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

// GetCapabilityCatalog loads a pre-compiled CapabilityCatalog for one pipeline.
func (c *Client) GetCapabilityCatalog(
	ctx context.Context,
	pipelineID string,
	applyRules bool,
) (*CatalogResponse, error) {
	pipelineID = strings.TrimSpace(pipelineID)
	if pipelineID == "" {
		return nil, fmt.Errorf("pipeline ID is required")
	}
	user := auth.UserFromContext(ctx)
	if user == nil || strings.TrimSpace(user.RawToken) == "" {
		return nil, fmt.Errorf("authenticated user bearer token is required for Fundary")
	}
	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	callCtx = metadata.AppendToOutgoingContext(callCtx, "authorization", "Bearer "+user.RawToken)

	response, err := c.client.GetCapabilityCatalog(callCtx, &pipelinev1.GetCapabilityCatalogRequest{
		PipelineId: pipelineID,
		ApplyRules: applyRules,
	})
	if err != nil {
		return nil, fmt.Errorf("get capability catalog: %w", err)
	}
	if len(response.GetCatalogJson()) == 0 {
		return nil, fmt.Errorf("Fundary returned an empty capability catalog")
	}
	return &CatalogResponse{
		PipelineID:      response.GetPipelineId(),
		SchemaID:        response.GetSchemaId(),
		CatalogJSON:     append([]byte(nil), response.GetCatalogJson()...),
		CompilerVersion: response.GetCompilerVersion(),
		OntologySHA256:  response.GetOntologySha256(),
		MappingSHA256:   response.GetMappingSha256(),
		CapabilityCount: response.GetCapabilityCount(),
		TermCount:       response.GetTermCount(),
		QueryPathCount:  response.GetQueryPathCount(),
	}, nil
}
