# --- builder ---------------------------------------------------------------
FROM golang:1.26-alpine AS builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" \
    -o /out/smtp-rest-api ./cmd/smtp-rest-api

# --- final -------------------------------------------------------------
# distroless/static (not scratch) because this service dials arbitrary
# client-supplied SMTP hosts over TLS and must verify their certificates
# (never InsecureSkipVerify) — this image ships an up-to-date CA trust
# store, a non-root "nonroot" user, and no shell/package manager.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/smtp-rest-api /smtp-rest-api
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/smtp-rest-api"]
