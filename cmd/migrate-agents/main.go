// Command migrate-agents removes deprecated ontology_file/mapping_file fields
// from Agent JSON definitions and verifies ontology_ref is present.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"ontofly/internal/agentdsl/model"
)

func main() {
	dir := flag.String("dir", "", "directory containing Agent JSON files to migrate")
	file := flag.String("file", "", "single Agent JSON file to migrate")
	verify := flag.Bool("verify-only", false, "only verify without making changes")
	flag.Parse()

	if *dir == "" && *file == "" {
		fatalf("either -dir or -file is required")
	}

	files := []string{}
	if *file != "" {
		files = append(files, *file)
	} else {
		entries, err := os.ReadDir(*dir)
		if err != nil {
			fatalf("read directory %s: %v", *dir, err)
		}
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".json") {
				files = append(files, filepath.Join(*dir, entry.Name()))
			}
		}
	}

	migrated := 0
	skipped := 0
	errors := 0

	for _, path := range files {
		result := migrateAgent(path, *verify)
		fmt.Println(result.message)
		switch result.status {
		case "migrated":
			migrated++
		case "skipped":
			skipped++
		case "error":
			errors++
		}
	}

	fmt.Printf("\nSummary: %d migrated, %d skipped, %d errors\n", migrated, skipped, errors)
	if errors > 0 {
		os.Exit(1)
	}
}

type migrationResult struct {
	status  string // "migrated", "skipped", "error"
	message string
}

func migrateAgent(path string, verifyOnly bool) migrationResult {
	data, err := os.ReadFile(path)
	if err != nil {
		return migrationResult{"error", fmt.Sprintf("[ERROR] %s: read failed: %v", path, err)}
	}

	var definition model.AgentDefinition
	if err := json.Unmarshal(data, &definition); err != nil {
		return migrationResult{"error", fmt.Sprintf("[ERROR] %s: decode failed: %v", path, err)}
	}

	// Check if ontology_ref exists
	if definition.OntologyRef == nil {
		return migrationResult{"error", fmt.Sprintf("[ERROR] %s: missing ontology_ref (required for migration)", path)}
	}

	// Check if ontology_file/mapping_file exist
	hasOntologyFile := definition.OntologyFile != nil
	hasMappingFile := definition.MappingFile != nil

	if !hasOntologyFile && !hasMappingFile {
		return migrationResult{"skipped", fmt.Sprintf("[SKIP] %s: already migrated (no ontology_file/mapping_file)", path)}
	}

	if verifyOnly {
		return migrationResult{"skipped", fmt.Sprintf("[VERIFY] %s: would remove ontology_file=%v mapping_file=%v", path, hasOntologyFile, hasMappingFile)}
	}

	// Backup original file
	backupPath := path + ".bak"
	if err := os.WriteFile(backupPath, data, 0644); err != nil {
		return migrationResult{"error", fmt.Sprintf("[ERROR] %s: backup failed: %v", path, err)}
	}

	// Remove deprecated fields
	definition.OntologyFile = nil
	definition.MappingFile = nil

	// Re-encode
	migrated, err := json.MarshalIndent(definition, "", "  ")
	if err != nil {
		return migrationResult{"error", fmt.Sprintf("[ERROR] %s: encode failed: %v", path, err)}
	}

	if err := os.WriteFile(path, append(migrated, '\n'), 0644); err != nil {
		return migrationResult{"error", fmt.Sprintf("[ERROR] %s: write failed: %v", path, err)}
	}

	removedFields := []string{}
	if hasOntologyFile {
		removedFields = append(removedFields, "ontology_file")
	}
	if hasMappingFile {
		removedFields = append(removedFields, "mapping_file")
	}

	return migrationResult{
		"migrated",
		fmt.Sprintf("[OK] %s: removed %s (backup: %s)", path, strings.Join(removedFields, ", "), backupPath),
	}
}

func fatalf(format string, arguments ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", arguments...)
	os.Exit(1)
}
