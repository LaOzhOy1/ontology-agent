package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ontofly/internal/ontology/model"
)

func TestOpenSearchVectorStoreCreatesHNSWIndexAndBulkWrites(t *testing.T) {
	requests := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests = append(requests, r.Method+" "+r.URL.RequestURI()+" "+string(body))
		switch {
		case r.Method == http.MethodHead:
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPut:
			var mapping map[string]any
			if err := json.Unmarshal(body, &mapping); err != nil {
				t.Fatalf("decode index mapping: %v", err)
			}
			properties := mapping["mappings"].(map[string]any)["properties"].(map[string]any)
			vector := properties["vector"].(map[string]any)
			if vector["type"] != "knn_vector" || vector["dimension"].(float64) != 3 {
				t.Fatalf("vector mapping = %#v", vector)
			}
			method := vector["method"].(map[string]any)
			if method["name"] != "hnsw" {
				t.Fatalf("vector method = %#v", method)
			}
			_, _ = w.Write([]byte(`{"acknowledged":true}`))
		case strings.Contains(r.URL.Path, "_delete_by_query"):
			_, _ = w.Write([]byte(`{"deleted":0}`))
		case r.URL.Path == "/_bulk":
			if r.Header.Get("Content-Type") != "application/x-ndjson" || !strings.Contains(string(body), `"ontology_id":"business"`) {
				t.Fatalf("bulk request = %s", body)
			}
			_, _ = w.Write([]byte(`{"errors":false,"items":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	store := &OpenSearchVectorStore{Endpoint: server.URL, Client: server.Client()}
	err := store.Put(context.Background(), "ontology-index", "default", "business", "1", []model.SearchEntity{{
		EmbeddingID: "doc-1", OntologyID: "business", Namespace: "default", Version: "1", Vector: []float64{0.1, 0.2, 0.3},
	}})
	if err != nil {
		t.Fatalf("Put returned error: %v\nrequests=%#v", err, requests)
	}
	if len(requests) != 4 {
		t.Fatalf("requests = %#v", requests)
	}
}
