package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/lib/pq"

	"payment-gateway/internal/domain"
)

var validSchemaRe = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// Store implements domain.PaymentRepository backed by Supabase PostgreSQL
// in an isolated schema (default: `payments`), allowing safe co-location with
// Auth App's `public` schema in the same Supabase database.
type Store struct {
	db     *sql.DB
	schema string
}

// New wraps an open *sql.DB and binds all queries to the specified Postgres schema.
func New(db *sql.DB, schema string) (*Store, error) {
	if schema == "" {
		schema = "payments"
	}
	if !validSchemaRe.MatchString(schema) {
		return nil, fmt.Errorf("invalid postgres schema name %q", schema)
	}
	return &Store{db: db, schema: schema}, nil
}

func (s *Store) tbl(name string) string {
	return s.schema + "." + name
}

// Ping verifies database connectivity.
func (s *Store) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

// Migrate idempotently creates the isolated schema, tables, indexes, and RLS policies.
func (s *Store) Migrate(ctx context.Context) error {
	stmts := []string{
		fmt.Sprintf(`CREATE SCHEMA IF NOT EXISTS %s`, s.schema),
		fmt.Sprintf(`REVOKE ALL ON SCHEMA %s FROM PUBLIC`, s.schema),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			id                 TEXT PRIMARY KEY,
			idempotency_key    TEXT NOT NULL UNIQUE,
			request_hash       TEXT NOT NULL,
			merchant_order_id  TEXT NOT NULL,
			provider           TEXT NOT NULL,
			provider_tx_id     TEXT,
			amount             BIGINT NOT NULL CHECK (amount > 0),
			currency           TEXT NOT NULL CHECK (char_length(currency) = 3),
			status             TEXT NOT NULL CHECK (status IN ('PENDING','PROCESSING','SUCCEEDED','FAILED','EXPIRED','REFUNDED')),
			description        TEXT NOT NULL DEFAULT '',
			checkout_url       TEXT NOT NULL DEFAULT '',
			qr_data            TEXT NOT NULL DEFAULT '',
			callback_url       TEXT NOT NULL DEFAULT '',
			return_url         TEXT NOT NULL DEFAULT '',
			cancel_url         TEXT NOT NULL DEFAULT '',
			metadata           JSONB NOT NULL DEFAULT '{}'::jsonb,
			failure_reason     TEXT NOT NULL DEFAULT '',
			expires_at         TIMESTAMPTZ,
			created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`, s.tbl("transactions")),
		fmt.Sprintf(`CREATE UNIQUE INDEX IF NOT EXISTS idx_%s_tx_provider_tx_id
			ON %s (provider, provider_tx_id)
			WHERE provider_tx_id IS NOT NULL AND provider_tx_id <> ''`, s.schema, s.tbl("transactions")),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS idx_%s_tx_merchant_order_id
			ON %s (merchant_order_id)`, s.schema, s.tbl("transactions")),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS idx_%s_tx_active_status
			ON %s (status, created_at)
			WHERE status IN ('PENDING', 'PROCESSING')`, s.schema, s.tbl("transactions")),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			id                 BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
			provider           TEXT NOT NULL,
			dedup_key          TEXT NOT NULL,
			provider_event_id  TEXT NOT NULL DEFAULT '',
			provider_tx_id     TEXT NOT NULL DEFAULT '',
			payment_id         TEXT REFERENCES %s (id) ON DELETE SET NULL,
			target_status      TEXT NOT NULL,
			raw_payload        TEXT NOT NULL,
			processed_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE (provider, dedup_key)
		)`, s.tbl("webhook_events"), s.tbl("transactions")),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS idx_%s_webhook_events_payment_id
			ON %s (payment_id) WHERE payment_id IS NOT NULL`, s.schema, s.tbl("webhook_events")),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			id                 BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
			event_id           TEXT NOT NULL,
			payment_id         TEXT NOT NULL REFERENCES %s (id) ON DELETE CASCADE,
			callback_url       TEXT NOT NULL,
			status             TEXT NOT NULL CHECK (status IN ('PENDING','DELIVERED','FAILED')),
			attempt_count      INTEGER NOT NULL DEFAULT 0,
			last_http_status   INTEGER NOT NULL DEFAULT 0,
			last_error         TEXT NOT NULL DEFAULT '',
			created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`, s.tbl("webhook_deliveries"), s.tbl("transactions")),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS idx_%s_webhook_deliveries_payment_id
			ON %s (payment_id)`, s.schema, s.tbl("webhook_deliveries")),
		fmt.Sprintf(`ALTER TABLE %s ENABLE ROW LEVEL SECURITY`, s.tbl("transactions")),
		fmt.Sprintf(`ALTER TABLE %s ENABLE ROW LEVEL SECURITY`, s.tbl("webhook_events")),
		fmt.Sprintf(`ALTER TABLE %s ENABLE ROW LEVEL SECURITY`, s.tbl("webhook_deliveries")),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			provider   TEXT PRIMARY KEY CHECK (provider IN ('payos','vnpay','stripe')),
			enabled    BOOLEAN NOT NULL DEFAULT FALSE,
			config     JSONB NOT NULL DEFAULT '{}'::jsonb,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`, s.tbl("provider_configs")),
		fmt.Sprintf(`ALTER TABLE %s ENABLE ROW LEVEL SECURITY`, s.tbl("provider_configs")),
	}

	for _, stmt := range stmts {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("migrate statement failed: %w", err)
		}
	}
	return nil
}

