FROM golang:1.24.0 AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/pasture-ops ./cmd/server

FROM alpine:3.22

RUN addgroup -S pasture && adduser -S -G pasture pasture \
    && mkdir -p /data \
    && chown pasture:pasture /data

WORKDIR /app

COPY --from=builder /out/pasture-ops /usr/local/bin/pasture-ops

ENV PASTURE_HTTP_ADDR=:8080 \
    PASTURE_DB_PATH=/data/pasture.db \
    PASTURE_SESSION_TTL=12h \
    PASTURE_WORKER_POLL=1s \
    PASTURE_WORKER_LEASE=30s \
    PASTURE_WORKER_MAX_ATTEMPTS=5

USER pasture
EXPOSE 8080
VOLUME ["/data"]

HEALTHCHECK --interval=5s --timeout=2s --start-period=5s --retries=5 \
    CMD wget -q -O - http://127.0.0.1:8080/readyz >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/pasture-ops"]
