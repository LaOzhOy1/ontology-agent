package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"ontofly/internal/ontology/model"
)

// Registry persists lifecycle and count metadata.
type Registry interface {
	Put(ctx context.Context, record model.Record) error
	Get(ctx context.Context, namespace, ontologyID, version string) (*model.Record, error)
	List(ctx context.Context, namespace string) ([]model.Record, error)
}

// GraphStore replaces one ontology version's trusted named graph.
type GraphStore interface {
	Put(ctx context.Context, graphURI, turtle string) error
	Delete(ctx context.Context, graphURI string) error
}

// VectorStore replaces searchable class/property vectors for one ontology version.
type VectorStore interface {
	Put(ctx context.Context, index, namespace, ontologyID, version string, entities []model.SearchEntity) error
	Delete(ctx context.Context, index, namespace, ontologyID, version string) error
}

// Embedder creates semantic vectors for ontology entity text.
type Embedder interface {
	ModelID() string
	Embed(ctx context.Context, texts []string) ([][]float64, error)
}

// ArtifactStore saves and reads the trusted TTL/R2RML pair.
type ArtifactStore interface {
	Put(ctx context.Context, bundle model.ArtifactBundle) (string, error)
	Get(ctx context.Context, namespace, ontologyID, version string) (*model.ArtifactBundle, error)
}

// FileArtifactStore stores immutable bundles below a configured root.
type FileArtifactStore struct {
	root string
}

func NewFileArtifactStore(root string) *FileArtifactStore { return &FileArtifactStore{root: root} }

func (s *FileArtifactStore) Put(ctx context.Context, bundle model.ArtifactBundle) (string, error) {
	_ = ctx
	directory := filepath.Join(s.root, safeComponent(bundle.Namespace), safeComponent(bundle.OntologyID), safeComponent(bundle.Version))
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return "", fmt.Errorf("create ontology artifact directory: %w", err)
	}
	files := map[string][]byte{
		"ontology.ttl": []byte(bundle.Ontology.Content),
		"mapping.ttl":  []byte(bundle.Mapping.Content),
	}
	if bundle.Capabilities != nil {
		capabilities, err := json.MarshalIndent(bundle.Capabilities, "", "  ")
		if err != nil {
			return "", fmt.Errorf("encode query capability catalog: %w", err)
		}
		files["capabilities.json"] = capabilities
	}
	manifest, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return "", fmt.Errorf("encode ontology artifact manifest: %w", err)
	}
	files["manifest.json"] = manifest
	for name, content := range files {
		if err := writeFileAtomic(filepath.Join(directory, name), content); err != nil {
			return "", err
		}
	}
	return directory, nil
}

func (s *FileArtifactStore) Get(ctx context.Context, namespace, ontologyID, version string) (*model.ArtifactBundle, error) {
	_ = ctx
	path := filepath.Join(s.root, safeComponent(namespace), safeComponent(ontologyID), safeComponent(version), "manifest.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read ontology artifact manifest: %w", err)
	}
	var bundle model.ArtifactBundle
	if err := json.Unmarshal(data, &bundle); err != nil {
		return nil, fmt.Errorf("decode ontology artifact manifest: %w", err)
	}
	return &bundle, nil
}

// FileGraphStore materializes each named graph as sanitized Turtle for local deployments.
type FileGraphStore struct {
	root string
}

func NewFileGraphStore(root string) *FileGraphStore { return &FileGraphStore{root: root} }

func (s *FileGraphStore) Put(ctx context.Context, graphURI, turtle string) error {
	_ = ctx
	return writeFileAtomic(filepath.Join(s.root, graphFileName(graphURI)), []byte(turtle))
}

