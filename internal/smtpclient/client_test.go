package smtpclient

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"log/slog"
	"math/big"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

func testTimeouts() Timeouts {
	return Timeouts{Dial: 2 * time.Second, Handshake: 2 * time.Second, Send: 2 * time.Second}
}

// generateSelfSignedCert produces a short-lived self-signed cert valid for
// 127.0.0.1, used to stand up a fake SMTP server that speaks real TLS.
func generateSelfSignedCert(t *testing.T) (tls.Certificate, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generating key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("creating certificate: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyBytes, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("marshaling key: %v", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyBytes})
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("X509KeyPair: %v", err)
	}
	return cert, certPEM
}

// trustTestCert overrides newTLSConfig so the client trusts the given test
// CA, restoring the original (production) config builder on cleanup.
func trustTestCert(t *testing.T, certPEM []byte) {
	t.Helper()
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(certPEM) {
		t.Fatal("failed to add test cert to pool")
	}
	original := newTLSConfig
	newTLSConfig = func(serverName string) *tls.Config {
		return &tls.Config{ServerName: serverName, RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	t.Cleanup(func() { newTLSConfig = original })
}

type fakeServerConfig struct {
	implicitTLS   bool
	offerStartTLS bool
	authFail      bool
	rcptReject    bool
	expectUser    string
	expectPass    string
}

func startFakeSMTP(t *testing.T, cert tls.Certificate, cfg fakeServerConfig) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		if cfg.implicitTLS {
			conn = tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}})
		}
		serveFakeSMTP(conn, cert, cfg)
	}()

	return ln.Addr().String()
}

func serveFakeSMTP(conn net.Conn, cert tls.Certificate, cfg fakeServerConfig) {
	r := bufio.NewReader(conn)
	writeLine := func(s string) { conn.Write([]byte(s + "\r\n")) }
	writeLine("220 fake.smtp ESMTP ready")

	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		upper := strings.ToUpper(line)

		switch {
		case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
			writeLine("250-fake.smtp greets you")
			if !cfg.implicitTLS && cfg.offerStartTLS {
				writeLine("250-STARTTLS")
			}
			writeLine("250 AUTH PLAIN")
		case strings.HasPrefix(upper, "STARTTLS"):
			writeLine("220 Ready to start TLS")
			tlsConn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}})
			if err := tlsConn.Handshake(); err != nil {
				return
			}
			conn = tlsConn
			r = bufio.NewReader(conn)
		case strings.HasPrefix(upper, "AUTH PLAIN"):
			parts := strings.SplitN(line, " ", 3)
			b64 := ""
			if len(parts) == 3 {
				b64 = parts[2]
			}
			decoded, _ := base64.StdEncoding.DecodeString(b64)
			fields := bytes.Split(decoded, []byte{0})
			user, pass := "", ""
			if len(fields) == 3 {
				user, pass = string(fields[1]), string(fields[2])
			}
			if cfg.authFail || user != cfg.expectUser || pass != cfg.expectPass {
				writeLine("535 Authentication failed")
			} else {
				writeLine("235 Authentication successful")
			}
		case strings.HasPrefix(upper, "MAIL FROM"):
			writeLine("250 OK")
		case strings.HasPrefix(upper, "RCPT TO"):
			if cfg.rcptReject {
				writeLine("550 No such user")
			} else {
				writeLine("250 OK")
			}
		case strings.HasPrefix(upper, "DATA"):
			writeLine("354 End data with <CR><LF>.<CR><LF>")
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if strings.TrimRight(l, "\r\n") == "." {
					break
				}
			}
			writeLine("250 OK queued")
		case strings.HasPrefix(upper, "QUIT"):
			writeLine("221 Bye")
			return
		default:
			writeLine("500 unrecognized command")
		}
	}
}

func portOf(t *testing.T, addr string) int {
	t.Helper()
	_, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("parsing port: %v", err)
	}
	return port
}

