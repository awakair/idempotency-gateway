FROM golang:1.25 AS builder

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN go build -o /migrator ./cmd/migrator


FROM debian:bookworm-slim

COPY --from=builder /migrator /migrator
COPY --from=builder /app/internal/infrastructure/repository/postgres/migrations \
     /migrations

ENTRYPOINT ["/migrator"]
