package quota

import (
	"errors"
	"testing"
)

func TestExceededErrorsPreserveStableCategory(t *testing.T) {
	if err := TooMany("daily_runs", 11, 10); !errors.Is(err, ErrTooManyRequests) {
		t.Fatalf("TooMany() error = %v", err)
	}
	if err := TooLarge("message_bytes", 11, 10); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("TooLarge() error = %v", err)
	}
}

func TestLoadFromEnvRejectsInvalidLimit(t *testing.T) {
	t.Setenv("ONTOAGENT_QUOTA_DAILY_RUNS", "0")
	if _, err := LoadFromEnv(); err == nil {
		t.Fatal("LoadFromEnv() accepted zero")
	}
}
