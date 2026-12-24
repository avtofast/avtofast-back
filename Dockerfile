# Multi-stage Dockerfile for AvtoFast Backend
# Optimized for high concurrency, minimal footprint (<25MB), and non-root security

# --- Stage 1: Build Binaries ---
FROM golang:1.26-alpine AS builder

WORKDIR /app

# Install build essentials and certs
RUN apk add --no-cache git ca-certificates tzdata

# Cache Go module downloads
COPY go.mod go.sum ./
RUN go mod download

# Copy source tree
COPY . .

# Build statically linked, stripped production binaries
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-w -s" -o /app/bin/api ./cmd/api
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-w -s" -o /app/bin/migrate ./cmd/migrate
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-w -s" -o /app/bin/seed ./cmd/seed
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-w -s" -o /app/bin/scraper ./cmd/scraper
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-w -s" -o /app/bin/token ./cmd/token
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-w -s" -o /app/bin/bot ./cmd/bot
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-w -s" -o /app/bin/admin ./cmd/admin
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-w -s" -o /app/bin/wlcm ./cmd/wlcm

# --- Stage 2: Production Minimal Runtime ---
FROM alpine:3.20

# Create non-root unprivileged service user
RUN addgroup -S appgroup && adduser -S appuser -G appgroup

WORKDIR /app

# Install runtime dependencies (TLS root certs and timezone data)
RUN apk --no-cache add ca-certificates tzdata curl

# Copy compiled binaries from builder
COPY --from=builder /app/bin/api /app/bin/api
COPY --from=builder /app/bin/migrate /app/bin/migrate
COPY --from=builder /app/bin/seed /app/bin/seed
COPY --from=builder /app/bin/scraper /app/bin/scraper
COPY --from=builder /app/bin/token /app/bin/token
COPY --from=builder /app/bin/bot /app/bin/bot
COPY --from=builder /app/bin/admin /app/bin/admin
COPY --from=builder /app/bin/wlcm /app/bin/wlcm

# Copy database migrations and default config
COPY --from=builder /app/migrations /app/migrations
COPY --from=builder /app/config /app/config
COPY --from=builder /app/.env.example /app/.env.example

# Create uploads directories and set ownership to unprivileged user
RUN mkdir -p /app/uploads/questions /app/uploads/videos /app/uploads/audios && \
    chown -R appuser:appgroup /app

USER appuser

EXPOSE 8080

# Health check
HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=3 \
  CMD curl -f http://localhost:8080/healthz || exit 1

CMD ["/app/bin/api"]
