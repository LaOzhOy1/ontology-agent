package repo

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"ontofly/internal/ontology/model"
)

// MySQLRepository persists ontology registry records in MySQL.
type MySQLRepository struct {
	db *sql.DB
}

// NewMySQLRepository creates a MySQL-backed ontology registry.
func NewMySQLRepository(db *sql.DB) *MySQLRepository {
	return &MySQLRepository{db: db}
}

// Put creates or replaces an ontology registry record.
func (r *MySQLRepository) Put(ctx context.Context, record model.Record) error {
	metadata, _ := json.Marshal(registryMetadata{
		ClassCount:          record.ClassCount,
		MappedClassCount:    record.MappedClassCount,
		PropertyCount:       record.PropertyCount,
		AxiomCount:          record.AxiomCount,
		EmbeddingCount:      record.EmbeddingCount,
		CapabilityCount:     record.CapabilityCount,
		MappingBindingCount: record.MappingBindingCount,
		QueryPathCount:      record.QueryPathCount,
		StrippedMarkerCount: record.StrippedMarkerCount,
		EmbeddingIndex:      record.EmbeddingIndex,
		EmbeddingModelID:    record.EmbeddingModelID,
		CapabilitySHA256:    record.CapabilitySHA256,
		Error:               record.Error,
	})
	fileMeta, _ := json.Marshal(registryFileMeta{
		OntologyFileName:       record.OntologyFileName,
		UploadedOntologySHA256: record.UploadedOntologySHA256,
		OntologySHA256:         record.OntologySHA256,
		MappingFileName:        record.MappingFileName,
		MappingSHA256:          record.MappingSHA256,
	})

	now := time.Now().UTC()
	if record.CreatedAt.IsZero() {
		record.CreatedAt = now
	}
	record.UpdatedAt = now

	const query = `
INSERT INTO ontofly_ontology_registry
  (namespace, ontology_id, version, title, ontology_type, status, parse_status, graph_uri, metadata, file_metadata, artifact_path, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON DUPLICATE KEY UPDATE
  title=VALUES(title), ontology_type=VALUES(ontology_type), status=VALUES(status),
  parse_status=VALUES(parse_status), graph_uri=VALUES(graph_uri),
  metadata=VALUES(metadata), file_metadata=VALUES(file_metadata),
  artifact_path=VALUES(artifact_path), updated_at=VALUES(updated_at)`

	_, err := r.db.ExecContext(ctx, query,
		record.Namespace, record.OntologyID, record.Version,
		record.Title, record.OntologyType, record.Status, record.ParseStatus,
		record.GraphURI, metadata, fileMeta, record.ArtifactPath,
		record.CreatedAt, record.UpdatedAt)
	if err != nil {
		return fmt.Errorf("put ontology record: %w", err)
	}
	return nil
}

// Get retrieves a single ontology record by composite key.
func (r *MySQLRepository) Get(ctx context.Context, namespace, ontologyID, version string) (*model.Record, error) {
	const query = `
SELECT namespace, ontology_id, version, title, ontology_type, status, parse_status,
       graph_uri, metadata, file_metadata, artifact_path, created_at, updated_at
FROM ontofly_ontology_registry
WHERE namespace = ? AND ontology_id = ? AND version = ?`

	var rec model.Record
	var graphURI, artifactPath sql.NullString
	var metadata, fileMeta []byte

	err := r.db.QueryRowContext(ctx, query, namespace, ontologyID, version).Scan(
		&rec.Namespace, &rec.OntologyID, &rec.Version,
		&rec.Title, &rec.OntologyType, &rec.Status, &rec.ParseStatus,
		&graphURI, &metadata, &fileMeta, &artifactPath,
		&rec.CreatedAt, &rec.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get ontology record: %w", err)
	}
	rec.GraphURI = graphURI.String
	rec.ArtifactPath = artifactPath.String
	r.applyMetadata(&rec, metadata)
	r.applyFileMeta(&rec, fileMeta)
	return &rec, nil
}

