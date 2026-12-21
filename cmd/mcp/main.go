package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"payment-gateway/internal/adapter/mcp"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	srv := mcp.NewServer(mcp.Config{
		BaseURL:              os.Getenv("PAYMENT_GATEWAY_URL"),
		APIKey:               os.Getenv("PAYMENT_API_KEY"),
		WebhookSigningSecret: os.Getenv("WEBHOOK_SIGNING_SECRET"),
		GuidePath:            os.Getenv("PAYMENT_GUIDE_PATH"),
	}, nil)

	// MCP stdio servers MUST write logs to stderr only; stdout is reserved strictly for JSON-RPC frames.
	log.SetOutput(os.Stderr)
	if err := srv.ServeStdio(ctx, os.Stdin, os.Stdout); err != nil && err != context.Canceled {
		log.Fatalf("mcp stdio server error: %v", err)
	}
}
