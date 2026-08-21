// Package service implements ontology registration and trusted ingestion.
package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"ontofly/internal/ontology/model"
)

// Config controls stable named-graph and vector-index identifiers.
type Config struct {
	GraphBaseURI string
	VectorIndex  string
	IsMappedURI  string
	MaxFileBytes int
}

// IngestRequest is a synchronous ontology publication request.
type IngestRequest struct {
	Namespace    string        `json:"namespace"`
	OntologyID   string        `json:"ontology_id"`
	Version      string        `json:"version"`
	Title        string        `json:"title"`
	Description  string        `json:"description,omitempty"`
	OntologyType string        `json:"ontology_type,omitempty"`
	Ontology     model.TTLFile `json:"ontology"`
	Mapping      model.TTLFile `json:"mapping"`
}

// Service coordinates registry, graph, embedding, vector, and artifact writes.
type Service struct {
	registry  Registry
	graphs    GraphStore
	vectors   VectorStore
	embedder  Embedder
	artifacts ArtifactStore
	config    Config
	now       func() time.Time
	ingestMu  sync.Mutex
}

func New(
	registry Registry,
	graphs GraphStore,
	vectors VectorStore,
	embedder Embedder,
	artifacts ArtifactStore,
	config Config,
) *Service {
	if strings.TrimSpace(config.GraphBaseURI) == "" {
		config.GraphBaseURI = "http://ontofly.dev/graphs"
	}
	if strings.TrimSpace(config.VectorIndex) == "" {
		config.VectorIndex = "ontofly-ontology-embeddings"
	}
	if strings.TrimSpace(config.IsMappedURI) == "" {
		config.IsMappedURI = defaultIsMappedURI
	}
	if config.MaxFileBytes <= 0 {
		config.MaxFileBytes = 20 << 20
	}
	return &Service{
		registry: registry, graphs: graphs, vectors: vectors, embedder: embedder,
		artifacts: artifacts, config: config, now: func() time.Time { return time.Now().UTC() },
	}
}

