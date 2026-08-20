// Package uicatalog loads localized, non-secret metadata used by the Web editor.
package uicatalog

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// LocalizedText maps a BCP 47 locale to its display copy.
type LocalizedText map[string]string

// Locale describes one language offered by the editor.
type Locale struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	ShortLabel string `json:"short_label"`
}

// CatalogParameter documents one tool argument for the editor's debug dialog.
type CatalogParameter struct {
	Name        string        `json:"name"`
	Type        string        `json:"type"`
	Required    bool          `json:"required"`
	Description LocalizedText `json:"description"`
}

// CatalogItem is a localized application type, node type, Skill, or tool.
type CatalogItem struct {
	ID               string             `json:"id"`
	Name             LocalizedText      `json:"name"`
	DefaultName      LocalizedText      `json:"default_name,omitempty"`
	ShortDescription LocalizedText      `json:"short_description,omitempty"`
	Description      LocalizedText      `json:"description"`
	Parameters       []CatalogParameter `json:"parameters,omitempty"`
	Tools            []CatalogItem      `json:"tools,omitempty"`
}

// MCPServer is a localized MCP server with the tools it exposes.
type MCPServer struct {
	ID          string        `json:"id"`
	Name        LocalizedText `json:"name"`
	Description LocalizedText `json:"description"`
	Tools       []CatalogItem `json:"tools,omitempty"`
}

// Catalog is the backend-owned presentation catalog returned to the editor.
type Catalog struct {
	DefaultLocale    string        `json:"default_locale"`
	Locales          []Locale      `json:"locales"`
	ApplicationTypes []CatalogItem `json:"application_types"`
	NodeTypes        []CatalogItem `json:"node_types"`
	Skills           []CatalogItem `json:"skills"`
	MCPServers       []MCPServer   `json:"mcp_servers"`
}

// Load reads and validates a UI catalog JSON file.
func Load(path string) (*Catalog, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read ui catalog: %w", err)
	}
	var catalog Catalog
	if err := json.Unmarshal(data, &catalog); err != nil {
		return nil, fmt.Errorf("decode ui catalog: %w", err)
	}
	if err := catalog.Validate(); err != nil {
		return nil, err
	}
	return &catalog, nil
}

// Validate checks locale coverage and stable identifier uniqueness.
func (c Catalog) Validate() error {
	if strings.TrimSpace(c.DefaultLocale) == "" {
		return fmt.Errorf("validate ui catalog: default_locale is required")
	}
	locales := map[string]bool{}
	localeIDs := make([]string, 0, len(c.Locales))
	for _, locale := range c.Locales {
		if locale.ID == "" || locale.Label == "" {
			return fmt.Errorf("validate ui catalog: locale id and label are required")
		}
		if locales[locale.ID] {
			return fmt.Errorf("validate ui catalog: duplicate locale %q", locale.ID)
		}
		locales[locale.ID] = true
		localeIDs = append(localeIDs, locale.ID)
	}
	if !locales[c.DefaultLocale] {
		return fmt.Errorf("validate ui catalog: default locale %q is not supported", c.DefaultLocale)
	}
	groups := []struct {
		name  string
		items []CatalogItem
	}{
		{name: "application_types", items: c.ApplicationTypes},
		{name: "node_types", items: c.NodeTypes},
		{name: "skills", items: c.Skills},
	}
	for _, group := range groups {
		if err := validateItems(group.name, group.items, localeIDs); err != nil {
			return err
		}
	}
	serverIDs := map[string]bool{}
	for _, server := range c.MCPServers {
		if server.ID == "" || !hasAllLocales(server.Name, localeIDs) || !hasAllLocales(server.Description, localeIDs) {
			return fmt.Errorf("validate ui catalog: mcp server id, name, and description are required")
		}
		if serverIDs[server.ID] {
			return fmt.Errorf("validate ui catalog: duplicate mcp server %q", server.ID)
		}
		serverIDs[server.ID] = true
		if err := validateItems("mcp_servers."+server.ID+".tools", server.Tools, localeIDs); err != nil {
			return err
		}
	}
	return nil
}

// ValidateBindings ensures presentation entries match runtime Skill and MCP registrations.
func (c Catalog) ValidateBindings(skillIDs []string, mcpServerIDs []string) error {
	if err := validateExactIDs("skills", catalogItemIDs(c.Skills), skillIDs); err != nil {
		return err
	}
	serverIDs := make([]string, 0, len(c.MCPServers))
	for _, server := range c.MCPServers {
		serverIDs = append(serverIDs, server.ID)
	}
	return validateExactIDs("mcp_servers", serverIDs, mcpServerIDs)
}

func validateItems(group string, items []CatalogItem, locales []string) error {
	ids := map[string]bool{}
	for _, item := range items {
		if item.ID == "" || !hasAllLocales(item.Name, locales) || !hasAllLocales(item.Description, locales) {
			return fmt.Errorf("validate ui catalog: %s item id, name, and description are required for every locale", group)
		}
		if ids[item.ID] {
			return fmt.Errorf("validate ui catalog: duplicate %s id %q", group, item.ID)
		}
		ids[item.ID] = true
		if err := validateItems(group+"."+item.ID+".tools", item.Tools, locales); err != nil {
			return err
		}
	}
	return nil
}

func hasAllLocales(text LocalizedText, locales []string) bool {
	for _, locale := range locales {
		if strings.TrimSpace(text[locale]) == "" {
			return false
		}
	}
	return true
}

func catalogItemIDs(items []CatalogItem) []string {
	result := make([]string, 0, len(items))
	for _, item := range items {
		result = append(result, item.ID)
	}
	return result
}

func validateExactIDs(group string, catalogIDs []string, runtimeIDs []string) error {
	catalogSet := make(map[string]bool, len(catalogIDs))
	for _, id := range catalogIDs {
		catalogSet[id] = true
	}
	runtimeSet := make(map[string]bool, len(runtimeIDs))
	for _, id := range runtimeIDs {
		runtimeSet[id] = true
		if !catalogSet[id] {
			return fmt.Errorf("validate ui catalog bindings: runtime %s id %q has no presentation entry", group, id)
		}
	}
	for _, id := range catalogIDs {
		if !runtimeSet[id] {
			return fmt.Errorf("validate ui catalog bindings: %s presentation id %q is not registered at runtime", group, id)
		}
	}
	return nil
}
