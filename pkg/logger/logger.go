// Package logger provides a small standard-library logger wrapper.
package logger

import (
	"context"
	"log"
	"os"
)

// Logger writes structured-enough local service logs without external dependencies.
type Logger struct {
	writer *log.Logger
}

// New creates a logger that writes to standard output.
func New() *Logger {
	return &Logger{
		writer: log.New(os.Stdout, "", log.LstdFlags|log.LUTC),
	}
}

// Info records an informational message.
func (l *Logger) Info(ctx context.Context, message string, fields ...any) {
	l.write(ctx, "INFO", message, fields...)
}

// Error records an error message.
func (l *Logger) Error(ctx context.Context, message string, fields ...any) {
	l.write(ctx, "ERROR", message, fields...)
}

func (l *Logger) write(ctx context.Context, level string, message string, fields ...any) {
	if l == nil || l.writer == nil {
		return
	}
	l.writer.Printf("level=%s message=%q fields=%v", level, message, fields)
	_ = ctx
}