func TestSend_STARTTLS_Success(t *testing.T) {
	cert, certPEM := generateSelfSignedCert(t)
	trustTestCert(t, certPEM)
	addr := startFakeSMTP(t, cert, fakeServerConfig{offerStartTLS: true, expectUser: "user", expectPass: "pass"})

	creds := Credentials{Host: "127.0.0.1", Port: portOf(t, addr), Security: SecurityStartTLS, Username: "user", Password: "pass"}
	err := Send(context.Background(), SendParams{
		Creds:        creds,
		EnvelopeFrom: "sender@example.com",
		EnvelopeTo:   []string{"rcpt@example.com"},
		Message:      []byte("Subject: hi\r\n\r\nbody\r\n"),
	}, testTimeouts())
	if err != nil {
		t.Fatalf("Send() error = %v (kind %v)", err, err.Kind)
	}
}

func TestSend_ImplicitTLS_Success(t *testing.T) {
	cert, certPEM := generateSelfSignedCert(t)
	trustTestCert(t, certPEM)
	addr := startFakeSMTP(t, cert, fakeServerConfig{implicitTLS: true, expectUser: "user", expectPass: "pass"})

	creds := Credentials{Host: "127.0.0.1", Port: portOf(t, addr), Security: SecurityTLS, Username: "user", Password: "pass"}
	err := Send(context.Background(), SendParams{
		Creds:        creds,
		EnvelopeFrom: "sender@example.com",
		EnvelopeTo:   []string{"rcpt@example.com"},
		Message:      []byte("Subject: hi\r\n\r\nbody\r\n"),
	}, testTimeouts())
	if err != nil {
		t.Fatalf("Send() error = %v (kind %v)", err, err.Kind)
	}
}

func TestSend_AuthFailure(t *testing.T) {
	cert, certPEM := generateSelfSignedCert(t)
	trustTestCert(t, certPEM)
	addr := startFakeSMTP(t, cert, fakeServerConfig{offerStartTLS: true, authFail: true, expectUser: "user", expectPass: "pass"})

	creds := Credentials{Host: "127.0.0.1", Port: portOf(t, addr), Security: SecurityStartTLS, Username: "user", Password: "wrong"}
	err := Send(context.Background(), SendParams{
		Creds:        creds,
		EnvelopeFrom: "sender@example.com",
		EnvelopeTo:   []string{"rcpt@example.com"},
		Message:      []byte("Subject: hi\r\n\r\nbody\r\n"),
	}, testTimeouts())
	if err == nil {
		t.Fatal("Send() error = nil, want auth failure")
	}
	if err.Kind != KindAuthFailed {
		t.Errorf("Kind = %v, want KindAuthFailed", err.Kind)
	}
}

func TestSend_RcptRejected(t *testing.T) {
	cert, certPEM := generateSelfSignedCert(t)
	trustTestCert(t, certPEM)
	addr := startFakeSMTP(t, cert, fakeServerConfig{offerStartTLS: true, rcptReject: true, expectUser: "user", expectPass: "pass"})

	creds := Credentials{Host: "127.0.0.1", Port: portOf(t, addr), Security: SecurityStartTLS, Username: "user", Password: "pass"}
	err := Send(context.Background(), SendParams{
		Creds:        creds,
		EnvelopeFrom: "sender@example.com",
		EnvelopeTo:   []string{"rcpt@example.com"},
		Message:      []byte("Subject: hi\r\n\r\nbody\r\n"),
	}, testTimeouts())
	if err == nil {
		t.Fatal("Send() error = nil, want rejection")
	}
	if err.Kind != KindRejected {
		t.Errorf("Kind = %v, want KindRejected", err.Kind)
	}
}

func TestSend_ConnectFailed(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close() // guarantees nothing is listening on this port

	creds := Credentials{Host: "127.0.0.1", Port: port, Security: SecurityStartTLS, Username: "user", Password: "pass"}
	sendErr := Send(context.Background(), SendParams{
		Creds:        creds,
		EnvelopeFrom: "sender@example.com",
		EnvelopeTo:   []string{"rcpt@example.com"},
		Message:      []byte("Subject: hi\r\n\r\nbody\r\n"),
	}, testTimeouts())
	if sendErr == nil {
		t.Fatal("Send() error = nil, want connect failure")
	}
	if sendErr.Kind != KindConnectFailed {
		t.Errorf("Kind = %v, want KindConnectFailed", sendErr.Kind)
	}
}