const selectCols = `id, idempotency_key, request_hash, merchant_order_id, provider,
	COALESCE(provider_tx_id, ''), amount, currency, status, description,
	checkout_url, qr_data, callback_url, return_url, cancel_url,
	metadata, failure_reason, expires_at, created_at, updated_at`

func scanPayment(row interface{ Scan(dest ...any) error }) (*domain.Payment, error) {
	var p domain.Payment
	var status string
	var metaBytes []byte
	var expiresAt sql.NullTime

	err := row.Scan(
		&p.ID, &p.IdempotencyKey, &p.RequestHash, &p.MerchantOrderID, &p.Provider,
		&p.ProviderTxID, &p.Amount, &p.Currency, &status, &p.Description,
		&p.CheckoutURL, &p.QRData, &p.CallbackURL, &p.ReturnURL, &p.CancelURL,
		&metaBytes, &p.FailureReason, &expiresAt, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrPaymentNotFound
		}
		return nil, err
	}
	p.Status = domain.PaymentStatus(status)
	if expiresAt.Valid {
		t := expiresAt.Time.UTC()
		p.ExpiresAt = &t
	}
	if len(metaBytes) > 0 {
		_ = json.Unmarshal(metaBytes, &p.Metadata)
	}
	return &p, nil
}

func (s *Store) GetByID(ctx context.Context, id string) (*domain.Payment, error) {
	q := fmt.Sprintf(`SELECT %s FROM %s WHERE id = $1`, selectCols, s.tbl("transactions"))
	return scanPayment(s.db.QueryRowContext(ctx, q, id))
}

func (s *Store) GetByIdempotencyKey(ctx context.Context, key string) (*domain.Payment, error) {
	q := fmt.Sprintf(`SELECT %s FROM %s WHERE idempotency_key = $1`, selectCols, s.tbl("transactions"))
	return scanPayment(s.db.QueryRowContext(ctx, q, key))
}

func (s *Store) GetByProviderTxID(ctx context.Context, provider, providerTxID string) (*domain.Payment, error) {
	q := fmt.Sprintf(`SELECT %s FROM %s WHERE provider = $1 AND provider_tx_id = $2`, selectCols, s.tbl("transactions"))
	return scanPayment(s.db.QueryRowContext(ctx, q, provider, providerTxID))
}

