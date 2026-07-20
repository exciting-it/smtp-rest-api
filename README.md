# smtp-rest-api

A lightweight, stateless SMTP-relay REST API. Clients (e.g. a Cloudflare
Worker) supply SMTP credentials per request via HTTP headers — the
container itself never stores any mail-provider secrets.

- **Auth model**: every `POST /v1/send` call carries the target SMTP
  host/port/security/username/password on `X-SMTP-*` headers. There is no
  server-side SMTP config at all.
- **Idempotent**: an `Idempotency-Key` header de-duplicates retried
  requests in-memory (does not survive a restart — see below).
- **Runtime**: Go, static binary, ~16MB distroless image, non-root,
  read-only root filesystem.

## Why this exists

Cloudflare Workers can't open raw TCP/SMTP connections, and Cloudflare's
own Email Sending add-on costs money. This service runs on your own VPS and
gives a Worker a plain `fetch()` call instead.

## API

### `POST /v1/send`

Headers:

| Header | Required | Notes |
|---|---|---|
| `X-SMTP-Host` | yes | SMTP server hostname/IP |
| `X-SMTP-Port` | yes | 1–65535 |
| `X-SMTP-Security` | no | `starttls` (default) or `tls` (implicit TLS, e.g. port 465) |
| `X-SMTP-Username` | yes | no anonymous relay is supported |
| `X-SMTP-Password` | yes | |
| `X-Api-Key` | only if server has `API_KEY` set | defense-in-depth gate, independent of SMTP auth |
| `Idempotency-Key` | recommended | opaque client-generated token; omit to always send fresh |

Body:

```json
{
  "from": "Sender Name <sender@example.com>",
  "to": ["a@example.com"],
  "cc": ["c@example.com"],
  "bcc": ["d@example.com"],
  "replyTo": "reply@example.com",
  "subject": "Hello",
  "text": "plain text body",
  "html": "<p>html body</p>",
  "attachments": [
    { "filename": "invoice.pdf", "contentType": "application/pdf", "contentBase64": "..." }
  ]
}
```

At least one of `text`/`html` is required. `bcc` recipients receive the
mail but are never written into any header. Limits (`MAX_RECIPIENTS`,
`MAX_ATTACHMENTS`, `MAX_REQUEST_BODY_BYTES`) are server-configured — see
`.env.example`.

Success (`200`):

```json
{ "status": "sent", "messageId": "<uuid@smtp-rest-api.local>", "acceptedRecipients": 2 }
```

A replayed idempotent request adds response header `Idempotent-Replay: true`.

Errors (`error.code`):

| Status | Code | Meaning |
|---|---|---|
| 400 | `VALIDATION_ERROR` | bad/missing headers, bad JSON, invalid addresses, CRLF injection attempt, etc. |
| 401 | `UNAUTHORIZED` | missing/wrong `X-Api-Key` (only when `API_KEY` is configured) |
| 413 | `PAYLOAD_TOO_LARGE` | body exceeds `MAX_REQUEST_BODY_BYTES` |
| 429 | `RATE_LIMITED` | server rate limit hit (`Retry-After` header set) |
| 502 | `UPSTREAM_AUTH_FAILED` / `UPSTREAM_REJECTED` / `UPSTREAM_TLS_FAILED` / `UPSTREAM_CONNECT_FAILED` | the SMTP server rejected auth/mail, or couldn't be reached/verified |
| 504 | `UPSTREAM_TIMEOUT` | an SMTP phase exceeded its configured timeout |
| 500 | `INTERNAL_ERROR` | unexpected server error |

Only `200`/`400`/`413` are idempotency-cached; `502`/`504` are treated as
transient and always retried on the next call with the same key.

### `GET /healthz`

Unauthenticated liveness check, `{"status":"ok"}`.

## Calling it from a Cloudflare Worker

