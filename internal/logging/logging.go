// Package logging configures the process-wide structured logger.
//
// The daemon logs to stderr; when run under systemd, journald captures the
// stream, so no file handling is needed here.
package logging

import (
	"log/slog"
	"os"
	"strings"
)

// Setup installs a text slog handler at the given level ("debug", "info",
// "warn", "error"; unknown values mean info) and returns the logger.
func Setup(level string) *slog.Logger {
	var lvl slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn", "warning":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl}))
	slog.SetDefault(logger)
	return logger
}