func (s *Store) Create(ctx context.Context, p *domain.Payment) error {
	metaJSON := []byte("{}")
	if len(p.Metadata) > 0 {
		b, err := json.Marshal(p.Metadata)
		if err != nil {
			return err
		}
		metaJSON = b
	}

	var providerTxID any
	if p.ProviderTxID != "" {
		providerTxID = p.ProviderTxID
	}

	q := fmt.Sprintf(`INSERT INTO %s (
		id, idempotency_key, request_hash, merchant_order_id, provider,
		provider_tx_id, amount, currency, status, description,
		checkout_url, qr_data, callback_url, return_url, cancel_url,
		metadata, failure_reason, expires_at, created_at, updated_at
	) VALUES (
		$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20
	)`, s.tbl("transactions"))

	_, err := s.db.ExecContext(ctx, q,
		p.ID, p.IdempotencyKey, p.RequestHash, p.MerchantOrderID, p.Provider,
		providerTxID, p.Amount, p.Currency, string(p.Status), p.Description,
		p.CheckoutURL, p.QRData, p.CallbackURL, p.ReturnURL, p.CancelURL,
		metaJSON, p.FailureReason, p.ExpiresAt, p.CreatedAt, p.UpdatedAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return domain.ErrIdempotencyConflict
		}
		return err
	}
	return nil
}

// UpdateStatus locks the row with SELECT ... FOR UPDATE, validates the state machine,
// and updates the status atomically.
func (s *Store) UpdateStatus(ctx context.Context, id string, newStatus domain.PaymentStatus, failureReason string) (*domain.Payment, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()

	qSelect := fmt.Sprintf(`SELECT %s FROM %s WHERE id = $1 FOR UPDATE`, selectCols, s.tbl("transactions"))
	p, err := scanPayment(tx.QueryRowContext(ctx, qSelect, id))
	if err != nil {
		return nil, false, err
	}

	if p.Status == newStatus {
		if err := tx.Commit(); err != nil {
			return nil, false, err
		}
		return p, false, nil
	}

	if err := domain.ValidateTransition(p.Status, newStatus); err != nil {
		return nil, false, err
	}

	now := time.Now().UTC()
	qUpdate := fmt.Sprintf(`UPDATE %s SET status = $1, failure_reason = $2, updated_at = $3 WHERE id = $4`, s.tbl("transactions"))
	if _, err := tx.ExecContext(ctx, qUpdate, string(newStatus), failureReason, now, p.ID); err != nil {
		return nil, false, err
	}

	p.Status = newStatus
	p.FailureReason = failureReason
	p.UpdatedAt = now

	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return p, true, nil
}

// ApplyWebhookEvent atomically deduplicates the inbound PSP webhook and applies
// the state machine transition in a single serializable row-locked transaction.
func (s *Store) ApplyWebhookEvent(ctx context.Context, event domain.UnifiedWebhookEvent, rawPayload string) (*domain.Payment, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()

	// 1. Lock target payment row first by (provider, provider_tx_id)
	qSelect := fmt.Sprintf(`SELECT %s FROM %s WHERE provider = $1 AND provider_tx_id = $2 FOR UPDATE`, selectCols, s.tbl("transactions"))
	p, err := scanPayment(tx.QueryRowContext(ctx, qSelect, event.Provider, event.ProviderTxID))
	if err != nil {
		return nil, false, err
	}

	// 2. Insert webhook deduplication record; UNIQUE (provider, dedup_key) enforces idempotency
	qInsertEvt := fmt.Sprintf(`INSERT INTO %s (
		provider, dedup_key, provider_event_id, provider_tx_id, payment_id, target_status, raw_payload
	) VALUES ($1, $2, $3, $4, $5, $6, $7)
	ON CONFLICT (provider, dedup_key) DO NOTHING`, s.tbl("webhook_events"))

	res, err := tx.ExecContext(ctx, qInsertEvt,
		event.Provider, event.DedupKey(), event.ProviderEventID, event.ProviderTxID,
		p.ID, string(event.Status), rawPayload,
	)
	if err != nil {
		return nil, false, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, false, err
	}
	if affected == 0 {
		return p, false, domain.ErrDuplicateWebhook
	}

	// 3. Apply State Machine transition
	if p.Status == event.Status {
		if err := tx.Commit(); err != nil {
			return nil, false, err
		}
		return p, false, nil
	}

	if err := domain.ValidateTransition(p.Status, event.Status); err != nil {
		return nil, false, err
	}

	now := time.Now().UTC()
	qUpdate := fmt.Sprintf(`UPDATE %s SET status = $1, failure_reason = $2, updated_at = $3 WHERE id = $4`, s.tbl("transactions"))
	if _, err := tx.ExecContext(ctx, qUpdate, string(event.Status), event.FailureReason, now, p.ID); err != nil {
		return nil, false, err
	}

	p.Status = event.Status
	p.FailureReason = event.FailureReason
	p.UpdatedAt = now

	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return p, true, nil
}

