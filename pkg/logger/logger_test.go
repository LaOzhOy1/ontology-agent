package logger

import (
	"bytes"
	"context"
	"log"
	"strings"
	"testing"
)

func TestSensitiveFieldsAreRedacted(t *testing.T) {
	var output bytes.Buffer
	logger := &Logger{writer: log.New(&output, "", 0)}
	logger.Info(
		context.Background(),
		"request",
		"run_id", "run-1",
		"authorization", "Bearer secret.jwt.value",
		"api_key", "provider-secret",
		"system_prompt", "full private prompt",
		"content", "full user message",
	)
	text := output.String()
	for _, secret := range []string{
		"secret.jwt.value", "provider-secret", "full private prompt", "full user message",
	} {
		if strings.Contains(text, secret) {
			t.Fatalf("sensitive value leaked: %q", text)
		}
	}
	if !strings.Contains(text, "run-1") || strings.Count(text, "[REDACTED]") != 4 {
		t.Fatalf("unexpected sanitized log: %q", text)
	}
}