func TestSend_UntrustedCertificateIsRejected(t *testing.T) {
	cert, _ := generateSelfSignedCert(t) // deliberately NOT trusting the cert
	addr := startFakeSMTP(t, cert, fakeServerConfig{offerStartTLS: true, expectUser: "user", expectPass: "pass"})

	creds := Credentials{Host: "127.0.0.1", Port: portOf(t, addr), Security: SecurityStartTLS, Username: "user", Password: "pass"}
	err := Send(context.Background(), SendParams{
		Creds:        creds,
		EnvelopeFrom: "sender@example.com",
		EnvelopeTo:   []string{"rcpt@example.com"},
		Message:      []byte("Subject: hi\r\n\r\nbody\r\n"),
	}, testTimeouts())
	if err == nil {
		t.Fatal("Send() with untrusted self-signed cert: error = nil, want TLS failure")
	}
	if err.Kind != KindTLSFailed {
		t.Errorf("Kind = %v, want KindTLSFailed (proves certificate verification is enforced)", err.Kind)
	}
}

func TestSend_LogsTransportPhasesWithoutLeakingCredentials(t *testing.T) {
	cert, certPEM := generateSelfSignedCert(t)
	trustTestCert(t, certPEM)
	addr := startFakeSMTP(t, cert, fakeServerConfig{offerStartTLS: true, expectUser: "s3cret-user", expectPass: "s3cret-pass"})

	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))

	creds := Credentials{Host: "127.0.0.1", Port: portOf(t, addr), Security: SecurityStartTLS, Username: "s3cret-user", Password: "s3cret-pass"}
	sendErr := Send(context.Background(), SendParams{
		Creds:        creds,
		EnvelopeFrom: "sender@example.com",
		EnvelopeTo:   []string{"rcpt-a@example.com", "rcpt-b@example.com"},
		Message:      []byte("Subject: hi\r\n\r\nsecret body contents\r\n"),
		RequestID:    "test-request-id",
		Logger:       logger,
	}, testTimeouts())
	if sendErr != nil {
		t.Fatalf("Send() error = %v (kind %v)", sendErr, sendErr.Kind)
	}

	out := buf.String()

	for _, phase := range []string{
		"smtp: dialing", "smtp: connected", "smtp: starttls established",
		"smtp: authenticated", "smtp: message accepted",
	} {
		if !strings.Contains(out, phase) {
			t.Errorf("log output missing phase %q\n--- full log ---\n%s", phase, out)
		}
	}
	if !strings.Contains(out, "test-request-id") {
		t.Errorf("log output missing request_id correlation\n--- full log ---\n%s", out)
	}

	for _, secret := range []string{"s3cret-user", "s3cret-pass", "rcpt-a@example.com", "rcpt-b@example.com", "secret body contents"} {
		if strings.Contains(out, secret) {
			t.Errorf("log output leaked sensitive value %q\n--- full log ---\n%s", secret, out)
		}
	}
}

func TestSend_LogsAuthFailureWithoutLeakingCredentials(t *testing.T) {
	cert, certPEM := generateSelfSignedCert(t)
	trustTestCert(t, certPEM)
	addr := startFakeSMTP(t, cert, fakeServerConfig{offerStartTLS: true, authFail: true, expectUser: "user", expectPass: "pass"})

	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))

	creds := Credentials{Host: "127.0.0.1", Port: portOf(t, addr), Security: SecurityStartTLS, Username: "s3cret-user", Password: "s3cret-pass"}
	sendErr := Send(context.Background(), SendParams{
		Creds:        creds,
		EnvelopeFrom: "sender@example.com",
		EnvelopeTo:   []string{"rcpt@example.com"},
		Message:      []byte("Subject: hi\r\n\r\nbody\r\n"),
		Logger:       logger,
	}, testTimeouts())
	if sendErr == nil {
		t.Fatal("Send() error = nil, want auth failure")
	}

	out := buf.String()
	if !strings.Contains(out, "smtp: authentication failed") {
		t.Errorf("log output missing auth failure phase\n--- full log ---\n%s", out)
	}
	if strings.Contains(out, "s3cret-user") || strings.Contains(out, "s3cret-pass") {
		t.Errorf("log output leaked credentials\n--- full log ---\n%s", out)
	}
}
