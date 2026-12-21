package httpserver

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"payment-gateway/internal/domain"
	"payment-gateway/internal/service"
)

const (
	maxJSONBodyBytes    = 1 << 20 // 1 MiB
	maxWebhookBodyBytes = 2 << 20 // 2 MiB
)

// Server exposes the unified REST API over Go 1.22's standard net/http ServeMux.
type Server struct {
	svc       *service.PaymentService
	apiKeys   []string
	providers []string
	logger    *slog.Logger
	mux       *http.ServeMux
}

// New constructs the HTTP Server and registers all routes.
func New(svc *service.PaymentService, apiKeys []string, providers []string, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{
		svc:       svc,
		apiKeys:   apiKeys,
		providers: providers,
		logger:    logger,
		mux:       http.NewServeMux(),
	}

	s.mux.HandleFunc("GET /health", s.handleHealth)
	s.mux.Handle("POST /api/v1/payments", s.requireAPIKey(http.HandlerFunc(s.handleCreatePayment)))
	s.mux.Handle("GET /api/v1/payments/{id}", s.requireAPIKey(http.HandlerFunc(s.handleGetPayment)))
	s.mux.Handle("POST /api/v1/payments/{id}/refund", s.requireAPIKey(http.HandlerFunc(s.handleRefundPayment)))
	// Webhook route does NOT use X-API-Key — it authenticates via PSP cryptographic signature
	// over the exact raw request body bytes.
	s.mux.HandleFunc("POST /api/v1/webhooks/{provider}", s.handleWebhook)
	// VNPay IPN sometimes uses GET with signed query parameters; handle it cleanly too.
	s.mux.HandleFunc("GET /api/v1/webhooks/{provider}", s.handleWebhook)

	return s
}

// MountMCP attaches the Streamable HTTP MCP server at /mcp.
func (s *Server) MountMCP(handler http.Handler) {
	if handler != nil {
		s.mux.Handle("/mcp", handler)
	}
}

// MountConsole attaches the embedded Admin Console UI & API at /console (and redirects / -> /console).
func (s *Server) MountConsole(handler http.Handler) {
	if handler != nil {
		s.mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/console", http.StatusFound)
		})
		s.mux.Handle("/console", handler)
		s.mux.Handle("/console/", handler)
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) requireAPIKey(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		provided := strings.TrimSpace(r.Header.Get("X-API-Key"))
		if provided == "" || !s.validAPIKey(provided) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid X-API-Key")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) validAPIKey(provided string) bool {
	providedBytes := []byte(provided)
	for _, key := range s.apiKeys {
		if subtle.ConstantTimeCompare(providedBytes, []byte(key)) == 1 {
			return true
		}
	}
	return false
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.HealthCheck(r.Context()); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"status": "unhealthy",
			"error":  err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "ok",
		"providers": s.svc.ActiveProviders(),
	})
}

func (s *Server) handleCreatePayment(w http.ResponseWriter, r *http.Request) {
	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if idempotencyKey == "" {
		writeError(w, http.StatusBadRequest, "missing_idempotency_key", "Idempotency-Key header is required")
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSONBodyBytes))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "failed to read request body")
		return
	}

	var req domain.CreatePaymentRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "malformed JSON payload")
		return
	}
	if req.ClientIP == "" {
		req.ClientIP = clientIPFromRequest(r)
	}

	payment, replayed, err := s.svc.CreatePayment(r.Context(), idempotencyKey, req)
	if err != nil {
		s.mapDomainError(w, err)
		return
	}

	if replayed {
		w.Header().Set("Idempotent-Replayed", "true")
		writeJSON(w, http.StatusOK, payment)
		return
	}
	writeJSON(w, http.StatusCreated, payment)
}

func (s *Server) handleGetPayment(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	syncParam := strings.EqualFold(r.URL.Query().Get("sync"), "true")

	payment, err := s.svc.GetPayment(r.Context(), id, syncParam)
	if err != nil {
		s.mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, payment)
}

func (s *Server) handleRefundPayment(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSONBodyBytes))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "failed to read request body")
		return
	}

	var req struct {
		Amount int64  `json:"amount"`
		Reason string `json:"reason"`
	}
	if len(strings.TrimSpace(string(body))) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", "malformed JSON payload")
			return
		}
	}

	payment, err := s.svc.RefundPayment(r.Context(), id, req.Amount, req.Reason)
	if err != nil {
		s.mapDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, payment)
}

// handleWebhook preserves the exact raw request body bytes for cryptographic verification.
func (s *Server) handleWebhook(w http.ResponseWriter, r *http.Request) {
	providerName := r.PathValue("provider")

	rawBody, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBodyBytes))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "failed to read raw webhook body")
		return
	}
	// Support providers like VNPay that send signed IPN parameters in the raw query string.
	if len(rawBody) == 0 && r.URL.RawQuery != "" {
		rawBody = []byte(r.URL.RawQuery)
	}

	payment, err := s.svc.ProcessWebhook(r.Context(), providerName, r.Header, rawBody)
	if err != nil {
		s.mapDomainError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"received":   true,
		"payment_id": payment.ID,
		"status":     payment.Status,
	})
}

func (s *Server) mapDomainError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
	case errors.Is(err, domain.ErrUnauthorized):
		writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
	case errors.Is(err, domain.ErrInvalidSignature):
		writeError(w, http.StatusUnauthorized, "invalid_signature", err.Error())
	case errors.Is(err, domain.ErrPaymentNotFound):
		writeError(w, http.StatusNotFound, "payment_not_found", err.Error())
	case errors.Is(err, domain.ErrProviderNotFound):
		writeError(w, http.StatusBadRequest, "provider_not_found", err.Error())
	case errors.Is(err, domain.ErrIdempotencyConflict):
		writeError(w, http.StatusConflict, "idempotency_conflict", err.Error())
	case errors.Is(err, domain.ErrInvalidTransition):
		writeError(w, http.StatusConflict, "invalid_transition", err.Error())
	case errors.Is(err, domain.ErrRefundNotSupported):
		writeError(w, http.StatusNotImplemented, "refund_not_supported", err.Error())
	case errors.Is(err, domain.ErrProviderFailure):
		writeError(w, http.StatusBadGateway, "provider_error", err.Error())
	default:
		s.logger.Error("unhandled server error", "err", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{
			"code":    code,
			"message": message,
		},
	})
}

func clientIPFromRequest(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		if ip := strings.TrimSpace(parts[0]); ip != "" {
			return ip
		}
	}
	host := r.RemoteAddr
	if idx := strings.LastIndex(host, ":"); idx != -1 {
		return host[:idx]
	}
	return host
}