func (s *Service) Ingest(ctx context.Context, request IngestRequest) (*model.Record, error) {
	s.ingestMu.Lock()
	defer s.ingestMu.Unlock()
	request, err := s.normalizeRequest(request)
	if err != nil {
		return nil, err
	}
	if existing, getErr := s.registry.Get(ctx, request.Namespace, request.OntologyID, request.Version); getErr == nil && existing.Status != model.StatusFailed {
		return nil, fmt.Errorf("ontology %q version %q already exists in namespace %q", request.OntologyID, request.Version, request.Namespace)
	}
	now := s.now()
	record := model.Record{
		Namespace: request.Namespace, OntologyID: request.OntologyID, URI: request.OntologyID,
		Version: request.Version, Title: request.Title, Description: request.Description,
		OntologyType: request.OntologyType, Status: model.StatusIngesting, ParseStatus: "pending",
		OntologyFileName: request.Ontology.FileName, UploadedOntologySHA256: request.Ontology.SHA256,
		OntologySHA256:  request.Ontology.SHA256,
		MappingFileName: request.Mapping.FileName, MappingSHA256: request.Mapping.SHA256,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := s.registry.Put(ctx, record); err != nil {
		return nil, err
	}

	parsed, err := parseAndSanitize(request.Ontology.Content, request.Mapping.Content, s.config.IsMappedURI)
	if err != nil {
		return nil, s.fail(ctx, &record, "parse_error", err)
	}
	if parsed.OntologyURI != "" {
		record.URI = parsed.OntologyURI
	}
	record.ClassCount = parsed.ClassCount
	record.MappedClassCount = parsed.MappedClasses
	record.PropertyCount = parsed.PropertyCount
	record.AxiomCount = parsed.AxiomCount
	record.StrippedMarkerCount = parsed.StrippedMarker
	record.ParseStatus = "ok"
	record.GraphURI = s.graphURI(request.Namespace, request.OntologyID, request.Version)
	record.EmbeddingIndex = s.config.VectorIndex
	record.EmbeddingModelID = s.embedder.ModelID()
	sanitizedOntology := request.Ontology
	sanitizedOntology.Content = parsed.Sanitized
	sanitizedOntology.SHA256 = sha256String(parsed.Sanitized)
	catalog, err := compileCapabilityCatalog(
		request.Namespace, request.OntologyID, request.Version,
		sanitizedOntology.SHA256, request.Mapping.SHA256, request.Mapping.Content, parsed,
	)
	if err != nil {
		return nil, s.fail(ctx, &record, "capability_error", err)
	}
	catalogJSON, err := json.MarshalIndent(catalog, "", "  ")
	if err != nil {
		return nil, s.fail(ctx, &record, "capability_error", fmt.Errorf("encode capability catalog: %w", err))
	}
	record.CapabilityCount = len(catalog.Capabilities)
	record.MappingBindingCount = len(catalog.Mappings)
	record.QueryPathCount = len(catalog.QueryPaths)
	record.CapabilitySHA256 = sha256String(string(catalogJSON))
	record.UpdatedAt = s.now()
	if err := s.registry.Put(ctx, record); err != nil {
		return nil, err
	}

	if err := s.graphs.Put(ctx, record.GraphURI, parsed.Sanitized); err != nil {
		return nil, s.fail(ctx, &record, "graph_error", err)
	}
	documents, err := s.embeddingDocuments(ctx, request, parsed)
	if err != nil {
		_ = s.graphs.Delete(ctx, record.GraphURI)
		return nil, s.fail(ctx, &record, "embedding_error", err)
	}
	if err := s.vectors.Put(ctx, record.EmbeddingIndex, request.Namespace, request.OntologyID, request.Version, documents); err != nil {
		_ = s.graphs.Delete(ctx, record.GraphURI)
		return nil, s.fail(ctx, &record, "vector_error", err)
	}
	record.EmbeddingCount = len(documents)

	bundle := model.ArtifactBundle{
		Namespace: request.Namespace, OntologyID: request.OntologyID, Version: request.Version,
		Ontology: sanitizedOntology, Mapping: request.Mapping, Capabilities: catalog,
	}
	artifactPath, err := s.artifacts.Put(ctx, bundle)
	if err != nil {
		_ = s.vectors.Delete(ctx, record.EmbeddingIndex, request.Namespace, request.OntologyID, request.Version)
		_ = s.graphs.Delete(ctx, record.GraphURI)
		return nil, s.fail(ctx, &record, "artifact_error", err)
	}
	record.ArtifactPath = artifactPath
	record.OntologySHA256 = sanitizedOntology.SHA256
	record.Status = model.StatusPublished
	record.ParseStatus = "ok"
	record.Error = ""
	record.UpdatedAt = s.now()
	if err := s.registry.Put(ctx, record); err != nil {
		return nil, err
	}
	return &record, nil
}

func (s *Service) List(ctx context.Context, namespace string) ([]model.Record, error) {
	namespace = strings.TrimSpace(namespace)
	if namespace == "" {
		namespace = "default"
	}
	return s.registry.List(ctx, namespace)
}

func (s *Service) Get(ctx context.Context, namespace, ontologyID, version string) (*model.Record, error) {
	return s.registry.Get(ctx, defaultString(namespace, "default"), strings.TrimSpace(ontologyID), defaultString(version, "1"))
}

func (s *Service) GetArtifacts(ctx context.Context, namespace, ontologyID, version string) (*model.ArtifactBundle, error) {
	record, err := s.Get(ctx, namespace, ontologyID, version)
	if err != nil {
		return nil, err
	}
	if record == nil {
		return nil, fmt.Errorf("ontology %q version %q not found in namespace %q", ontologyID, version, namespace)
	}
	if record.Status != model.StatusPublished {
		return nil, fmt.Errorf("ontology %q version %q is not published", ontologyID, version)
	}
	return s.artifacts.Get(ctx, record.Namespace, record.OntologyID, record.Version)
}

func (s *Service) GetCapabilities(ctx context.Context, namespace, ontologyID, version string) (*model.CapabilityCatalog, error) {
	bundle, err := s.GetArtifacts(ctx, namespace, ontologyID, version)
	if err != nil {
		return nil, err
	}
	if bundle.Capabilities == nil {
		return nil, fmt.Errorf("ontology %q version %q has no compiled query capabilities", ontologyID, version)
	}
	return bundle.Capabilities, nil
}

func (s *Service) normalizeRequest(request IngestRequest) (IngestRequest, error) {
	request.Namespace = defaultString(request.Namespace, "default")
	request.OntologyID = strings.TrimSpace(request.OntologyID)
	request.Version = defaultString(request.Version, "1")
	request.Title = strings.TrimSpace(request.Title)
	request.OntologyType = defaultString(request.OntologyType, "uploaded")
	if request.OntologyID == "" {
		return IngestRequest{}, fmt.Errorf("ontology_id is required")
	}
	if request.Title == "" {
		request.Title = request.OntologyID
	}
	for name, file := range map[string]*model.TTLFile{"ontology": &request.Ontology, "mapping": &request.Mapping} {
		file.FileName = strings.TrimSpace(file.FileName)
		content := strings.TrimSpace(file.Content)
		if file.FileName == "" || content == "" {
			return IngestRequest{}, fmt.Errorf("%s file_name and content are required", name)
		}
		file.Content = content + "\n"
		if len(file.Content) > s.config.MaxFileBytes {
			return IngestRequest{}, fmt.Errorf("%s exceeds the %d byte limit", name, s.config.MaxFileBytes)
		}
		if file.MediaType == "" {
			file.MediaType = "text/turtle"
		}
		actualHash := sha256String(file.Content)
		if file.SHA256 != "" && !strings.EqualFold(file.SHA256, actualHash) {
			return IngestRequest{}, fmt.Errorf("%s sha256 does not match content", name)
		}
		file.SHA256 = actualHash
	}
	return request, nil
}

func (s *Service) embeddingDocuments(ctx context.Context, request IngestRequest, parsed parsedOntology) ([]model.SearchEntity, error) {
	texts := make([]string, len(parsed.Entities))
	for index, entity := range parsed.Entities {
		texts[index] = strings.TrimSpace(strings.Join([]string{entity.Label, entity.Comment, localIRIName(entity.URI), entity.Kind}, " | "))
	}
	vectors := make([][]float64, 0, len(texts))
	const batchSize = 96
	for start := 0; start < len(texts); start += batchSize {
		end := min(start+batchSize, len(texts))
		batch, err := s.embedder.Embed(ctx, texts[start:end])
		if err != nil {
			return nil, err
		}
		if len(batch) != end-start {
			return nil, fmt.Errorf("embedder returned %d vectors for %d texts", len(batch), end-start)
		}
		vectors = append(vectors, batch...)
	}
	documents := make([]model.SearchEntity, 0, len(parsed.Entities))
	for index, entity := range parsed.Entities {
		id := sha256String(strings.Join([]string{request.Namespace, request.OntologyID, request.Version, entity.URI}, "\x00"))
		documents = append(documents, model.SearchEntity{
			URI: entity.URI, Kind: entity.Kind, Label: entity.Label, Comment: entity.Comment,
			OntologyID: request.OntologyID, Namespace: request.Namespace, Version: request.Version,
			Mapped: entity.Mapped, Text: texts[index], Vector: vectors[index], EmbeddingID: id,
			EmbeddingModel: s.embedder.ModelID(),
		})
	}
	return documents, nil
}

func (s *Service) graphURI(namespace, ontologyID, version string) string {
	return strings.TrimRight(s.config.GraphBaseURI, "/") + "/" + url.PathEscape(namespace) + "/" +
		url.PathEscape(ontologyID) + "/" + url.PathEscape(version)
}

func (s *Service) fail(ctx context.Context, record *model.Record, parseStatus string, cause error) error {
	record.Status = model.StatusFailed
	record.ParseStatus = parseStatus
	record.Error = cause.Error()
	record.UpdatedAt = s.now()
	if err := s.registry.Put(ctx, *record); err != nil {
		return fmt.Errorf("%v; persist failed ontology status: %w", cause, err)
	}
	return cause
}

func defaultString(value, fallback string) string {
	if value = strings.TrimSpace(value); value != "" {
		return value
	}
	return fallback
}

func sha256String(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}
