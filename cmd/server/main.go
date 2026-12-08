package main

import (
	"log/slog"
	"os"

	"github.com/vioira/viorka/internal/app"
	"github.com/vioira/viorka/internal/platform/config"
)

func main() {
	cfg, err := config.FromEnv()
	if err != nil {
		slog.Error("invalid config", "error", err)
		os.Exit(2)
	}
	if len(os.Args) > 1 {
		if len(os.Args) != 2 || os.Args[1] != "healthcheck" {
			slog.Error("usage: viorka-server [healthcheck]")
			os.Exit(2)
		}
		if err := checkReady(cfg); err != nil {
			slog.Error("readiness check failed", "error", err)
			os.Exit(1)
		}
		return
	}
	if err := app.Run(cfg); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}
