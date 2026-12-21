package memory

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"payment-gateway/internal/domain"
)

// Store is a thread-safe in-memory implementation of domain.PaymentRepository
// used for unit testing and local development without a database.
type Store struct {
	mu              sync.RWMutex
	byID            map[string]*domain.Payment
	byIdemKey       map[string]string
	byProviderTx    map[string]string // "provider|provider_tx_id" -> id
	webhookEvents   map[string]bool   // "provider|dedup_key" -> true
	deliveries      []domain.WebhookDeliveryRecord
	providerConfigs map[string]domain.ProviderConfigRecord
}

// New creates an empty in-memory Store.
func New() *Store {
	return &Store{
		byID:            make(map[string]*domain.Payment),
		byIdemKey:       make(map[string]string),
		byProviderTx:    make(map[string]string),
		webhookEvents:   make(map[string]bool),
		providerConfigs: make(map[string]domain.ProviderConfigRecord),
	}
}

func (s *Store) Ping(_ context.Context) error {
	return nil
}

func (s *Store) GetByID(_ context.Context, id string) (*domain.Payment, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.byID[id]
	if !ok {
		return nil, domain.ErrPaymentNotFound
	}
	return clonePayment(p), nil
}

func (s *Store) GetByIdempotencyKey(_ context.Context, key string) (*domain.Payment, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	id, ok := s.byIdemKey[key]
	if !ok {
		return nil, domain.ErrPaymentNotFound
	}
	return clonePayment(s.byID[id]), nil
}

func (s *Store) GetByProviderTxID(_ context.Context, provider, providerTxID string) (*domain.Payment, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	id, ok := s.byProviderTx[provider+"|"+providerTxID]
	if !ok {
		return nil, domain.ErrPaymentNotFound
	}
	return clonePayment(s.byID[id]), nil
}

func (s *Store) Create(_ context.Context, p *domain.Payment) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.byIdemKey[p.IdempotencyKey]; exists {
		return domain.ErrIdempotencyConflict
	}
	cp := clonePayment(p)
	s.byID[cp.ID] = cp
	s.byIdemKey[cp.IdempotencyKey] = cp.ID
	if cp.ProviderTxID != "" {
		s.byProviderTx[cp.Provider+"|"+cp.ProviderTxID] = cp.ID
	}
	return nil
}

func (s *Store) UpdateStatus(_ context.Context, id string, newStatus domain.PaymentStatus, failureReason string) (*domain.Payment, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.byID[id]
	if !ok {
		return nil, false, domain.ErrPaymentNotFound
	}
	if p.Status == newStatus {
		return clonePayment(p), false, nil
	}
	if err := domain.ValidateTransition(p.Status, newStatus); err != nil {
		return nil, false, err
	}
	p.Status = newStatus
	p.FailureReason = failureReason
	p.UpdatedAt = time.Now().UTC()
	return clonePayment(p), true, nil
}

func (s *Store) ApplyWebhookEvent(_ context.Context, event domain.UnifiedWebhookEvent, _ string) (*domain.Payment, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	id, ok := s.byProviderTx[event.Provider+"|"+event.ProviderTxID]
	if !ok {
		return nil, false, domain.ErrPaymentNotFound
	}
	p := s.byID[id]

	dedup := event.Provider + "|" + event.DedupKey()
	if s.webhookEvents[dedup] {
		return clonePayment(p), false, domain.ErrDuplicateWebhook
	}

	if p.Status == event.Status {
		s.webhookEvents[dedup] = true
		return clonePayment(p), false, nil
	}

	if err := domain.ValidateTransition(p.Status, event.Status); err != nil {
		return nil, false, err
	}

	s.webhookEvents[dedup] = true
	p.Status = event.Status
	p.FailureReason = event.FailureReason
	p.UpdatedAt = time.Now().UTC()
	return clonePayment(p), true, nil
}

func (s *Store) RecordWebhookDelivery(_ context.Context, rec domain.WebhookDeliveryRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}
	s.deliveries = append(s.deliveries, rec)
	return nil
}