func (s *FileGraphStore) Delete(ctx context.Context, graphURI string) error {
	_ = ctx
	err := os.Remove(filepath.Join(s.root, graphFileName(graphURI)))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// HTTPGraphStore uses the SPARQL 1.1 Graph Store protocol supported by Neptune.
// AWS deployments may point Endpoint at a SigV4-signing proxy when IAM auth is enabled.
type HTTPGraphStore struct {
	Endpoint string
	Token    string
	Username string
	Password string
	Client   *http.Client
}

func (s *HTTPGraphStore) Put(ctx context.Context, graphURI, turtle string) error {
	return s.do(ctx, http.MethodPut, graphURI, strings.NewReader(turtle))
}

func (s *HTTPGraphStore) Delete(ctx context.Context, graphURI string) error {
	return s.do(ctx, http.MethodDelete, graphURI, nil)
}

func (s *HTTPGraphStore) do(ctx context.Context, method, graphURI string, body io.Reader) error {
	endpoint, err := url.Parse(strings.TrimRight(s.Endpoint, "/"))
	if err != nil {
		return fmt.Errorf("parse graph store endpoint: %w", err)
	}
	query := endpoint.Query()
	query.Set("graph", graphURI)
	endpoint.RawQuery = query.Encode()
	request, err := http.NewRequestWithContext(ctx, method, endpoint.String(), body)
	if err != nil {
		return fmt.Errorf("create graph store request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	if method == http.MethodPut {
		request.Header.Set("Content-Type", "text/turtle")
	}
	if s.Token != "" {
		request.Header.Set("Authorization", "Bearer "+s.Token)
	} else if s.Username != "" {
		request.SetBasicAuth(s.Username, s.Password)
	}
	client := s.Client
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("execute graph store request: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		message, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return fmt.Errorf("graph store returned HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(message)))
	}
	return nil
}

// FileVectorStore persists local HNSW-ready documents and vectors as JSON.
type FileVectorStore struct {
	path string
	mu   sync.Mutex
}

type vectorFile struct {
	Documents []model.SearchEntity `json:"documents"`
}

func NewFileVectorStore(path string) *FileVectorStore { return &FileVectorStore{path: path} }

func (s *FileVectorStore) Put(ctx context.Context, index, namespace, ontologyID, version string, entities []model.SearchEntity) error {
	_ = ctx
	_ = index
	s.mu.Lock()
	defer s.mu.Unlock()
	store, err := s.loadLocked()
	if err != nil {
		return err
	}
	filtered := store.Documents[:0]
	for _, entity := range store.Documents {
		if entity.Namespace == namespace && entity.OntologyID == ontologyID && entity.Version == version {
			continue
		}
		filtered = append(filtered, entity)
	}
	store.Documents = append(filtered, entities...)
	data, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return fmt.Errorf("encode ontology vector store: %w", err)
	}
	return writeFileAtomic(s.path, data)
}

func (s *FileVectorStore) Delete(ctx context.Context, index, namespace, ontologyID, version string) error {
	return s.Put(ctx, index, namespace, ontologyID, version, nil)
}

func (s *FileVectorStore) loadLocked() (vectorFile, error) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return vectorFile{Documents: []model.SearchEntity{}}, nil
		}
		return vectorFile{}, fmt.Errorf("read ontology vector store: %w", err)
	}
	var store vectorFile
	if err := json.Unmarshal(data, &store); err != nil {
		return vectorFile{}, fmt.Errorf("decode ontology vector store: %w", err)
	}
	return store, nil
}

// OpenSearchVectorStore writes one bulk index document per ontology class/property.
// Endpoint can be OpenSearch directly or a SigV4-signing proxy for Serverless.
type OpenSearchVectorStore struct {
	Endpoint string
	Token    string
	Username string
	Password string
	Client   *http.Client
}

