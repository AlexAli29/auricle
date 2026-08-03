// Command auricled is the Auricle background service: it watches BlueZ for
// AirPods-family devices, maintains their control channels, and serves the
// local IPC socket used by the desktop UI.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/AlexAli29/auricle/internal/branding"
	"github.com/AlexAli29/auricle/internal/daemon"
	"github.com/AlexAli29/auricle/internal/diagnostics"
	"github.com/AlexAli29/auricle/internal/logging"
	"github.com/AlexAli29/auricle/internal/settings"
)

type config struct {
	logLevel string
	diagnose bool
	version  bool
}

func main() {
	var cfg config
	flag.StringVar(&cfg.logLevel, "log-level", "info", "log level: debug, info, warn, error")
	flag.BoolVar(&cfg.diagnose, "diagnose", false, "run environment diagnostics and exit")
	flag.BoolVar(&cfg.version, "version", false, "print version and exit")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, cfg); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", branding.DaemonName, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg config) error {
	if cfg.version {
		fmt.Printf("%s %s\n", branding.DaemonName, branding.Version)
		return nil
	}
	log := logging.Setup(cfg.logLevel)

	if cfg.diagnose {
		return runDiagnostics(ctx)
	}

	store, err := settings.NewStore()
	if err != nil {
		return err
	}
	d, err := daemon.New(log, store)
	if err != nil {
		return err
	}
	log.Info("starting", "version", branding.Version)
	return d.Run(ctx)
}

// runDiagnostics prints environment checks as human-readable text and exits
// non-zero if any check failed outright.
func runDiagnostics(ctx context.Context) error {
	checks := diagnostics.Run(ctx, nil)
	failed := false
	for _, c := range checks {
		mark := map[string]string{"ok": "✓", "warn": "!", "fail": "✗"}[c.Status]
		fmt.Printf("%s %-32s %s\n", mark, c.Title, c.Detail)
		if c.Status == "fail" {
			failed = true
		}
	}
	if failed {
		return fmt.Errorf("some checks failed")
	}
	return nil
}