func (s *Store) ListPayments(_ context.Context, filter domain.ListPaymentsFilter) ([]*domain.Payment, int64, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	search := strings.ToLower(strings.TrimSpace(filter.Search))
	prov := strings.ToLower(strings.TrimSpace(filter.Provider))

	var matched []*domain.Payment
	for _, p := range s.byID {
		if filter.Status != "" && p.Status != filter.Status {
			continue
		}
		if prov != "" && p.Provider != prov {
			continue
		}
		if search != "" {
			if !strings.Contains(strings.ToLower(p.ID), search) &&
				!strings.Contains(strings.ToLower(p.MerchantOrderID), search) &&
				!strings.Contains(strings.ToLower(p.ProviderTxID), search) {
				continue
			}
		}
		matched = append(matched, clonePayment(p))
	}

	sort.Slice(matched, func(i, j int) bool {
		return matched[i].CreatedAt.After(matched[j].CreatedAt)
	})

	total := int64(len(matched))
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	if offset >= len(matched) {
		return []*domain.Payment{}, total, nil
	}
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	end := offset + limit
	if end > len(matched) {
		end = len(matched)
	}
	return matched[offset:end], total, nil
}

func (s *Store) GetTransactionStats(_ context.Context) (*domain.TransactionStats, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	stats := &domain.TransactionStats{
		VolumeByCurrency: make(map[string]int64),
	}
	for _, p := range s.byID {
		stats.TotalCount++
		switch p.Status {
		case domain.StatusSucceeded:
			stats.SucceededCount++
			stats.VolumeByCurrency[p.Currency] += p.Amount
		case domain.StatusPending, domain.StatusProcessing:
			stats.PendingCount++
		case domain.StatusFailed, domain.StatusExpired:
			stats.FailedCount++
		case domain.StatusRefunded:
			stats.RefundedCount++
		}
	}
	return stats, nil
}

func (s *Store) ListWebhookDeliveries(_ context.Context, paymentID string) ([]domain.WebhookDeliveryRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []domain.WebhookDeliveryRecord
	for _, d := range s.deliveries {
		if d.PaymentID == paymentID {
			out = append(out, d)
		}
	}
	return out, nil
}

func (s *Store) ListProviderConfigs(_ context.Context) ([]domain.ProviderConfigRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.ProviderConfigRecord, 0, len(s.providerConfigs))
	for _, r := range s.providerConfigs {
		out = append(out, cloneProviderConfig(r))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Provider < out[j].Provider })
	return out, nil
}

func (s *Store) GetProviderConfig(_ context.Context, provider string) (*domain.ProviderConfigRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.providerConfigs[strings.ToLower(strings.TrimSpace(provider))]
	if !ok {
		return nil, domain.ErrProviderNotFound
	}
	cp := cloneProviderConfig(rec)
	return &cp, nil
}

func (s *Store) UpsertProviderConfig(_ context.Context, rec domain.ProviderConfigRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := strings.ToLower(strings.TrimSpace(rec.Provider))
	rec.Provider = key
	rec.UpdatedAt = time.Now().UTC()
	s.providerConfigs[key] = cloneProviderConfig(rec)
	return nil
}

func cloneProviderConfig(r domain.ProviderConfigRecord) domain.ProviderConfigRecord {
	cp := r
	cp.Config = make(map[string]string, len(r.Config))
	for k, v := range r.Config {
		cp.Config[k] = v
	}
	return cp
}

// Deliveries returns recorded webhook delivery attempts (helper for tests).
func (s *Store) Deliveries() []domain.WebhookDeliveryRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.WebhookDeliveryRecord, len(s.deliveries))
	copy(out, s.deliveries)
	return out
}

func clonePayment(p *domain.Payment) *domain.Payment {
	if p == nil {
		return nil
	}
	cp := *p
	if p.ExpiresAt != nil {
		t := *p.ExpiresAt
		cp.ExpiresAt = &t
	}
	if p.Metadata != nil {
		cp.Metadata = make(map[string]string, len(p.Metadata))
		for k, v := range p.Metadata {
			cp.Metadata[k] = v
		}
	}
	return &cp
}