```js
const resp = await fetch("https://smtp-api.yourdomain.com/v1/send", {
  method: "POST",
  headers: {
    "Content-Type": "application/json",
    "X-SMTP-Host": env.SMTP_HOST,
    "X-SMTP-Port": env.SMTP_PORT,
    "X-SMTP-Username": env.SMTP_USERNAME,
    "X-SMTP-Password": env.SMTP_PASSWORD,
    "Idempotency-Key": crypto.randomUUID(),
  },
  body: JSON.stringify({
    from: "you@example.com",
    to: ["someone@example.com"],
    subject: "Hello",
    text: "Hi!",
  }),
});
```

Store `SMTP_HOST`/`SMTP_USERNAME`/`SMTP_PASSWORD` as Worker secrets.

## Local development

```sh
cp .env.example .env   # SMTP_API_DOMAIN isn't needed locally
go test ./...
docker compose up -d --build app   # override auto-merges: builds from source, skips Caddy
docker run -d --name mailhog -p 1025:1025 -p 8025:8025 mailhog/mailhog

curl -i -X POST http://localhost:8080/v1/send \
  -H "Content-Type: application/json" \
  -H "X-SMTP-Host: host.docker.internal" -H "X-SMTP-Port: 1025" \
  -H "X-SMTP-Username: test" -H "X-SMTP-Password: test" \
  -H "Idempotency-Key: test-1" \
  -d '{"from":"a@example.com","to":["b@example.com"],"subject":"Hi","text":"hello"}'
```

Check delivery at `http://localhost:8025`. Repeating the exact same curl
returns `Idempotent-Replay: true` and Mailhog still shows only one message.

## Production deployment (VPS + Portainer, behind Cloudflare)

This assumes the domain is Cloudflare-proxied (orange cloud).

1. **Cloudflare**: SSL/TLS → Origin Server → create an Origin Certificate
   for your API's hostname. Save the cert/key as `./certs/origin.pem` and
   `./certs/origin-key.pem` on the VPS (never commit these — `.gitignore`
   already excludes `certs/*.pem`/`*.key`). Set SSL/TLS mode to **Full
   (strict)**.
2. **`.env`**: copy `.env.example`, set `SMTP_API_DOMAIN` to your real
   hostname, optionally set `API_KEY`.
3. **Portainer**: create a stack pointed at this repo's `docker-compose.yml`
   (the override file is dev-only and shouldn't be used here), then add a
   stack webhook — Portainer generates the URL.
4. **Cloudflare Access**: create a Service Token for the Access application
   protecting Portainer (Zero Trust → Access → Service Auth).
5. **GitHub repo secrets** (Settings → Secrets and variables → Actions):
   - `CF_ACCESS_CLIENT_ID` / `CF_ACCESS_CLIENT_SECRET` — from step 4
   - `PORTAINER_WEBHOOK_URL` — from step 3
6. **GHCR**: the image is pushed as a **private** package by default. In
   Portainer, add `ghcr.io` under Registries with a GitHub PAT (`read:packages`
   scope) so Portainer can pull it. (Flip the package to public instead if
   you'd rather skip this step — nothing secret is ever baked into the image.)

Push to `main` and `.github/workflows/deploy.yml` runs tests, builds and
pushes the image to GHCR, scans it with Trivy, then calls the Portainer
webhook through Cloudflare Access to redeploy.

## Security notes

- SMTP credentials exist only in memory for the duration of one request —
  never logged, never written to disk.
- The upstream SMTP server's TLS certificate is always verified
  (`InsecureSkipVerify` is never used).
- No allowlist of SMTP hosts: the entire design is that the caller
  specifies which SMTP server to relay through. This isn't a general
  HTTP-fetch SSRF primitive — the target must complete a real SMTP
  handshake and authenticate.
- Idempotency is in-memory only; a container restart clears the dedup
  window (acceptable since it's meant to cover short-lived Worker retries).

Found a vulnerability? See [SECURITY.md](SECURITY.md) — please don't open
a public issue for it.

## License

[MIT](LICENSE)
