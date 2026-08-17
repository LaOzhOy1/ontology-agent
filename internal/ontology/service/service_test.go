package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ontofly/internal/ontology/model"
	"ontofly/internal/ontology/repo"
)

func TestIngestPublishesTrustedGraphArtifactsAndVectors(t *testing.T) {
	root := t.TempDir()
	registry := repo.NewFileRepository(filepath.Join(root, "registry.json"))
	graphs := NewFileGraphStore(filepath.Join(root, "graphs"))
	vectors := NewFileVectorStore(filepath.Join(root, "vectors.json"))
	artifacts := NewFileArtifactStore(filepath.Join(root, "artifacts"))
	service := New(registry, graphs, vectors, HashEmbedder{Dimensions: 8}, artifacts, Config{
		GraphBaseURI: "http://graphs.example", VectorIndex: "ontology-vectors",
	})

	record, err := service.Ingest(context.Background(), IngestRequest{
		OntologyID: "business", Version: "2026-08", Title: "Business",
		Ontology: model.TTLFile{FileName: "ontology.ttl", Content: parserOntology},
		Mapping:  model.TTLFile{FileName: "mapping.ttl", Content: parserMapping},
	})
	if err != nil {
		t.Fatalf("Ingest returned error: %v", err)
	}
	if record.Status != model.StatusPublished || record.EmbeddingCount != 3 || record.MappedClassCount != 1 {
		t.Fatalf("record = %#v", record)
	}
	if record.GraphURI != "http://graphs.example/default/business/2026-08" || record.ArtifactPath == "" {
		t.Fatalf("storage metadata = %#v", record)
	}
	if record.CapabilityCount != 1 || record.MappingBindingCount != 1 || record.CapabilitySHA256 == "" {
		t.Fatalf("capability metadata = %#v", record)
	}
	bundle, err := service.GetArtifacts(context.Background(), "default", "business", "2026-08")
	if err != nil {
		t.Fatalf("GetArtifacts returned error: %v", err)
	}
	if strings.Contains(bundle.Ontology.Content, "forged:isMapped") || !strings.Contains(bundle.Ontology.Content, defaultIsMappedURI) {
		t.Fatalf("trusted artifact was not sanitized:\n%s", bundle.Ontology.Content)
	}
	if bundle.Ontology.SHA256 != record.OntologySHA256 || bundle.Mapping.SHA256 != record.MappingSHA256 {
		t.Fatalf("artifact hashes do not match registry: bundle=%#v record=%#v", bundle, record)
	}
	if bundle.Capabilities == nil || len(bundle.Capabilities.Capabilities) != 1 || len(bundle.Capabilities.Mappings) != 1 {
		t.Fatalf("compiled capability artifact = %#v", bundle.Capabilities)
	}
	capabilityData, err := os.ReadFile(filepath.Join(record.ArtifactPath, "capabilities.json"))
	if err != nil {
		t.Fatalf("capabilities.json was not persisted: %v", err)
	}
	if sha256String(string(capabilityData)) != record.CapabilitySHA256 {
		t.Fatalf("capabilities.json hash does not match registry")
	}
	loadedCatalog, err := service.GetCapabilities(context.Background(), "default", "business", "2026-08")
	if err != nil || loadedCatalog.CompilerVersion != capabilityCompilerVersion {
		t.Fatalf("GetCapabilities = %#v, %v", loadedCatalog, err)
	}

	vectorData, err := os.ReadFile(filepath.Join(root, "vectors.json"))
	if err != nil {
		t.Fatalf("read vector store: %v", err)
	}
	var stored struct {
		Documents []model.SearchEntity `json:"documents"`
	}
	if err := json.Unmarshal(vectorData, &stored); err != nil {
		t.Fatalf("decode vector store: %v", err)
	}
	if len(stored.Documents) != 3 || len(stored.Documents[0].Vector) != 8 {
		t.Fatalf("stored vectors = %#v", stored.Documents)
	}
}

func TestIngestMarksRegistryFailedWhenGraphWriteFails(t *testing.T) {
	root := t.TempDir()
	registry := repo.NewFileRepository(filepath.Join(root, "registry.json"))
	service := New(
		registry, failingGraphStore{}, NewFileVectorStore(filepath.Join(root, "vectors.json")),
		HashEmbedder{Dimensions: 4}, NewFileArtifactStore(filepath.Join(root, "artifacts")), Config{},
	)
	_, err := service.Ingest(context.Background(), IngestRequest{
		OntologyID: "broken", Ontology: model.TTLFile{FileName: "ontology.ttl", Content: parserOntology},
		Mapping: model.TTLFile{FileName: "mapping.ttl", Content: parserMapping},
	})
	if err == nil || !strings.Contains(err.Error(), "graph unavailable") {
		t.Fatalf("error = %v", err)
	}
	record, getErr := registry.Get(context.Background(), "default", "broken", "1")
	if getErr != nil {
		t.Fatalf("Get returned error: %v", getErr)
	}
	if record.Status != model.StatusFailed || record.ParseStatus != "graph_error" {
		t.Fatalf("failed record = %#v", record)
	}
}

type failingGraphStore struct{}

func (failingGraphStore) Put(context.Context, string, string) error {
	return errors.New("graph unavailable")
}
func (failingGraphStore) Delete(context.Context, string) error { return nil }
