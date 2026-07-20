package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/exciting-it/smtp-rest-api/internal/idempotency"
	"github.com/exciting-it/smtp-rest-api/internal/smtpclient"
)

func newTestHandler(t *testing.T, send smtpSendFunc) (*SendHandler, *idempotency.Store) {
	t.Helper()
	store := idempotency.New(time.Hour)
	t.Cleanup(store.Close)
	h := NewSendHandler(Limits{MaxRecipients: 50, MaxAttachments: 10}, smtpclient.Timeouts{
		Dial: time.Second, Handshake: time.Second, Send: time.Second,
	}, store, discardLogger())
	h.send = send
	return h, store
}

func validSendHTTPRequest(body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/v1/send", strings.NewReader(body))
	req.Header.Set("X-SMTP-Host", "smtp.example.com")
	req.Header.Set("X-SMTP-Port", "587")
	req.Header.Set("X-SMTP-Username", "user")
	req.Header.Set("X-SMTP-Password", "pass")
	return req
}

const validBody = `{"from":"sender@example.com","to":["rcpt@example.com"],"subject":"Hi","text":"body"}`

func TestSendHandler_MissingSMTPHeaders(t *testing.T) {
	h, _ := newTestHandler(t, func(ctx context.Context, p smtpclient.SendParams, to smtpclient.Timeouts) *smtpclient.Error {
		t.Fatal("send should not be called")
		return nil
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/send", strings.NewReader(validBody))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	var body ErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if body.Error.Code != "VALIDATION_ERROR" {
		t.Errorf("error.code = %q, want VALIDATION_ERROR", body.Error.Code)
	}
}

func TestSendHandler_InvalidJSON(t *testing.T) {
	h, _ := newTestHandler(t, func(ctx context.Context, p smtpclient.SendParams, to smtpclient.Timeouts) *smtpclient.Error {
		t.Fatal("send should not be called")
		return nil
	})
	req := validSendHTTPRequest("{not json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestSendHandler_ValidationError(t *testing.T) {
	h, _ := newTestHandler(t, func(ctx context.Context, p smtpclient.SendParams, to smtpclient.Timeouts) *smtpclient.Error {
		t.Fatal("send should not be called")
		return nil
	})
	req := validSendHTTPRequest(`{"from":"sender@example.com","to":[],"subject":"Hi","text":"body"}`)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestSendHandler_Success(t *testing.T) {
	var calls int32
	h, _ := newTestHandler(t, func(ctx context.Context, p smtpclient.SendParams, to smtpclient.Timeouts) *smtpclient.Error {
		atomic.AddInt32(&calls, 1)
		if p.EnvelopeFrom != "sender@example.com" {
			t.Errorf("EnvelopeFrom = %q", p.EnvelopeFrom)
		}
		return nil
	})
	req := validSendHTTPRequest(validBody)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", rec.Code, rec.Body.String())
	}
	var resp SendResponseBody
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.Status != "sent" {
		t.Errorf("status = %q, want sent", resp.Status)
	}
	if resp.MessageID == "" {
		t.Errorf("messageId is empty")
	}
	if resp.AcceptedRecipients != 1 {
		t.Errorf("acceptedRecipients = %d, want 1", resp.AcceptedRecipients)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Errorf("send called %d times, want 1", got)
	}
}

func TestSendHandler_UpstreamAuthFailureMapsTo502(t *testing.T) {
	h, _ := newTestHandler(t, func(ctx context.Context, p smtpclient.SendParams, to smtpclient.Timeouts) *smtpclient.Error {
		return &smtpclient.Error{Kind: smtpclient.KindAuthFailed, Err: errStr("bad creds")}
	})
	req := validSendHTTPRequest(validBody)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	var body ErrorBody
	json.Unmarshal(rec.Body.Bytes(), &body)
	if body.Error.Code != "UPSTREAM_AUTH_FAILED" {
		t.Errorf("error.code = %q, want UPSTREAM_AUTH_FAILED", body.Error.Code)
	}
}

func TestSendHandler_IdempotentReplay(t *testing.T) {
	var calls int32
	h, _ := newTestHandler(t, func(ctx context.Context, p smtpclient.SendParams, to smtpclient.Timeouts) *smtpclient.Error {
		atomic.AddInt32(&calls, 1)
		return nil
	})

	req1 := validSendHTTPRequest(validBody)
	req1.Header.Set("Idempotency-Key", "same-key")
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("first call status = %d, want 200", rec1.Code)
	}
	if rec1.Header().Get("Idempotent-Replay") != "" {
		t.Errorf("first call should not be marked as replay")
	}

	req2 := validSendHTTPRequest(validBody)
	req2.Header.Set("Idempotency-Key", "same-key")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("second call status = %d, want 200", rec2.Code)
	}
	if rec2.Header().Get("Idempotent-Replay") != "true" {
		t.Errorf("second call Idempotent-Replay = %q, want true", rec2.Header().Get("Idempotent-Replay"))
	}
	if rec1.Body.String() != rec2.Body.String() {
		t.Errorf("replayed body differs: %q vs %q", rec1.Body.String(), rec2.Body.String())
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Errorf("send called %d times, want 1 (second call must not re-send)", got)
	}
}

func TestSendHandler_TransientUpstreamFailureIsRetriedNotReplayed(t *testing.T) {
	var calls int32
	h, _ := newTestHandler(t, func(ctx context.Context, p smtpclient.SendParams, to smtpclient.Timeouts) *smtpclient.Error {
		atomic.AddInt32(&calls, 1)
		return &smtpclient.Error{Kind: smtpclient.KindConnectFailed, Err: errStr("connection refused")}
	})

	req1 := validSendHTTPRequest(validBody)
	req1.Header.Set("Idempotency-Key", "retry-key")
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusBadGateway {
		t.Fatalf("first call status = %d, want 502", rec1.Code)
	}

	req2 := validSendHTTPRequest(validBody)
	req2.Header.Set("Idempotency-Key", "retry-key")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusBadGateway {
		t.Fatalf("second call status = %d, want 502", rec2.Code)
	}
	if rec2.Header().Get("Idempotent-Replay") == "true" {
		t.Errorf("502 should not be replayed — it must retry the send")
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Errorf("send called %d times, want 2 (transient failure must allow retry)", got)
	}
}

type errStr string

func (e errStr) Error() string { return string(e) }
