package console

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"payment-gateway/internal/domain"
	"payment-gateway/internal/service"
)

// Handler serves the embedded Payment Admin Console (/console) and its protected
// management API (/console/api/*) for dynamic PSP key management and transaction monitoring.
type Handler struct {
	svc             *service.PaymentService
	apiKeys         []string
	appURL          string
	callbackBaseURL string
	dbSchema        string
	mux             *http.ServeMux
}

// NewHandler creates the Payment Admin Console HTTP handler.
func NewHandler(svc *service.PaymentService, apiKeys []string, appURL, callbackBaseURL, dbSchema string) *Handler {
	h := &Handler{
		svc:             svc,
		apiKeys:         apiKeys,
		appURL:          strings.TrimRight(appURL, "/"),
		callbackBaseURL: strings.TrimRight(callbackBaseURL, "/"),
		dbSchema:        dbSchema,
		mux:             http.NewServeMux(),
	}

	h.mux.HandleFunc("GET /console", h.handleUI)
	h.mux.HandleFunc("GET /console/", h.handleUI)
	h.mux.Handle("GET /console/api/overview", h.requireAuth(http.HandlerFunc(h.handleOverview)))
	h.mux.Handle("GET /console/api/transactions", h.requireAuth(http.HandlerFunc(h.handleListTransactions)))
	h.mux.Handle("GET /console/api/transactions/{id}/deliveries", h.requireAuth(http.HandlerFunc(h.handleListDeliveries)))
	h.mux.Handle("GET /console/api/providers", h.requireAuth(http.HandlerFunc(h.handleListProviders)))
	h.mux.Handle("PUT /console/api/providers/{provider}", h.requireAuth(http.HandlerFunc(h.handleSaveProvider)))

	return h
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mux.ServeHTTP(w, r)
}

func (h *Handler) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimSpace(r.Header.Get("X-API-Key"))
		if token == "" {
			auth := r.Header.Get("Authorization")
			if strings.HasPrefix(auth, "Bearer ") {
				token = strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
			}
		}
		if token == "" || !h.validKey(token) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized: invalid API key"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *Handler) validKey(provided string) bool {
	pb := []byte(provided)
	for _, k := range h.apiKeys {
		if subtle.ConstantTimeCompare(pb, []byte(k)) == 1 {
			return true
		}
	}
	return false
}

func (h *Handler) handleUI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(consoleHTML))
}

func (h *Handler) handleOverview(w http.ResponseWriter, r *http.Request) {
	stats, err := h.svc.GetTransactionStats(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"app_url":           h.appURL,
		"callback_base_url": h.callbackBaseURL,
		"db_schema":         h.dbSchema,
		"active_providers":  h.svc.ActiveProviders(),
		"stats":             stats,
	})
}

func (h *Handler) handleListTransactions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))

	filter := domain.ListPaymentsFilter{
		Status:   domain.PaymentStatus(strings.ToUpper(strings.TrimSpace(q.Get("status")))),
		Provider: strings.TrimSpace(q.Get("provider")),
		Search:   strings.TrimSpace(q.Get("search")),
		Limit:    limit,
		Offset:   offset,
	}

	items, total, err := h.svc.ListPayments(r.Context(), filter)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if items == nil {
		items = []*domain.Payment{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"total": total,
	})
}

func (h *Handler) handleListDeliveries(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	items, err := h.svc.ListWebhookDeliveries(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if items == nil {
		items = []domain.WebhookDeliveryRecord{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) handleListProviders(w http.ResponseWriter, r *http.Request) {
	configs, err := h.svc.ListProviderConfigs(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"callback_base_url": h.callbackBaseURL,
		"providers":         configs,
	})
}

func (h *Handler) handleSaveProvider(w http.ResponseWriter, r *http.Request) {
	providerName := r.PathValue("provider")
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "failed to read body"})
		return
	}

	var req struct {
		Enabled bool              `json:"enabled"`
		Config  map[string]string `json:"config"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON payload"})
		return
	}

	if err := h.svc.SaveProviderConfig(r.Context(), providerName, req.Enabled, req.Config); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"saved":            true,
		"provider":         strings.ToLower(providerName),
		"enabled":          req.Enabled,
		"active_providers": h.svc.ActiveProviders(),
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
