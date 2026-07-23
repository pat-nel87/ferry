// Command ferryd is the Ferry router daemon. It classifies chat requests into
// local/base/premium routes and never proxies traffic; the extension dispatches.
package main

import (
	"context"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/pat-nel87/ferry/router/internal/classify"
	"github.com/pat-nel87/ferry/router/internal/config"
	"github.com/pat-nel87/ferry/router/internal/embed"
	"github.com/pat-nel87/ferry/router/internal/server"
	"github.com/pat-nel87/ferry/router/internal/telemetry"
)

func main() {
	configPath := flag.String("config", "", "path to daemon config YAML (optional; built-in defaults otherwise)")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Error("config load failed", "err", err)
		os.Exit(1)
	}
	log.Info("config loaded",
		"listen", cfg.Listen,
		"embed_endpoint", cfg.Embedding.Endpoint,
		"embed_model", cfg.Embedding.Model,
		"centroids", cfg.CentroidsPath,
	)

	embedClient := embed.New(cfg.Embedding.Endpoint, cfg.Embedding.Model, time.Duration(cfg.Embedding.TimeoutMS)*time.Millisecond)
	health := server.NewHealthState(embedClient.Configured())
	clf := classify.NewClassifier(cfg, embedClient, health)

	if err := clf.ReloadCentroids(); err != nil {
		// Degraded, not fatal: serve tier 0 plus default and log loudly.
		log.Error("centroids unavailable, serving tier 0 + default only", "err", err)
	} else {
		loaded, buildTime, _ := clf.Status()
		log.Info("centroids loaded", "routes", loaded, "build_time", buildTime)
	}

	logger, err := telemetry.NewLogger(cfg.Telemetry.LogPath, time.Duration(cfg.Telemetry.PendingTTLS)*time.Second)
	if err != nil {
		log.Error("telemetry init failed", "err", err)
		os.Exit(1)
	}
	defer logger.Close()

	srv := server.New(cfg, clf, logger, health, log)

	// Background health probe for the embedding backend.
	probeCtx, stopProbe := context.WithCancel(context.Background())
	defer stopProbe()
	go server.ProbeLoop(probeCtx, embedClient, health, time.Duration(cfg.Embedding.HealthProbeIntervalS)*time.Second)

	httpServer := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	// SIGHUP reloads centroids without downtime.
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	go func() {
		for range hup {
			if err := clf.ReloadCentroids(); err != nil {
				log.Error("SIGHUP centroid reload failed", "err", err)
			} else {
				loaded, buildTime, _ := clf.Status()
				log.Info("SIGHUP centroids reloaded", "routes", loaded, "build_time", buildTime)
			}
		}
	}()

	// Graceful shutdown on SIGINT/SIGTERM.
	go func() {
		term := make(chan os.Signal, 1)
		signal.Notify(term, syscall.SIGINT, syscall.SIGTERM)
		<-term
		log.Info("shutting down")
		stopProbe()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(ctx)
	}()

	log.Info("ferryd listening", "addr", cfg.Listen)
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Error("server error", "err", err)
		os.Exit(1)
	}
}
