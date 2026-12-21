package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	_ "github.com/lib/pq"

	"payment-gateway/internal/adapter/console"
	"payment-gateway/internal/adapter/forwarder"
	httpserver "payment-gateway/internal/adapter/http"
	"payment-gateway/internal/adapter/mcp"
	"payment-gateway/internal/adapter/provider"
	"payment-gateway/internal/adapter/provider/payos"
	"payment-gateway/internal/adapter/provider/stripe"
	"payment-gateway/internal/adapter/provider/vnpay"
	"payment-gateway/internal/adapter/storage/memory"
	"payment-gateway/internal/adapter/storage/postgres"
	"payment-gateway/internal/config"
	"payment-gateway/internal/domain"
	"payment-gateway/internal/service"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("configuration error", "err", err)
		os.Exit(1)
	}

	logger := newLogger(cfg.LogLevel, cfg.LogFormat)
	slog.SetDefault(logger)

	// 1. Initialize Storage (Shared Supabase PostgreSQL in isolated `payments` schema)
	var repo domain.PaymentRepository
	var db *sql.DB

	if cfg.DatabaseURL != "" {
		db, err = sql.Open("postgres", cfg.DatabaseURL)
		if err != nil {
			logger.Error("failed to open postgres connection", "err", err)
			os.Exit(1)
		}
		db.SetMaxOpenConns(cfg.DBMaxOpen)
		db.SetMaxIdleConns(cfg.DBMaxIdle)
		db.SetConnMaxLifetime(30 * time.Minute)
		defer db.Close()

		pgStore, err := postgres.New(db, cfg.DBSchema)
		if err != nil {
			logger.Error("failed to initialize postgres store", "err", err)
			os.Exit(1)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		if err := pgStore.Ping(ctx); err != nil {
			cancel()
			logger.Error("failed to ping postgres database", "err", err)
			os.Exit(1)
		}
		if cfg.DBAutoMigrate {
			if err := pgStore.Migrate(ctx); err != nil {
				cancel()
				logger.Error("failed to run schema migration", "schema", cfg.DBSchema, "err", err)
				os.Exit(1)
			}
			logger.Info("database schema ready", "schema", cfg.DBSchema)
		}
		cancel()
		repo = pgStore
	} else {
		logger.Warn("DATABASE_URL not set; using ephemeral in-memory storage")
		repo = memory.New()
	}

	// 2. Register Real PSP Adapters in ProviderRegistry (Strategy + Factory Pattern)
	registry := provider.NewRegistry()
	httpClient := &http.Client{Timeout: 10 * time.Second}

	if cfg.PayOS.Enabled {
		_ = registry.Register(payos.New(payos.Config{
			BaseURL:     cfg.PayOS.BaseURL,
			ClientID:    cfg.PayOS.ClientID,
			APIKey:      cfg.PayOS.APIKey,
			ChecksumKey: cfg.PayOS.ChecksumKey,
		}, httpClient))
	}
	if cfg.VNPay.Enabled {
		_ = registry.Register(vnpay.New(vnpay.Config{
			PaymentURL: cfg.VNPay.PaymentURL,
			APIURL:     cfg.VNPay.APIURL,
			TmnCode:    cfg.VNPay.TmnCode,
			HashSecret: cfg.VNPay.HashSecret,
		}))
	}
	if cfg.Stripe.Enabled {
		_ = registry.Register(stripe.New(stripe.Config{
			APIBaseURL:    cfg.Stripe.APIBaseURL,
			SecretKey:     cfg.Stripe.SecretKey,
			WebhookSecret: cfg.Stripe.WebhookSecret,
		}, httpClient))
	}

	// 3. Wire Async Downstream Webhook Forwarder, PaymentService & Streamable HTTP MCP Server
	fwd := forwarder.New(
		cfg.WebhookSigningSecret,
		cfg.WebhookMaxRetries,
		cfg.WebhookBaseDelay,
		httpClient,
		repo,
		logger,
	)

	paymentSvc := service.NewPaymentService(repo, registry, fwd, cfg.CallbackBaseURL, logger)

	// Load any dynamically configured PSP keys saved via the Admin Console (`payments.provider_configs`).
	loadCtx, loadCancel := context.WithTimeout(context.Background(), 10*time.Second)
	if err := paymentSvc.LoadProvidersFromDB(loadCtx); err != nil {
		logger.Warn("failed to load dynamic provider configs from DB", "err", err)
	}
	loadCancel()

	apiServer := httpserver.New(paymentSvc, cfg.APIKeys, registry.List(), logger)

	consoleHandler := console.NewHandler(paymentSvc, cfg.APIKeys, cfg.AppURL, cfg.CallbackBaseURL, cfg.DBSchema)
	apiServer.MountConsole(consoleHandler)

	mcpServer := mcp.NewServer(mcp.Config{
		BaseURL:              cfg.AppURL,
		APIKey:               cfg.APIKeys[0],
		APIKeys:              cfg.APIKeys,
		WebhookSigningSecret: cfg.WebhookSigningSecret,
		GuidePath:            "AI_GUIDE.md",
		MCPGuidePath:         "MCP_GUIDE.md",
		SchemaPath:           "migrations/001_init_payments_schema.sql",
	}, mcp.NewInProcessClient(apiServer))
	apiServer.MountMCP(mcpServer)

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           apiServer,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// 4. Start Server & Handle Graceful Shutdown
	go func() {
		logger.Info("payment gateway wrapper listening",
			"addr", srv.Addr,
			"schema", cfg.DBSchema,
			"providers", registry.List(),
			"mcp_endpoint", cfg.AppURL+"/mcp",
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("HTTP server error", "err", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	logger.Info("shutting down gracefully...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("HTTP shutdown error", "err", err)
	}
	fwd.Wait()
	logger.Info("shutdown complete")
}

func newLogger(level, format string) *slog.Logger {
	var lvl slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: lvl}
	if strings.EqualFold(format, "text") {
		return slog.New(slog.NewTextHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, opts))
}
