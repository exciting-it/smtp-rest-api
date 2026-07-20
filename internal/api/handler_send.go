package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/exciting-it/smtp-rest-api/internal/idempotency"
	"github.com/exciting-it/smtp-rest-api/internal/idgen"
	"github.com/exciting-it/smtp-rest-api/internal/mailmsg"
	"github.com/exciting-it/smtp-rest-api/internal/smtpclient"
)

// smtpSendFunc matches smtpclient.Send's signature. Overridden in tests so
// handler logic (routing, validation, error mapping, idempotency) can be
// tested without opening real sockets — the real dial/TLS/AUTH behavior is
// covered by internal/smtpclient's own tests.
type smtpSendFunc func(ctx context.Context, params smtpclient.SendParams, timeouts smtpclient.Timeouts) *smtpclient.Error

// SendHandler implements POST /v1/send.
type SendHandler struct {
	limits   Limits
	timeouts smtpclient.Timeouts
	store    *idempotency.Store
	send     smtpSendFunc
	logger   *slog.Logger
}

func NewSendHandler(limits Limits, timeouts smtpclient.Timeouts, store *idempotency.Store, logger *slog.Logger) *SendHandler {
	return &SendHandler{limits: limits, timeouts: timeouts, store: store, send: smtpclient.Send, logger: logger}
}

func (h *SendHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	requestID, _ := idgen.NewV4()

	creds, err := smtpclient.ParseCredentials(r.Header)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), requestID)
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeErr(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body exceeds size limit", requestID)
			return
		}
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "failed to read request body", requestID)
		return
	}

	var req SendRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid JSON body: "+err.Error(), requestID)
		return
	}

	validated, verr := ValidateSendRequest(req, h.limits)
	if verr != nil {
		writeErr(w, http.StatusBadRequest, "VALIDATION_ERROR", verr.Error(), requestID)
		return
	}

	idempotencyKey := r.Header.Get("Idempotency-Key")
	cached, replayed, err := h.store.Execute(r.Context(), idempotencyKey, func() *idempotency.CachedResponse {
		return h.doSend(creds, validated, requestID)
	})
	if err != nil {
		writeErr(w, http.StatusGatewayTimeout, "UPSTREAM_TIMEOUT", "timed out waiting for an in-flight request with the same Idempotency-Key", requestID)
		return
	}

	if replayed {
		w.Header().Set("Idempotent-Replay", "true")
	}
	w.Header().Set("Content-Type", cached.ContentType)
	w.WriteHeader(cached.StatusCode)
	_, _ = w.Write(cached.Body)
}

// doSend performs the actual mail build + SMTP relay. It never touches the
// inbound request's context — only Store.Execute's waiters are bounded by
// that; the send itself must complete for their sake even if this request's
// own client disconnects.
func (h *SendHandler) doSend(creds smtpclient.Credentials, v *ValidatedSend, requestID string) *idempotency.CachedResponse {
	rawMessageID, _ := idgen.NewV4()
	messageID := rawMessageID + "@smtp-rest-api.local"

	msg, err := mailmsg.Build(mailmsg.Message{
		From:        v.FromHeader,
		To:          v.ToHeader,
		Cc:          v.CcHeader,
		ReplyTo:     v.ReplyToHeader,
		Subject:     v.Subject,
		Text:        v.Text,
		HTML:        v.HTML,
		Attachments: v.Attachments,
		MessageID:   messageID,
	})
	if err != nil {
		return errResponse(http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), requestID)
	}

	sendErr := h.send(context.Background(), smtpclient.SendParams{
		Creds:        creds,
		EnvelopeFrom: v.FromEnvelope,
		EnvelopeTo:   v.EnvelopeRecipients,
		Message:      msg,
		RequestID:    requestID,
		Logger:       h.logger,
	}, h.timeouts)
	if sendErr != nil {
		return smtpErrResponse(sendErr, requestID)
	}

	body, _ := json.Marshal(SendResponseBody{
		Status:             "sent",
		MessageID:          "<" + messageID + ">",
		AcceptedRecipients: len(v.EnvelopeRecipients),
	})
	return &idempotency.CachedResponse{StatusCode: http.StatusOK, Body: body, ContentType: "application/json"}
}

func smtpErrResponse(err *smtpclient.Error, requestID string) *idempotency.CachedResponse {
	switch err.Kind {
	case smtpclient.KindAuthFailed:
		return errResponse(http.StatusBadGateway, "UPSTREAM_AUTH_FAILED", err.Error(), requestID)
	case smtpclient.KindRejected:
		return errResponse(http.StatusBadGateway, "UPSTREAM_REJECTED", err.Error(), requestID)
	case smtpclient.KindTLSFailed:
		return errResponse(http.StatusBadGateway, "UPSTREAM_TLS_FAILED", err.Error(), requestID)
	case smtpclient.KindConnectFailed:
		return errResponse(http.StatusBadGateway, "UPSTREAM_CONNECT_FAILED", err.Error(), requestID)
	case smtpclient.KindTimeout:
		return errResponse(http.StatusGatewayTimeout, "UPSTREAM_TIMEOUT", err.Error(), requestID)
	default:
		return errResponse(http.StatusInternalServerError, "INTERNAL_ERROR", err.Error(), requestID)
	}
}

func errResponse(status int, code, message, requestID string) *idempotency.CachedResponse {
	s, body := marshalError(status, code, message, requestID)
	return &idempotency.CachedResponse{StatusCode: s, Body: body, ContentType: "application/json"}
}

func writeErr(w http.ResponseWriter, status int, code, message, requestID string) {
	s, body := marshalError(status, code, message, requestID)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(s)
	_, _ = w.Write(body)
}
