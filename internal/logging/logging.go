package logging

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"sync/atomic"
)

var nextNode atomic.Uint64

func Component(logger *slog.Logger, name string) *slog.Logger {
	if logger == nil {
		logger = slog.Default()
	}

	return logger.With("component", name)
}

// Node assigns a process-local label that does not identify the stored profile.
func Node(logger *slog.Logger) *slog.Logger {
	if logger == nil {
		logger = slog.Default()
	}

	return logger.With("node", nextNode.Add(1))
}

// Failure uses an allowlisted cause type in place of the raw error.
func Failure(logger *slog.Logger, level slog.Level, message, op, code string, err error, fields ...slog.Attr) {
	attrs := []slog.Attr{
		slog.String("op", op),
		slog.String("code", code),
		slog.String("cause_type", causeType(err)),
	}

	logger.LogAttrs(context.Background(), level, message, append(attrs, fields...)...)
}

func causeType(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded):
		return "timeout"
	case errors.Is(err, net.ErrClosed):
		return "closed"
	case errors.Is(err, os.ErrNotExist):
		return "not_found"
	case errors.Is(err, os.ErrPermission):
		return "permission"
	}

	if _, ok := errors.AsType[*os.PathError](err); ok {
		return "filesystem"
	}

	if _, ok := errors.AsType[net.Error](err); ok {
		return "network"
	}

	return "unknown"
}