func (s *OpenSearchVectorStore) Put(ctx context.Context, index, namespace, ontologyID, version string, entities []model.SearchEntity) error {
	if len(entities) > 0 {
		if err := s.ensureIndex(ctx, index, len(entities[0].Vector)); err != nil {
			return err
		}
	}
	if err := s.Delete(ctx, index, namespace, ontologyID, version); err != nil {
		return err
	}
	if len(entities) == 0 {
		return nil
	}
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	for _, entity := range entities {
		if err := encoder.Encode(map[string]any{"index": map[string]string{"_index": index, "_id": entity.EmbeddingID}}); err != nil {
			return err
		}
		if err := encoder.Encode(entity); err != nil {
			return err
		}
	}
	status, responseBody, err := s.request(ctx, http.MethodPost, "/_bulk?refresh=true", "application/x-ndjson", &body)
	if err != nil {
		return err
	}
	if status < http.StatusOK || status >= http.StatusMultipleChoices {
		return fmt.Errorf("OpenSearch bulk write returned HTTP %d: %s", status, strings.TrimSpace(string(responseBody)))
	}
	var result struct {
		Errors bool `json:"errors"`
	}
	if err := json.Unmarshal(responseBody, &result); err != nil {
		return fmt.Errorf("decode OpenSearch bulk response: %w", err)
	}
	if result.Errors {
		return fmt.Errorf("OpenSearch bulk write reported item errors: %s", strings.TrimSpace(string(responseBody)))
	}
	return nil
}

func (s *OpenSearchVectorStore) Delete(ctx context.Context, index, namespace, ontologyID, version string) error {
	query := map[string]any{"query": map[string]any{"bool": map[string]any{"filter": []any{
		map[string]any{"term": map[string]string{"namespace": namespace}},
		map[string]any{"term": map[string]string{"ontology_id": ontologyID}},
		map[string]any{"term": map[string]string{"version": version}},
	}}}}
	body, _ := json.Marshal(query)
	status, responseBody, err := s.request(
		ctx, http.MethodPost, "/"+url.PathEscape(index)+"/_delete_by_query?refresh=true", "application/json", bytes.NewReader(body),
	)
	if err != nil {
		return err
	}
	if status == http.StatusNotFound {
		return nil
	}
	if status < http.StatusOK || status >= http.StatusMultipleChoices {
		return fmt.Errorf("OpenSearch delete returned HTTP %d: %s", status, strings.TrimSpace(string(responseBody)))
	}
	return nil
}

func (s *OpenSearchVectorStore) ensureIndex(ctx context.Context, index string, dimensions int) error {
	path := "/" + url.PathEscape(index)
	status, responseBody, err := s.request(ctx, http.MethodHead, path, "application/json", nil)
	if err != nil {
		return err
	}
	if status >= http.StatusOK && status < http.StatusMultipleChoices {
		return nil
	}
	if status != http.StatusNotFound {
		return fmt.Errorf("OpenSearch index probe returned HTTP %d: %s", status, strings.TrimSpace(string(responseBody)))
	}
	payload := map[string]any{
		"settings": map[string]any{"index": map[string]any{"knn": true}},
		"mappings": map[string]any{"properties": map[string]any{
			"namespace":       map[string]string{"type": "keyword"},
			"ontology_id":     map[string]string{"type": "keyword"},
			"version":         map[string]string{"type": "keyword"},
			"uri":             map[string]string{"type": "keyword"},
			"kind":            map[string]string{"type": "keyword"},
			"mapped":          map[string]string{"type": "boolean"},
			"embedding_model": map[string]string{"type": "keyword"},
			"text":            map[string]string{"type": "text"},
			"vector": map[string]any{
				"type": "knn_vector", "dimension": dimensions,
				"method": map[string]any{"name": "hnsw", "space_type": "cosinesimil", "engine": "faiss"},
			},
		}},
	}
	body, _ := json.Marshal(payload)
	status, responseBody, err = s.request(ctx, http.MethodPut, path, "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	if status < http.StatusOK || status >= http.StatusMultipleChoices {
		return fmt.Errorf("OpenSearch index creation returned HTTP %d: %s", status, strings.TrimSpace(string(responseBody)))
	}
	return nil
}

