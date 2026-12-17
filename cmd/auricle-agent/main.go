// Command auricle-agent bridges the desktop session and auricled.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/AlexAli29/auricle/internal/desktop"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	if err := desktop.Run(ctx); err != nil && ctx.Err() == nil {
		slog.Error("desktop agent stopped", "err", err)
		os.Exit(1)
	}
}
