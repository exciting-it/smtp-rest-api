// Command smtp-rest-api is a stateless SMTP-relay REST API: clients supply
// SMTP credentials per request via headers, and the server never persists
// mail-provider secrets of its own.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jason-schell/smtp-rest-api/internal/api"
	"github.com/jason-schell/smtp-rest-api/internal/config"
	"github.com/jason-schell/smtp-rest-api/internal/idempotency"
	"github.com/jason-schell/smtp-rest-api/internal/ratelimit"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false,
		"perform an in-process GET against this instance's own /healthz and exit 0/1; "+
			"used as the Docker HEALTHCHECK since the distroless final image has no shell or curl")
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	if *healthcheck {
		os.Exit(runHealthcheck(cfg.Port))
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	store := idempotency.New(cfg.IdempotencyTTL)
	defer store.Close()

	limiter := ratelimit.New(cfg.RateLimitRPS, cfg.RateLimitBurst)

	server := api.NewServer(cfg, store, limiter, logger)

	errCh := make(chan error, 1)
	go func() {
		var err error
		if cfg.TLSCertFile != "" && cfg.TLSKeyFile != "" {
			logger.Info("starting server with TLS", "addr", server.Addr)
			err = server.ListenAndServeTLS(cfg.TLSCertFile, cfg.TLSKeyFile)
		} else {
			logger.Info("starting server", "addr", server.Addr)
			err = server.ListenAndServe()
		}
		if err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-errCh:
		logger.Error("server failed", "error", err)
		os.Exit(1)
	case sig := <-sigCh:
		logger.Info("shutting down", "signal", sig.String())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		logger.Error("graceful shutdown failed", "error", err)
		os.Exit(1)
	}
}

func runHealthcheck(port string) int {
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