func (s *OpenSearchVectorStore) request(ctx context.Context, method, path, contentType string, body io.Reader) (int, []byte, error) {
	request, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(s.Endpoint, "/")+path, body)
	if err != nil {
		return 0, nil, fmt.Errorf("create OpenSearch request: %w", err)
	}
	request.Header.Set("Content-Type", contentType)
	if s.Token != "" {
		request.Header.Set("Authorization", "Bearer "+s.Token)
	} else if s.Username != "" {
		request.SetBasicAuth(s.Username, s.Password)
	}
	client := s.Client
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, nil, fmt.Errorf("execute OpenSearch request: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return 0, nil, fmt.Errorf("read OpenSearch response: %w", err)
	}
	return response.StatusCode, responseBody, nil
}

// HashEmbedder provides deterministic local vectors so the complete ingest path
// is runnable without a cloud embedding dependency. Production should configure HTTPEmbedder.
type HashEmbedder struct{ Dimensions int }

func (e HashEmbedder) ModelID() string { return "local-hash-v1" }

func (e HashEmbedder) Embed(ctx context.Context, texts []string) ([][]float64, error) {
	_ = ctx
	dimensions := e.Dimensions
	if dimensions <= 0 {
		dimensions = 64
	}
	result := make([][]float64, 0, len(texts))
	for _, text := range texts {
		vector := make([]float64, dimensions)
		for index := 0; index < dimensions; index++ {
			digest := sha256.Sum256([]byte(fmt.Sprintf("%d:%s", index, text)))
			value := float64(int(digest[0])<<8|int(digest[1]))/32767.5 - 1
			vector[index] = value
		}
		result = append(result, vector)
	}
	return result, nil
}

// HTTPEmbedder calls an OpenAI-compatible embeddings endpoint.
type HTTPEmbedder struct {
	Endpoint string
	APIKey   string
	Model    string
	Client   *http.Client
}

func (e *HTTPEmbedder) ModelID() string { return e.Model }

func (e *HTTPEmbedder) Embed(ctx context.Context, texts []string) ([][]float64, error) {
	payload, _ := json.Marshal(map[string]any{"model": e.Model, "input": texts})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, e.Endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("create embedding request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	if e.APIKey != "" {
		request.Header.Set("Authorization", "Bearer "+e.APIKey)
	}
	client := e.Client
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("execute embedding request: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		message, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return nil, fmt.Errorf("embedding endpoint returned HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(message)))
	}
	var result struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode embedding response: %w", err)
	}
	vectors := make([][]float64, len(texts))
	for _, item := range result.Data {
		if item.Index < 0 || item.Index >= len(vectors) {
			return nil, fmt.Errorf("embedding response index %d is out of range", item.Index)
		}
		vectors[item.Index] = item.Embedding
	}
	for index, vector := range vectors {
		if len(vector) == 0 {
			return nil, fmt.Errorf("embedding response is missing vector %d", index)
		}
	}
	return vectors, nil
}

func safeComponent(value string) string {
	digest := sha256.Sum256([]byte(value))
	clean := strings.Map(func(char rune) rune {
		if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '-' || char == '_' || char == '.' {
			return char
		}
		return '_'
	}, value)
	clean = strings.Trim(clean, "._")
	if clean == "" {
		clean = "ontology"
	}
	if len(clean) > 80 {
		clean = clean[:80]
	}
	return clean + "-" + hex.EncodeToString(digest[:6])
}

func graphFileName(graphURI string) string { return safeComponent(graphURI) + ".ttl" }

func writeFileAtomic(path string, content []byte) error {
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return fmt.Errorf("create directory for %s: %w", path, err)
	}
	temporary, err := os.CreateTemp(directory, ".ontofly-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary file for %s: %w", path, err)
	}
	temporaryPath := temporary.Name()
	defer func() { _ = os.Remove(temporaryPath) }()
	if _, err := temporary.Write(content); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("write temporary file for %s: %w", path, err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close temporary file for %s: %w", path, err)
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}
