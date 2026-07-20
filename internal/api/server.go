package api

import (
	"log/slog"
	"net/http"

	"github.com/exciting-it/smtp-rest-api/internal/config"
	"github.com/exciting-it/smtp-rest-api/internal/idempotency"
	"github.com/exciting-it/smtp-rest-api/internal/ratelimit"
	"github.com/exciting-it/smtp-rest-api/internal/smtpclient"
)

// NewServer wires routes and middleware into an *http.Server, ready to
// ListenAndServe (or ListenAndServeTLS, if cfg has TLS cert/key files).
func NewServer(cfg config.Config, store *idempotency.Store, limiter *ratelimit.Limiter, logger *slog.Logger) *http.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", HealthHandler)

	sendHandler := NewSendHandler(
		Limits{MaxRecipients: cfg.MaxRecipients, MaxAttachments: cfg.MaxAttachments},
		smtpclient.Timeouts{Dial: cfg.SMTPDialTimeout, Handshake: cfg.SMTPHandshakeTimeout, Send: cfg.SMTPSendTimeout},
		store,
		logger,
	)

	var chain http.Handler = sendHandler
	chain = withRecover(logger, chain)
	chain = withRateLimit(limiter, chain)
	chain = withAPIKey(cfg.APIKey, chain)
	chain = withMaxBytes(cfg.MaxRequestBodyBytes, chain)
	chain = withAccessLog(logger, chain)
	mux.Handle("POST /v1/send", chain)

	return &http.Server{
		Addr:         ":" + cfg.Port,
		Handler:      mux,
		ReadTimeout:  cfg.HTTPReadTimeout,
		WriteTimeout: cfg.HTTPWriteTimeout,
		IdleTimeout:  cfg.HTTPIdleTimeout,
	}
}
