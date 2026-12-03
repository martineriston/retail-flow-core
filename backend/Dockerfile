# --- Stage 1: Builder ---
FROM golang:1.27-alpine AS builder

WORKDIR /src

# Download dependencies dulu supaya layer ter-cache kalau go.mod tidak berubah
COPY backend/go.mod backend/go.sum ./
RUN go mod download

# Copy source code backend dan compile binary statis (pure-Go)
COPY backend/ ./
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/server ./cmd/server

# --- Stage 2: Runtime ---
FROM alpine:3.20

# Tambah user non-root demi keamanan
RUN addgroup -S appgroup && adduser -S appuser -G appgroup

WORKDIR /app

# Copy binary hasil compile & file schema.sql sesuai jalur LocateSchema()
COPY --from=builder /out/server /app/server
COPY Development/specs/schema.sql /app/specs/schema.sql

# Siapkan folder data untuk SQLite (termasuk file .db-wal & .db-shm) dan beri hak akses ke appuser
RUN mkdir -p /app/data && chown -R appuser:appgroup /app

USER appuser

ENV HTTP_ADDR=":8080"
ENV DB_PATH="/app/data/retail.db"

EXPOSE 8080

CMD ["/app/server"]