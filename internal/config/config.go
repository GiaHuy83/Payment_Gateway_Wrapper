package config

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var validSchemaRe = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// Config holds all 12-factor environment configuration for the service.
// Zero hardcoded domains or credentials.
type Config struct {
	Port            string
	AppURL          string
	CallbackBaseURL string
	LogLevel        string
	LogFormat       string

	APIKeys              []string
	WebhookSigningSecret string
	WebhookMaxRetries    int
	WebhookBaseDelay     time.Duration

	DatabaseURL   string
	DBSchema      string
	DBMaxOpen     int
	DBMaxIdle     int
	DBAutoMigrate bool

	PayOS  PayOSConfig
	VNPay  VNPayConfig
	Stripe StripeConfig
}

type PayOSConfig struct {
	Enabled     bool
	BaseURL     string
	ClientID    string
	APIKey      string
	ChecksumKey string
}

type VNPayConfig struct {
	Enabled    bool
	PaymentURL string
	APIURL     string
	TmnCode    string
	HashSecret string
}

type StripeConfig struct {
	Enabled       bool
	APIBaseURL    string
	SecretKey     string
	WebhookSecret string
}

// Load reads configuration strictly from environment variables.
func Load() (*Config, error) {
	cfg := &Config{
		Port:                 getEnv("PORT", "8080"),
		AppURL:               strings.TrimRight(getEnv("APP_URL", "http://localhost:8080"), "/"),
		CallbackBaseURL:      strings.TrimRight(getEnv("CALLBACK_BASE_URL", getEnv("APP_URL", "http://localhost:8080")), "/"),
		LogLevel:             getEnv("LOG_LEVEL", "info"),
		LogFormat:            getEnv("LOG_FORMAT", "json"),
		APIKeys:              splitCSV(os.Getenv("API_KEYS")),
		WebhookSigningSecret: os.Getenv("WEBHOOK_SIGNING_SECRET"),
		WebhookMaxRetries:    getEnvInt("WEBHOOK_MAX_RETRIES", 5),
		WebhookBaseDelay:     time.Duration(getEnvInt("WEBHOOK_BASE_DELAY_MS", 500)) * time.Millisecond,

		DatabaseURL:   os.Getenv("DATABASE_URL"),
		DBSchema:      getEnv("DB_SCHEMA", "payments"),
		DBMaxOpen:     getEnvInt("DB_MAX_OPEN_CONNS", 15),
		DBMaxIdle:     getEnvInt("DB_MAX_IDLE_CONNS", 5),
		DBAutoMigrate: getEnvBool("DB_AUTO_MIGRATE", true),

		PayOS: PayOSConfig{
			Enabled:     getEnvBool("PAYOS_ENABLED", false),
			BaseURL:     strings.TrimRight(getEnv("PAYOS_BASE_URL", "https://api-merchant.payos.vn"), "/"),
			ClientID:    os.Getenv("PAYOS_CLIENT_ID"),
			APIKey:      os.Getenv("PAYOS_API_KEY"),
			ChecksumKey: os.Getenv("PAYOS_CHECKSUM_KEY"),
		},
		VNPay: VNPayConfig{
			Enabled:    getEnvBool("VNPAY_ENABLED", false),
			PaymentURL: getEnv("VNPAY_PAYMENT_URL", "https://sandbox.vnpayment.vn/paymentv2/vpcpay.html"),
			APIURL:     getEnv("VNPAY_API_URL", "https://sandbox.vnpayment.vn/merchant_webapi/api/transaction"),
			TmnCode:    os.Getenv("VNPAY_TMN_CODE"),
			HashSecret: os.Getenv("VNPAY_HASH_SECRET"),
		},
		Stripe: StripeConfig{
			Enabled:       getEnvBool("STRIPE_ENABLED", false),
			APIBaseURL:    strings.TrimRight(getEnv("STRIPE_API_BASE_URL", "https://api.stripe.com"), "/"),
			SecretKey:     os.Getenv("STRIPE_SECRET_KEY"),
			WebhookSecret: os.Getenv("STRIPE_WEBHOOK_SECRET"),
		},
	}

	if !validSchemaRe.MatchString(cfg.DBSchema) {
		return nil, fmt.Errorf("invalid DB_SCHEMA %q: must match ^[a-z_][a-z0-9_]*$", cfg.DBSchema)
	}
	if len(cfg.APIKeys) == 0 {
		return nil, fmt.Errorf("API_KEYS must be set (comma-separated list of internal caller API keys)")
	}
	if cfg.WebhookSigningSecret == "" {
		return nil, fmt.Errorf("WEBHOOK_SIGNING_SECRET must be set")
	}

	return cfg, nil
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func getEnvBool(key string, fallback bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	if v == "" {
		return fallback
	}
	return v == "true" || v == "1" || v == "yes"
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