// RecordWebhookDelivery inserts an outbound delivery attempt audit record.
func (s *Store) RecordWebhookDelivery(ctx context.Context, rec domain.WebhookDeliveryRecord) error {
	q := fmt.Sprintf(`INSERT INTO %s (
		event_id, payment_id, callback_url, status, attempt_count, last_http_status, last_error
	) VALUES ($1, $2, $3, $4, $5, $6, $7)`, s.tbl("webhook_deliveries"))

	_, err := s.db.ExecContext(ctx, q,
		rec.EventID, rec.PaymentID, rec.CallbackURL, rec.Status,
		rec.AttemptCount, rec.LastHTTPStatus, rec.LastError,
	)
	return err
}

// ListPayments returns filtered, paginated transactions ordered newest-first.
func (s *Store) ListPayments(ctx context.Context, filter domain.ListPaymentsFilter) ([]*domain.Payment, int64, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	var conds []string
	var args []any
	argIdx := 1

	if filter.Status != "" {
		conds = append(conds, fmt.Sprintf("status = $%d", argIdx))
		args = append(args, string(filter.Status))
		argIdx++
	}
	if p := strings.ToLower(strings.TrimSpace(filter.Provider)); p != "" {
		conds = append(conds, fmt.Sprintf("provider = $%d", argIdx))
		args = append(args, p)
		argIdx++
	}
	if q := strings.TrimSpace(filter.Search); q != "" {
		like := "%" + q + "%"
		conds = append(conds, fmt.Sprintf("(id ILIKE $%d OR merchant_order_id ILIKE $%d OR COALESCE(provider_tx_id,'') ILIKE $%d)", argIdx, argIdx, argIdx))
		args = append(args, like)
		argIdx++
	}

	whereClause := ""
	if len(conds) > 0 {
		whereClause = " WHERE " + strings.Join(conds, " AND ")
	}

	var total int64
	countQuery := fmt.Sprintf(`SELECT COUNT(*) FROM %s%s`, s.tbl("transactions"), whereClause)
	if err := s.db.QueryRowContext(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	listQuery := fmt.Sprintf(`SELECT %s FROM %s%s ORDER BY created_at DESC LIMIT $%d OFFSET $%d`,
		selectCols, s.tbl("transactions"), whereClause, argIdx, argIdx+1)
	listArgs := append(append([]any{}, args...), limit, offset)

	rows, err := s.db.QueryContext(ctx, listQuery, listArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var out []*domain.Payment
	for rows.Next() {
		p, err := scanPayment(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

// GetTransactionStats aggregates counts and succeeded volume by currency.
func (s *Store) GetTransactionStats(ctx context.Context) (*domain.TransactionStats, error) {
	stats := &domain.TransactionStats{
		VolumeByCurrency: make(map[string]int64),
	}

	qCounts := fmt.Sprintf(`SELECT status, COUNT(*) FROM %s GROUP BY status`, s.tbl("transactions"))
	rows, err := s.db.QueryContext(ctx, qCounts)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var status string
		var cnt int64
		if err := rows.Scan(&status, &cnt); err != nil {
			return nil, err
		}
		stats.TotalCount += cnt
		switch domain.PaymentStatus(status) {
		case domain.StatusSucceeded:
			stats.SucceededCount += cnt
		case domain.StatusPending, domain.StatusProcessing:
			stats.PendingCount += cnt
		case domain.StatusFailed, domain.StatusExpired:
			stats.FailedCount += cnt
		case domain.StatusRefunded:
			stats.RefundedCount += cnt
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	qVol := fmt.Sprintf(`SELECT currency, COALESCE(SUM(amount), 0) FROM %s WHERE status = 'SUCCEEDED' GROUP BY currency`, s.tbl("transactions"))
	vRows, err := s.db.QueryContext(ctx, qVol)
	if err != nil {
		return nil, err
	}
	defer vRows.Close()
	for vRows.Next() {
		var ccy string
		var sum int64
		if err := vRows.Scan(&ccy, &sum); err != nil {
			return nil, err
		}
		stats.VolumeByCurrency[ccy] = sum
	}
	return stats, vRows.Err()
}

// ListWebhookDeliveries returns outbound webhook delivery attempts for a payment.
func (s *Store) ListWebhookDeliveries(ctx context.Context, paymentID string) ([]domain.WebhookDeliveryRecord, error) {
	q := fmt.Sprintf(`SELECT event_id, payment_id, callback_url, status, attempt_count, last_http_status, last_error, created_at
		FROM %s WHERE payment_id = $1 ORDER BY created_at DESC LIMIT 50`, s.tbl("webhook_deliveries"))
	rows, err := s.db.QueryContext(ctx, q, paymentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.WebhookDeliveryRecord
	for rows.Next() {
		var r domain.WebhookDeliveryRecord
		if err := rows.Scan(&r.EventID, &r.PaymentID, &r.CallbackURL, &r.Status, &r.AttemptCount, &r.LastHTTPStatus, &r.LastError, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListProviderConfigs returns all persisted PSP configurations.
func (s *Store) ListProviderConfigs(ctx context.Context) ([]domain.ProviderConfigRecord, error) {
	q := fmt.Sprintf(`SELECT provider, enabled, config, updated_at FROM %s ORDER BY provider ASC`, s.tbl("provider_configs"))
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.ProviderConfigRecord
	for rows.Next() {
		var rec domain.ProviderConfigRecord
		var cfgBytes []byte
		if err := rows.Scan(&rec.Provider, &rec.Enabled, &cfgBytes, &rec.UpdatedAt); err != nil {
			return nil, err
		}
		rec.Config = make(map[string]string)
		if len(cfgBytes) > 0 {
			_ = json.Unmarshal(cfgBytes, &rec.Config)
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// GetProviderConfig returns the persisted config for a single PSP.
func (s *Store) GetProviderConfig(ctx context.Context, provider string) (*domain.ProviderConfigRecord, error) {
	q := fmt.Sprintf(`SELECT provider, enabled, config, updated_at FROM %s WHERE provider = $1`, s.tbl("provider_configs"))
	var rec domain.ProviderConfigRecord
	var cfgBytes []byte
	err := s.db.QueryRowContext(ctx, q, strings.ToLower(strings.TrimSpace(provider))).Scan(
		&rec.Provider, &rec.Enabled, &cfgBytes, &rec.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrProviderNotFound
		}
		return nil, err
	}
	rec.Config = make(map[string]string)
	if len(cfgBytes) > 0 {
		_ = json.Unmarshal(cfgBytes, &rec.Config)
	}
	return &rec, nil
}

// UpsertProviderConfig inserts or updates a PSP's dynamic credentials.
func (s *Store) UpsertProviderConfig(ctx context.Context, rec domain.ProviderConfigRecord) error {
	cfgJSON := []byte("{}")
	if len(rec.Config) > 0 {
		b, err := json.Marshal(rec.Config)
		if err != nil {
			return err
		}
		cfgJSON = b
	}
	q := fmt.Sprintf(`INSERT INTO %s (provider, enabled, config, updated_at)
		VALUES ($1, $2, $3, NOW())
		ON CONFLICT (provider) DO UPDATE SET
			enabled = EXCLUDED.enabled,
			config = EXCLUDED.config,
			updated_at = NOW()`, s.tbl("provider_configs"))
	_, err := s.db.ExecContext(ctx, q, strings.ToLower(strings.TrimSpace(rec.Provider)), rec.Enabled, cfgJSON)
	return err
}

func isUniqueViolation(err error) bool {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) {
		return pqErr.Code == "23505"
	}
	return false
}
