# Stage 1: Build static Go binary (matching Auth App's Go 1.22 + Alpine stack)
FROM golang:1.22-alpine AS builder
WORKDIR /src
COPY go.mod ./
COPY . .
RUN go mod tidy && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/payment-gateway ./cmd/server

# Stage 2: Minimal stateless runtime image with CA certs for HTTPS PSP calls
FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=builder /out/payment-gateway /app/payment-gateway
COPY AI_GUIDE.md /app/AI_GUIDE.md
COPY MCP_GUIDE.md /app/MCP_GUIDE.md
COPY migrations /app/migrations

ENV PORT=8080
EXPOSE 8080
ENTRYPOINT ["/app/payment-gateway"]
