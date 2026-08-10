// Package dto defines conversation variable transfer objects.
package dto

// ChatVariable is a conversation variable returned to business services.
type ChatVariable struct {
	Name  string `json:"name"`
	Value any    `json:"value"`
}
