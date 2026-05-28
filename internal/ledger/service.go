package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/inter-money/internal/model"
	_ "github.com/lib/pq"
)

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

type Service struct {
	repo *Repository
}

func NewService(db *sql.DB) *Service {
	return &Service{repo: NewRepository(db)}
}

func (s *Service) CreatePending(ctx context.Context, req model.TransferRequest, fee int64) (uuid.UUID, string, error) {
	ref, err := s.generateReference(ctx)
	if err != nil {
		return uuid.Nil, "", fmt.Errorf("generateReference: %w", err)
	}

	id := uuid.New()
	total := req.Amount + fee

	query := `
		INSERT INTO transactions (
			id, reference,
			source_phone, source_operator,
			target_phone, target_operator,
			amount, fee_amount, total_debited,
			status, initiated_by, ip_address
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'pending',$10,$11)
	`
	var initiatedBy interface{}
	if req.InitiatedBy != nil {
		initiatedBy = *req.InitiatedBy
	}

	_, err = s.repo.db.ExecContext(ctx, query,
		id, ref,
		req.SourcePhone, req.SourceOperator,
		req.TargetPhone, req.TargetOperator,
		req.Amount, fee, total,
		initiatedBy, nullString(req.IPAddress),
	)
	if err != nil {
		return uuid.Nil, "", fmt.Errorf("insert transaction: %w", err)
	}

	s.addEvent(ctx, id, "initiated", nil, nil, nil)
	return id, ref, nil
}

func (s *Service) MarkDebitInitiated(ctx context.Context, id uuid.UUID, orangeTxID string) error {
	query := `
		UPDATE transactions
		SET orange_tx_id = $1
		WHERE id = $2 AND status = 'pending'
	`
	_, err := s.repo.db.ExecContext(ctx, query, orangeTxID, id)
	if err != nil {
		return fmt.Errorf("MarkDebitInitiated: %w", err)
	}
	s.addEvent(ctx, id, "debit_sent", strPtr(string(model.OperatorOrange)), &orangeTxID, nil)
	return nil
}

