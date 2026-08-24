package fundary

import (
	"context"
	"crypto/tls"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"

	"ontofly/internal/auth"
	pipelinev1 "ontofly/internal/fundary/pb"
)

type testFundaryServer struct {
	pipelinev1.UnimplementedFundaryPipelineServiceServer
	authorization string
}

func (s *testFundaryServer) GetCapabilityCatalog(
	ctx context.Context,
	request *pipelinev1.GetCapabilityCatalogRequest,
) (*pipelinev1.GetCapabilityCatalogResponse, error) {
	if values := metadata.ValueFromIncomingContext(ctx, "authorization"); len(values) > 0 {
		s.authorization = values[0]
	}
	return &pipelinev1.GetCapabilityCatalogResponse{
		PipelineId:      request.GetPipelineId(),
		SchemaId:        "schema-a",
		CatalogJson:     []byte(`{"schema_version":"1"}`),
		CompilerVersion: "fundary/v0.1",
		CapabilityCount: 3,
	}, nil
}

func TestClientGetCapabilityCatalogForwardsJWT(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	handler := &testFundaryServer{}
	pipelinev1.RegisterFundaryPipelineServiceServer(server, handler)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	client, err := New("grpc://" + listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	ctx := auth.ContextWithUser(context.Background(), &auth.UserContext{RawToken: "user-token"})
	response, err := client.GetCapabilityCatalog(ctx, "pipeline-a", true)
	if err != nil {
		t.Fatalf("GetCapabilityCatalog returned error: %v", err)
	}
	if handler.authorization != "Bearer user-token" {
		t.Fatalf("authorization metadata = %q", handler.authorization)
	}
	if response.PipelineID != "pipeline-a" ||
		response.SchemaID != "schema-a" ||
		response.CapabilityCount != 3 {
		t.Fatalf("response = %#v", response)
	}
}

func TestClientGetCapabilityCatalogRequiresAuthenticatedUser(t *testing.T) {
	client := &Client{}
	_, err := client.GetCapabilityCatalog(context.Background(), "pipeline-a", true)
	if err == nil {
		t.Fatal("expected missing authenticated user error")
	}
}

func TestDialTargetSupportsManagerInsecureTLS(t *testing.T) {
	target, option, err := dialTarget("grpcs+insecure://manager.test:8543")
	if err != nil {
		t.Fatal(err)
	}
	if target != "manager.test:8543" || option == nil {
		t.Fatalf("target = %q, option = %#v", target, option)
	}
}

func TestClientConnectsWithManagerInsecureTLS(t *testing.T) {
	certificate, err := testTLSCertificate()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{
		Certificates: []tls.Certificate{certificate},
		MinVersion:   tls.VersionTLS12,
	})))
	handler := &testFundaryServer{}
	pipelinev1.RegisterFundaryPipelineServiceServer(server, handler)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	client, err := New("grpcs+insecure://" + listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	ctx := auth.ContextWithUser(context.Background(), &auth.UserContext{RawToken: "manager-user-token"})
	if _, err := client.GetCapabilityCatalog(ctx, "pipeline-a", true); err != nil {
		t.Fatalf("GetCapabilityCatalog returned error: %v", err)
	}
	if handler.authorization != "Bearer manager-user-token" {
		t.Fatalf("authorization metadata = %q", handler.authorization)
	}
}