// List returns all ontology records in a namespace.
func (r *MySQLRepository) List(ctx context.Context, namespace string) ([]model.Record, error) {
	query := `
SELECT namespace, ontology_id, version, title, ontology_type, status, parse_status,
       graph_uri, metadata, file_metadata, artifact_path, created_at, updated_at
FROM ontofly_ontology_registry`
	args := []any{}
	if namespace != "" {
		query += " WHERE namespace = ?"
		args = append(args, namespace)
	}
	query += " ORDER BY created_at DESC"

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list ontology records: %w", err)
	}
	defer rows.Close()

	var records []model.Record
	for rows.Next() {
		var rec model.Record
		var graphURI, artifactPath sql.NullString
		var metadata, fileMeta []byte
		if err := rows.Scan(
			&rec.Namespace, &rec.OntologyID, &rec.Version,
			&rec.Title, &rec.OntologyType, &rec.Status, &rec.ParseStatus,
			&graphURI, &metadata, &fileMeta, &artifactPath,
			&rec.CreatedAt, &rec.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan ontology record: %w", err)
		}
		rec.GraphURI = graphURI.String
		rec.ArtifactPath = artifactPath.String
		r.applyMetadata(&rec, metadata)
		r.applyFileMeta(&rec, fileMeta)
		records = append(records, rec)
	}
	return records, rows.Err()
}

func (r *MySQLRepository) applyMetadata(rec *model.Record, data []byte) {
	var m registryMetadata
	if json.Unmarshal(data, &m) == nil {
		rec.ClassCount = m.ClassCount
		rec.MappedClassCount = m.MappedClassCount
		rec.PropertyCount = m.PropertyCount
		rec.AxiomCount = m.AxiomCount
		rec.EmbeddingCount = m.EmbeddingCount
		rec.CapabilityCount = m.CapabilityCount
		rec.MappingBindingCount = m.MappingBindingCount
		rec.QueryPathCount = m.QueryPathCount
		rec.StrippedMarkerCount = m.StrippedMarkerCount
		rec.EmbeddingIndex = m.EmbeddingIndex
		rec.EmbeddingModelID = m.EmbeddingModelID
		rec.CapabilitySHA256 = m.CapabilitySHA256
		rec.Error = m.Error
	}
}

func (r *MySQLRepository) applyFileMeta(rec *model.Record, data []byte) {
	var m registryFileMeta
	if json.Unmarshal(data, &m) == nil {
		rec.OntologyFileName = m.OntologyFileName
		rec.UploadedOntologySHA256 = m.UploadedOntologySHA256
		rec.OntologySHA256 = m.OntologySHA256
		rec.MappingFileName = m.MappingFileName
		rec.MappingSHA256 = m.MappingSHA256
	}
}

type registryMetadata struct {
	ClassCount          int    `json:"class_count"`
	MappedClassCount    int    `json:"mapped_class_count"`
	PropertyCount       int    `json:"property_count"`
	AxiomCount          int    `json:"axiom_count"`
	EmbeddingCount      int    `json:"embedding_count"`
	CapabilityCount     int    `json:"capability_count"`
	MappingBindingCount int    `json:"mapping_binding_count"`
	QueryPathCount      int    `json:"query_path_count"`
	StrippedMarkerCount int    `json:"stripped_is_mapped_count"`
	EmbeddingIndex      string `json:"embedding_index,omitempty"`
	EmbeddingModelID    string `json:"embedding_model_id,omitempty"`
	CapabilitySHA256    string `json:"capability_sha256,omitempty"`
	Error               string `json:"error,omitempty"`
}

type registryFileMeta struct {
	OntologyFileName       string `json:"ontology_file_name,omitempty"`
	UploadedOntologySHA256 string `json:"uploaded_ontology_sha256,omitempty"`
	OntologySHA256         string `json:"ontology_sha256,omitempty"`
	MappingFileName        string `json:"mapping_file_name,omitempty"`
	MappingSHA256          string `json:"mapping_sha256,omitempty"`
}
