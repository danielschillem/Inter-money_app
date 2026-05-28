package model

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

type OperatorName string

const (
	OperatorOrange OperatorName = "orange"
	OperatorMoov   OperatorName = "moov"
	OperatorCoris  OperatorName = "coris"
)

type TxStatus string

const (
	TxStatusPending   TxStatus = "pending"
	TxStatusDebited   TxStatus = "debited"
	TxStatusSuccess   TxStatus = "success"
	TxStatusFailed    TxStatus = "failed"
	TxStatusRefunding TxStatus = "refunding"
	TxStatusRefunded  TxStatus = "refunded"
)

func (s TxStatus) IsTerminal() bool {
	return s == TxStatusSuccess || s == TxStatusFailed || s == TxStatusRefunded
}

type KYCLevel string

const (
	KYCBasic    KYCLevel = "basic"
	KYCStandard KYCLevel = "standard"
	KYCEnhanced KYCLevel = "enhanced"
)

func (k KYCLevel) LimitPerTx() int64 {
	switch k {
	case KYCBasic:
		return 200_000
	case KYCStandard:
		return 1_000_000
	case KYCEnhanced:
		return 5_000_000
	default:
		return 0
	}
}

type AlertLevel string

const (
	AlertNormal   AlertLevel = "normal"
	AlertWarning  AlertLevel = "warning"
	AlertCritical AlertLevel = "critical"
)

type FloatEventType string

const (
	FloatEventDebit      FloatEventType = "debit"
	FloatEventRefund     FloatEventType = "refund"
	FloatEventTopup      FloatEventType = "topup"
	FloatEventAdjustment FloatEventType = "adjustment"
)

type User struct {
	ID        uuid.UUID    `db:"id"`
	Phone     string       `db:"phone"`
	PhoneHash []byte       `db:"phone_hash"`
	Operator  OperatorName `db:"operator"`
	KYCLevel  KYCLevel     `db:"kyc_level"`
	IsActive  bool         `db:"is_active"`
	CreatedAt time.Time    `db:"created_at"`
	UpdatedAt time.Time    `db:"updated_at"`
}

type Transaction struct {
	ID             uuid.UUID    `db:"id"`
	Reference      string       `db:"reference"`
	SourcePhone    string       `db:"source_phone"`
	SourceOperator OperatorName `db:"source_operator"`
	TargetPhone    string       `db:"target_phone"`
	TargetOperator OperatorName `db:"target_operator"`
	Amount         int64        `db:"amount"`
	FeeAmount      int64        `db:"fee_amount"`
	TotalDebited   int64        `db:"total_debited"`
	Status         TxStatus     `db:"status"`
	FailureReason  *string      `db:"failure_reason"`
	OrangeTxID     *string      `db:"orange_tx_id"`
	MoovTxID       *string      `db:"moov_tx_id"`
	CreatedAt      time.Time    `db:"created_at"`
	DebitedAt      *time.Time   `db:"debited_at"`
	CreditedAt     *time.Time   `db:"credited_at"`
	CompletedAt    *time.Time   `db:"completed_at"`
	RefundedAt     *time.Time   `db:"refunded_at"`
	InitiatedBy    *uuid.UUID   `db:"initiated_by"`
	IPAddress      *string      `db:"ip_address"`
}

type TransactionEvent struct {
	ID          int64           `db:"id"`
	TxID        uuid.UUID       `db:"tx_id"`
	EventType   string          `db:"event_type"`
	Operator    *OperatorName   `db:"operator"`
	OperatorRef *string         `db:"operator_ref"`
	Payload     json.RawMessage `db:"payload"`
	CreatedAt   time.Time       `db:"created_at"`
}

type FloatAccount struct {
	ID          uuid.UUID    `db:"id"`
	Operator    OperatorName `db:"operator"`
	Balance     int64        `db:"balance"`
	AlertLevel  AlertLevel   `db:"alert_level"`
	LastTopupAt *time.Time   `db:"last_topup_at"`
	UpdatedAt   time.Time    `db:"updated_at"`
}

type FloatDebitResult struct {
	Success    bool
	NewBalance int64
	NewLevel   AlertLevel
}

type WebhookIncoming struct {
	ID             int64           `db:"id"`
	Operator       OperatorName    `db:"operator"`
	OperatorTxID   *string         `db:"operator_tx_id"`
	Payload        json.RawMessage `db:"payload"`
	Signature      *string         `db:"signature"`
	SignatureValid *bool           `db:"signature_valid"`
	Processed      bool            `db:"processed"`
	ProcessedAt    *time.Time      `db:"processed_at"`
	TxID           *uuid.UUID      `db:"tx_id"`
	Error          *string         `db:"error"`
	ReceivedAt     time.Time       `db:"received_at"`
}

type TransferRequest struct {
	SourcePhone    string
	SourceOperator OperatorName
	TargetPhone    string
	TargetOperator OperatorName
	Amount         int64
	InitiatedBy    *uuid.UUID
	IPAddress      string
}

func (r *TransferRequest) CalculateFee() int64 {
	return (r.Amount * 8) / 1000
}

type TransferResult struct {
	Status    TxStatus
	TxID      uuid.UUID
	Reference string
	Message   string
}

const (
	BCEAOMaxTxAmount     int64 = 5_000_000
	FloatWarningPct            = 30
	FloatCriticalPct           = 15
	OperatorTimeoutSeconds     = 8
	WebhookRetentionDays       = 90
	OTPValidityMinutes         = 5
	OTPMaxAttempts             = 3
)
