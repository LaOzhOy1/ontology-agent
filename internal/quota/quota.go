// Package quota defines production resource limits and stable limit errors.
package quota

import (
	"errors"
	"fmt"
	"os"
	"strconv"
)

var (
	ErrTooManyRequests = errors.New("quota exceeded")
	ErrPayloadTooLarge = errors.New("payload too large")
)

type Limits struct {
	ActiveChats          int
	ActiveBuilderThreads int
	DailyRuns            int
	ConversationMessages int
	MessageBytes         int
	MetadataBytes        int
	SnapshotBytes        int
}

func DefaultLimits() Limits {
	return Limits{
		ActiveChats:          100,
		ActiveBuilderThreads: 50,
		DailyRuns:            1000,
		ConversationMessages: 10000,
		MessageBytes:         64 << 10,
		MetadataBytes:        256 << 10,
		SnapshotBytes:        1 << 20,
	}
}

func LoadFromEnv() (Limits, error) {
	limits := DefaultLimits()
	values := []struct {
		name   string
		target *int
	}{
		{name: "ONTOAGENT_QUOTA_ACTIVE_CHATS", target: &limits.ActiveChats},
		{name: "ONTOAGENT_QUOTA_ACTIVE_BUILDER_THREADS", target: &limits.ActiveBuilderThreads},
		{name: "ONTOAGENT_QUOTA_DAILY_RUNS", target: &limits.DailyRuns},
		{name: "ONTOAGENT_QUOTA_CONVERSATION_MESSAGES", target: &limits.ConversationMessages},
		{name: "ONTOAGENT_QUOTA_MESSAGE_BYTES", target: &limits.MessageBytes},
		{name: "ONTOAGENT_QUOTA_METADATA_BYTES", target: &limits.MetadataBytes},
		{name: "ONTOAGENT_QUOTA_SNAPSHOT_BYTES", target: &limits.SnapshotBytes},
	}
	for _, value := range values {
		raw := os.Getenv(value.name)
		if raw == "" {
			continue
		}
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			return Limits{}, fmt.Errorf("%s must be a positive integer", value.name)
		}
		*value.target = parsed
	}
	return limits, nil
}

type ExceededError struct {
	Limit   string
	Current int64
	Maximum int
	Cause   error
}

func (e *ExceededError) Error() string {
	return fmt.Sprintf("%s quota exceeded (%d/%d)", e.Limit, e.Current, e.Maximum)
}

func (e *ExceededError) Unwrap() error {
	return e.Cause
}

func TooMany(limit string, current int64, maximum int) error {
	return &ExceededError{
		Limit: limit, Current: current, Maximum: maximum, Cause: ErrTooManyRequests,
	}
}

func TooLarge(limit string, current int64, maximum int) error {
	return &ExceededError{
		Limit: limit, Current: current, Maximum: maximum, Cause: ErrPayloadTooLarge,
	}
}