func (s *Service) MarkDebited(ctx context.Context, id uuid.UUID, orangeTxID string) error {
	now := time.Now()
	query := `
		UPDATE transactions
		SET status = 'debited',
		    orange_tx_id = $1,
		    debited_at = $2
		WHERE id = $3 AND status = 'pending'
	`
	res, err := s.repo.db.ExecContext(ctx, query, orangeTxID, now, id)
	if err != nil {
		return fmt.Errorf("MarkDebited: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("MarkDebited: aucune ligne affectee - statut inattendu")
	}
	return nil
}

func (s *Service) MarkSuccess(ctx context.Context, id uuid.UUID, moovTxID string) error {
	now := time.Now()
	query := `
		UPDATE transactions
		SET status = 'success',
		    moov_tx_id = $1,
		    credited_at = $2,
		    completed_at = $2
		WHERE id = $3 AND status = 'debited'
	`
	res, err := s.repo.db.ExecContext(ctx, query, moovTxID, now, id)
	if err != nil {
		return fmt.Errorf("MarkSuccess: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("MarkSuccess: aucune ligne affectee")
	}
	return nil
}

func (s *Service) MarkFailed(ctx context.Context, id uuid.UUID, reason string) error {
	now := time.Now()
	query := `
		UPDATE transactions
		SET status = 'failed',
		    failure_reason = $1,
		    completed_at = $2
		WHERE id = $3 AND status IN ('pending', 'debited')
	`
	_, err := s.repo.db.ExecContext(ctx, query, reason, now, id)
	if err != nil {
		return fmt.Errorf("MarkFailed: %w", err)
	}
	s.addEvent(ctx, id, "failed", nil, nil, jsonStr(map[string]string{"reason": reason}))
	return nil
}

func (s *Service) MarkRefunding(ctx context.Context, id uuid.UUID, reason string) error {
	query := `
		UPDATE transactions
		SET status = 'refunding',
		    failure_reason = $1
		WHERE id = $2 AND status = 'debited'
	`
	_, err := s.repo.db.ExecContext(ctx, query, reason, id)
	if err != nil {
		return fmt.Errorf("MarkRefunding: %w", err)
	}
	s.addEvent(ctx, id, "refund_initiated", nil, nil, jsonStr(map[string]string{"reason": reason}))
	return nil
}

func (s *Service) MarkRefunded(ctx context.Context, id uuid.UUID) error {
	now := time.Now()
	query := `
		UPDATE transactions
		SET status = 'refunded',
		    refunded_at = $1,
		    completed_at = $1
		WHERE id = $2 AND status = 'refunding'
	`
	_, err := s.repo.db.ExecContext(ctx, query, now, id)
	if err != nil {
		return fmt.Errorf("MarkRefunded: %w", err)
	}
	s.addEvent(ctx, id, "refunded", nil, nil, nil)
	return nil
}

func (s *Service) GetByReference(ctx context.Context, ref string) (*model.Transaction, error) {
	query := `
		SELECT id, reference,
		       source_phone, source_operator,
		       target_phone, target_operator,
		       amount, fee_amount, total_debited,
		       status, failure_reason,
		       orange_tx_id, moov_tx_id,
		       created_at, debited_at, credited_at, completed_at, refunded_at,
		       initiated_by, ip_address
		FROM transactions
		WHERE reference = $1
	`
	row := s.repo.db.QueryRowContext(ctx, query, ref)
	return scanTransaction(row)
}

func (s *Service) GetByID(ctx context.Context, id uuid.UUID) (*model.Transaction, error) {
	query := `
		SELECT id, reference,
		       source_phone, source_operator,
		       target_phone, target_operator,
		       amount, fee_amount, total_debited,
		       status, failure_reason,
		       orange_tx_id, moov_tx_id,
		       created_at, debited_at, credited_at, completed_at, refunded_at,
		       initiated_by, ip_address
		FROM transactions
		WHERE id = $1
	`
	row := s.repo.db.QueryRowContext(ctx, query, id)
	return scanTransaction(row)
}

func (s *Service) ListByPhone(ctx context.Context, phone string, limit int) ([]*model.Transaction, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	query := `
		SELECT id, reference,
		       source_phone, source_operator,
		       target_phone, target_operator,
		       amount, fee_amount, total_debited,
		       status, failure_reason,
		       orange_tx_id, moov_tx_id,
		       created_at, debited_at, credited_at, completed_at, refunded_at,
		       initiated_by, ip_address
		FROM transactions
		WHERE source_phone = $1 OR target_phone = $1
		ORDER BY created_at DESC
		LIMIT $2
	`
	rows, err := s.repo.db.QueryContext(ctx, query, phone, limit)
	if err != nil {
		return nil, fmt.Errorf("ListByPhone: %w", err)
	}
	defer rows.Close()

	var txs []*model.Transaction
	for rows.Next() {
		tx, err := scanTransaction(rows)
		if err != nil {
			return nil, err
		}
		txs = append(txs, tx)
	}
	return txs, rows.Err()
}

func (s *Service) AddEvent(ctx context.Context, txID uuid.UUID, eventType string, operator model.OperatorName, operatorRef string, payload json.RawMessage) {
	var opPtr *string
	if operator != "" {
		s := string(operator)
		opPtr = &s
	}
	var refPtr *string
	if operatorRef != "" {
		refPtr = &operatorRef
	}
	go s.addEvent(ctx, txID, eventType, opPtr, refPtr, payload)
}

func (s *Service) addEvent(ctx context.Context, txID uuid.UUID, eventType string, operator *string, operatorRef *string, payload json.RawMessage) {
	query := `
		INSERT INTO transaction_events (tx_id, event_type, operator, operator_ref, payload)
		VALUES ($1, $2, $3, $4, $5)
	`
	var opVal interface{}
	if operator != nil {
		opVal = *operator
	}
	var opRefVal interface{}
	if operatorRef != nil {
		opRefVal = *operatorRef
	}
	var payloadVal interface{}
	if payload != nil {
		payloadVal = payload
	}

	dbCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	s.repo.db.ExecContext(dbCtx, query, txID, eventType, opVal, opRefVal, payloadVal)
}

func (s *Service) SaveWebhook(ctx context.Context, op model.OperatorName, operatorTxID string, payload []byte) (int64, error) {
	query := `
		INSERT INTO webhooks_incoming (operator, operator_tx_id, payload, received_at)
		VALUES ($1, $2, $3, NOW())
		RETURNING id
	`
	var id int64
	err := s.repo.db.QueryRowContext(ctx, query,
		string(op),
		nullString(operatorTxID),
		payload,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("SaveWebhook: %w", err)
	}
	return id, nil
}

func (s *Service) MarkWebhookProcessed(ctx context.Context, webhookID int64, txID uuid.UUID) {
	query := `
		UPDATE webhooks_incoming
		SET processed = true,
		    processed_at = NOW(),
		    tx_id = $1
		WHERE id = $2
	`
	s.repo.db.ExecContext(ctx, query, txID, webhookID)
}

func (s *Service) MarkWebhookError(ctx context.Context, webhookID int64, errMsg string) {
	query := `
		UPDATE webhooks_incoming
		SET error = $1
		WHERE id = $2
	`
	s.repo.db.ExecContext(ctx, query, errMsg, webhookID)
}

type FloatDebitResult struct {
	Success    bool
	NewBalance int64
	NewLevel   model.AlertLevel
}

func (s *Service) DebitFloat(ctx context.Context, op model.OperatorName, amount int64, txID uuid.UUID) (*FloatDebitResult, error) {
	query := `SELECT success, new_balance, new_level FROM debit_float($1, $2, $3)`
	var result FloatDebitResult
	err := s.repo.db.QueryRowContext(ctx, query, string(op), amount, txID).
		Scan(&result.Success, &result.NewBalance, &result.NewLevel)
	if err != nil {
		return nil, fmt.Errorf("debit_float: %w", err)
	}
	return &result, nil
}

func (s *Service) CreditFloat(ctx context.Context, op model.OperatorName, amount int64, txID uuid.UUID) error {
	query := `
		UPDATE float_accounts
		SET balance = balance + $1,
		    updated_at = NOW()
		WHERE operator = $2
	`
	_, err := s.repo.db.ExecContext(ctx, query, amount, string(op))
	if err != nil {
		return fmt.Errorf("CreditFloat: %w", err)
	}

	s.repo.db.ExecContext(ctx, `
		INSERT INTO float_events (operator, event_type, amount, balance_before, balance_after, tx_id)
		SELECT $1, 'refund', $2,
		       balance,
		       balance + $2,
		       $3
		FROM float_accounts WHERE operator = $1
	`, string(op), amount, txID)

	return nil
}

func (s *Service) CreateAirtimeOrder(ctx context.Context, order interface{}, commission int64) (uuid.UUID, string, error) {
	ref, err := s.generateAirtimeReference(ctx)
	if err != nil {
		return uuid.Nil, "", fmt.Errorf("generateAirtimeReference: %w", err)
	}
	id := uuid.New()
	return id, ref, nil
}

func (s *Service) MarkAirtimeSuccess(ctx context.Context, id uuid.UUID, operatorRef string) error {
	now := time.Now()
	query := `
		UPDATE airtime_orders
		SET status = 'success',
		    operator_ref = $1,
		    completed_at = $2
		WHERE id = $3 AND status = 'pending'
	`
	_, err := s.repo.db.ExecContext(ctx, query, operatorRef, now, id)
	return err
}

func (s *Service) MarkAirtimeFailed(ctx context.Context, id uuid.UUID, reason string) error {
	now := time.Now()
	query := `
		UPDATE airtime_orders
		SET status = 'failed',
		    failure_reason = $1,
		    completed_at = $2
		WHERE id = $3 AND status IN ('pending', 'refunding')
	`
	_, err := s.repo.db.ExecContext(ctx, query, reason, now, id)
	return err
}

func (s *Service) generateReference(ctx context.Context) (string, error) {
	var ref string
	err := s.repo.db.QueryRowContext(ctx, `SELECT generate_tx_reference()`).Scan(&ref)
	return ref, err
}

func (s *Service) generateAirtimeReference(ctx context.Context) (string, error) {
	var ref string
	err := s.repo.db.QueryRowContext(ctx, `SELECT generate_airtime_reference()`).Scan(&ref)
	return ref, err
}

func scanTransaction(scanner interface {
	Scan(...interface{}) error
}) (*model.Transaction, error) {
	var tx model.Transaction
	var (
		failureReason sql.NullString
		orangeTxID    sql.NullString
		moovTxID      sql.NullString
		debitedAt     sql.NullTime
		creditedAt    sql.NullTime
		completedAt   sql.NullTime
		refundedAt    sql.NullTime
		initiatedBy   uuid.NullUUID
		ipAddress     sql.NullString
	)

	err := scanner.Scan(
		&tx.ID, &tx.Reference,
		&tx.SourcePhone, &tx.SourceOperator,
		&tx.TargetPhone, &tx.TargetOperator,
		&tx.Amount, &tx.FeeAmount, &tx.TotalDebited,
		&tx.Status, &failureReason,
		&orangeTxID, &moovTxID,
		&tx.CreatedAt, &debitedAt, &creditedAt, &completedAt, &refundedAt,
		&initiatedBy, &ipAddress,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("transaction introuvable")
		}
		return nil, fmt.Errorf("scan transaction: %w", err)
	}

	if failureReason.Valid {
		tx.FailureReason = &failureReason.String
	}
	if orangeTxID.Valid {
		tx.OrangeTxID = &orangeTxID.String
	}
	if moovTxID.Valid {
		tx.MoovTxID = &moovTxID.String
	}
	if debitedAt.Valid {
		tx.DebitedAt = &debitedAt.Time
	}
	if creditedAt.Valid {
		tx.CreditedAt = &creditedAt.Time
	}
	if completedAt.Valid {
		tx.CompletedAt = &completedAt.Time
	}
	if refundedAt.Valid {
		tx.RefundedAt = &refundedAt.Time
	}
	if initiatedBy.Valid {
		tx.InitiatedBy = &initiatedBy.UUID
	}
	if ipAddress.Valid {
		s := ipAddress.String
		tx.IPAddress = &s
	}

	return &tx, nil
}

func nullString(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

func strPtr(s string) *string { return &s }

func jsonStr(v interface{}) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

var _ interface {
	CreatePending(context.Context, model.TransferRequest, int64) (uuid.UUID, string, error)
	MarkDebited(context.Context, uuid.UUID, string) error
	MarkSuccess(context.Context, uuid.UUID, string) error
	MarkFailed(context.Context, uuid.UUID, string) error
	MarkRefunding(context.Context, uuid.UUID, string) error
	MarkRefunded(context.Context, uuid.UUID) error
	GetByReference(context.Context, string) (*model.Transaction, error)
	SaveWebhook(context.Context, model.OperatorName, string, []byte) (int64, error)
	MarkWebhookProcessed(context.Context, int64, uuid.UUID)
	MarkWebhookError(context.Context, int64, string)
	DebitFloat(context.Context, model.OperatorName, int64, uuid.UUID) (*FloatDebitResult, error)
	CreditFloat(context.Context, model.OperatorName, int64, uuid.UUID) error
} = (*Service)(nil)

func ConnectPostgres(databaseURL string) (*sql.DB, error) {
	db, err := sql.Open("postgres", databaseURL)
	if err != nil {
		return nil, fmt.Errorf("sql.Open: %w", err)
	}

	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(10)
	db.SetConnMaxLifetime(5 * time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	return db, nil
}

func ConnectPostgresMust(databaseURL string) *sql.DB {
	db, err := ConnectPostgres(databaseURL)
	if err != nil {
		panic("impossible de se connecter a PostgreSQL: " + err.Error())
	}
	return db
}
