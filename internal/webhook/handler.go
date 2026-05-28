package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/inter-money/internal/ledger"
	"github.com/inter-money/internal/model"
	"github.com/inter-money/internal/notify"
	"github.com/inter-money/internal/operator"
)

type OrangeWebhookPayload struct {
	OrderID       string `json:"order_id"`
	TransactionID string `json:"transaction_id"`
	Status        string `json:"status"`
	Amount        int64  `json:"amount"`
	Currency      string `json:"currency"`
	PhoneNumber   string `json:"phone_number"`
	Message       string `json:"message"`
	Timestamp     string `json:"timestamp"`
}

type MoovWebhookPayload struct {
	Reference   string  `json:"reference"`
	ExternalID  string  `json:"external_id"`
	Status      string  `json:"status"`
	Amount      float64 `json:"amount"`
	MSISDN      string  `json:"msisdn"`
	Description string  `json:"description"`
	CreatedAt   string  `json:"created_at"`
}

type NormalizedEvent struct {
	Operator     model.OperatorName
	TxReference  string
	OperatorTxID string
	EventKind    EventKind
	Amount       int64
	RawPayload   []byte
}

type EventKind string

const (
	EventDebitConfirmed  EventKind = "debit_confirmed"
	EventDebitFailed     EventKind = "debit_failed"
	EventCreditConfirmed EventKind = "credit_confirmed"
	EventCreditFailed    EventKind = "credit_failed"
)

type Handler struct {
	ledger       *ledger.Service
	orangeConn   operator.IOperatorConnector
	moovConn     operator.IOperatorConnector
	notifier     *notify.Service
	orangeSecret string
	moovSecret   string
	logger       *slog.Logger
}

func NewHandler(
	l *ledger.Service,
	orange operator.IOperatorConnector,
	moov operator.IOperatorConnector,
	notifier *notify.Service,
	orangeSecret, moovSecret string,
) *Handler {
	return &Handler{
		ledger:       l,
		orangeConn:   orange,
		moovConn:     moov,
		notifier:     notifier,
		orangeSecret: orangeSecret,
		moovSecret:   moovSecret,
		logger:       slog.Default().With("component", "webhook"),
	}
}

func (h *Handler) HandleOrange(c *fiber.Ctx) error {
	body := c.Body()

	sig := c.Get("X-Orange-Signature")
	if !h.verifyHMAC(body, sig, h.orangeSecret) {
		h.logger.Warn("webhook orange - signature invalide",
			"sig_received", sig,
			"ip", c.IP(),
		)
		return c.SendStatus(fiber.StatusUnauthorized)
	}

	var payload OrangeWebhookPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "payload invalide"})
	}

	event, err := h.normalizeOrange(payload, body)
	if err != nil {
		h.logger.Error("webhook orange - normalisation", "err", err, "order_id", payload.OrderID)
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	go h.processEvent(context.Background(), event)

	return c.JSON(fiber.Map{"status": "received"})
}

func (h *Handler) HandleMoov(c *fiber.Ctx) error {
	body := c.Body()

	authHeader := c.Get("Authorization")
	expectedBearer := "Bearer " + h.moovSecret
	if authHeader != expectedBearer {
		h.logger.Warn("webhook moov - auth invalide", "ip", c.IP())
		return c.SendStatus(fiber.StatusUnauthorized)
	}

	var payload MoovWebhookPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "payload invalide"})
	}

	event, err := h.normalizeMoov(payload, body)
	if err != nil {
		h.logger.Error("webhook moov - normalisation", "err", err, "reference", payload.Reference)
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	go h.processEvent(context.Background(), event)

	return c.JSON(fiber.Map{"status": "received"})
}

func (h *Handler) processEvent(ctx context.Context, event *NormalizedEvent) {
	log := h.logger.With(
		"tx_ref", event.TxReference,
		"operator", event.Operator,
		"kind", event.EventKind,
	)

	webhookID, err := h.ledger.SaveWebhook(ctx, event.Operator, event.OperatorTxID, event.RawPayload)
	if err != nil {
		log.Error("impossible de sauvegarder le webhook", "err", err)
		return
	}

	tx, err := h.ledger.GetByReference(ctx, event.TxReference)
	if err != nil {
		log.Error("transaction introuvable", "ref", event.TxReference)
		h.ledger.MarkWebhookError(ctx, webhookID, "transaction introuvable: "+event.TxReference)
		return
	}

	if h.isAlreadyProcessed(tx, event) {
		log.Info("webhook deja traite - ignore", "tx_status", tx.Status)
		h.ledger.MarkWebhookProcessed(ctx, webhookID, tx.ID)
		return
	}

	if !h.isValidTransition(tx.Status, event.EventKind) {
		log.Warn("transition de statut invalide",
			"current_status", tx.Status,
			"event_kind", event.EventKind,
		)
		h.ledger.MarkWebhookError(ctx, webhookID, fmt.Sprintf(
			"transition invalide: %s -> %s", tx.Status, event.EventKind,
		))
		return
	}

	var processingErr error
	switch event.EventKind {

	case EventDebitConfirmed:
		processingErr = h.onDebitConfirmed(ctx, tx, event)

	case EventDebitFailed:
		processingErr = h.onDebitFailed(ctx, tx, event)

	case EventCreditConfirmed:
		processingErr = h.onCreditConfirmed(ctx, tx, event)

	case EventCreditFailed:
		processingErr = h.onCreditFailed(ctx, tx, event)
	}

	if processingErr != nil {
		log.Error("erreur traitement evenement", "err", processingErr)
		h.ledger.MarkWebhookError(ctx, webhookID, processingErr.Error())
		return
	}

	h.ledger.MarkWebhookProcessed(ctx, webhookID, tx.ID)
	log.Info("webhook traite avec succes")
}

func (h *Handler) onDebitConfirmed(ctx context.Context, tx *model.Transaction, event *NormalizedEvent) error {
	if err := h.ledger.MarkDebited(ctx, tx.ID, event.OperatorTxID); err != nil {
		return fmt.Errorf("MarkDebited: %w", err)
	}

	h.ledger.AddEvent(ctx, tx.ID, "debit_confirmed", event.Operator, event.OperatorTxID, event.RawPayload)

	floatResult, err := h.ledger.DebitFloat(ctx, tx.TargetOperator, tx.Amount, tx.ID)
	if err != nil || !floatResult.Success {
		h.logger.Error("float insuffisant apres debit confirme - remboursement requis",
			"tx_id", tx.ID,
			"target_operator", tx.TargetOperator,
			"amount", tx.Amount,
		)
		return h.initiateRefund(ctx, tx, "float cible insuffisant")
	}

	targetConn := h.resolveConnector(tx.TargetOperator)
	creditCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	creditResp, err := targetConn.Credit(creditCtx, operator.CreditRequest{
		Phone:     tx.TargetPhone,
		Amount:    tx.Amount,
		Reference: tx.Reference,
		Note:      "Transfert Inter-Money",
	})

	if err != nil {
		h.ledger.AddEvent(ctx, tx.ID, "credit_failed", tx.TargetOperator, "", event.RawPayload)
		return h.initiateRefund(ctx, tx, "credit echoue: "+err.Error())
	}

	if creditResp.Status == "SUCCESS" {
		return h.onCreditConfirmedDirect(ctx, tx, creditResp.OperatorTxID)
	}

	h.ledger.AddEvent(ctx, tx.ID, "credit_sent", tx.TargetOperator, creditResp.OperatorTxID, nil)
	h.logger.Info("credit envoye - attente confirmation webhook",
		"tx_ref", tx.Reference,
		"moov_tx_id", creditResp.OperatorTxID,
	)
	return nil
}

func (h *Handler) onDebitFailed(ctx context.Context, tx *model.Transaction, event *NormalizedEvent) error {
	reason := "debit Orange echoue"

	if err := h.ledger.MarkFailed(ctx, tx.ID, reason); err != nil {
		return fmt.Errorf("MarkFailed: %w", err)
	}

	h.ledger.AddEvent(ctx, tx.ID, "debit_failed", event.Operator, event.OperatorTxID, event.RawPayload)

	h.notifier.SendSMS(tx.SourcePhone, fmt.Sprintf(
		"Transfert %s XOF echoue. Votre compte n'a pas ete debite. Ref: %s",
		formatAmount(tx.Amount), tx.Reference,
	))

	return nil
}

func (h *Handler) onCreditConfirmed(ctx context.Context, tx *model.Transaction, event *NormalizedEvent) error {
	return h.onCreditConfirmedDirect(ctx, tx, event.OperatorTxID)
}

func (h *Handler) onCreditConfirmedDirect(ctx context.Context, tx *model.Transaction, moovTxID string) error {
	if err := h.ledger.MarkSuccess(ctx, tx.ID, moovTxID); err != nil {
		return fmt.Errorf("MarkSuccess: %w", err)
	}

	h.ledger.AddEvent(ctx, tx.ID, "credit_confirmed", tx.TargetOperator, moovTxID, nil)

	h.notifier.SendSMS(tx.SourcePhone, fmt.Sprintf(
		"Transfert de %s XOF vers %s confirme. Ref: %s",
		formatAmount(tx.Amount), maskPhone(tx.TargetPhone), tx.Reference,
	))
	h.notifier.SendSMS(tx.TargetPhone, fmt.Sprintf(
		"Vous avez recu %s XOF via Inter-Money. Ref: %s",
		formatAmount(tx.Amount), tx.Reference,
	))

	h.logger.Info("transaction completee avec succes",
		"tx_ref", tx.Reference,
		"amount", tx.Amount,
		"source", tx.SourceOperator,
		"target", tx.TargetOperator,
	)
	return nil
}

func (h *Handler) onCreditFailed(ctx context.Context, tx *model.Transaction, event *NormalizedEvent) error {
	h.ledger.AddEvent(ctx, tx.ID, "credit_failed", event.Operator, event.OperatorTxID, event.RawPayload)
	return h.initiateRefund(ctx, tx, "credit Moov echoue")
}

func (h *Handler) initiateRefund(ctx context.Context, tx *model.Transaction, reason string) error {
	h.logger.Warn("remboursement initie",
		"tx_ref", tx.Reference,
		"reason", reason,
		"amount", tx.Amount,
	)

	if err := h.ledger.MarkRefunding(ctx, tx.ID, reason); err != nil {
		return fmt.Errorf("MarkRefunding: %w", err)
	}

	h.ledger.AddEvent(ctx, tx.ID, "refund_initiated", tx.SourceOperator, "", nil)

	sourceConn := h.resolveConnector(tx.SourceOperator)
	refundCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	refundRef := "REFUND-" + tx.Reference
	_, err := sourceConn.Credit(refundCtx, operator.CreditRequest{
		Phone:     tx.SourcePhone,
		Amount:    tx.TotalDebited,
		Reference: refundRef,
		Note:      "Remboursement Inter-Money - " + reason,
	})

	if err != nil {
		h.logger.Error("REMBOURSEMENT ECHOUE - INTERVENTION MANUELLE REQUISE",
			"tx_ref", tx.Reference,
			"amount", tx.TotalDebited,
			"source_phone", tx.SourcePhone,
			"err", err,
		)
		h.notifier.AlertAdmin(fmt.Sprintf(
			"CRITIQUE: remboursement echoue pour %s - %d XOF vers %s",
			tx.Reference, tx.TotalDebited, tx.SourcePhone,
		))
		return fmt.Errorf("remboursement echoue: %w", err)
	}

	h.ledger.MarkRefunded(ctx, tx.ID)
	h.ledger.AddEvent(ctx, tx.ID, "refunded", tx.SourceOperator, refundRef, nil)

	h.ledger.CreditFloat(ctx, tx.SourceOperator, tx.Amount, tx.ID)

	h.notifier.SendSMS(tx.SourcePhone, fmt.Sprintf(
		"Votre transfert de %s XOF a echoue. Remboursement de %s XOF effectue. Ref: %s",
		formatAmount(tx.Amount), formatAmount(tx.TotalDebited), tx.Reference,
	))

	return nil
}

func (h *Handler) normalizeOrange(p OrangeWebhookPayload, raw []byte) (*NormalizedEvent, error) {
	if p.OrderID == "" {
		return nil, fmt.Errorf("order_id manquant")
	}

	var kind EventKind
	switch p.Status {
	case "SUCCESS":
		kind = EventDebitConfirmed
	case "FAILED", "CANCELLED":
		kind = EventDebitFailed
	default:
		return nil, fmt.Errorf("statut Orange inconnu: %s", p.Status)
	}

	return &NormalizedEvent{
		Operator:     model.OperatorOrange,
		TxReference:  p.OrderID,
		OperatorTxID: p.TransactionID,
		EventKind:    kind,
		Amount:       p.Amount,
		RawPayload:   raw,
	}, nil
}

func (h *Handler) normalizeMoov(p MoovWebhookPayload, raw []byte) (*NormalizedEvent, error) {
	if p.Reference == "" {
		return nil, fmt.Errorf("reference manquante")
	}

	var kind EventKind
	switch p.Status {
	case "SUCCESSFUL":
		kind = EventCreditConfirmed
	case "FAILED":
		kind = EventCreditFailed
	case "PENDING":
		return &NormalizedEvent{
			Operator:     model.OperatorMoov,
			TxReference:  p.Reference,
			OperatorTxID: p.ExternalID,
			EventKind:    "pending",
			Amount:       int64(p.Amount),
			RawPayload:   raw,
		}, nil
	default:
		return nil, fmt.Errorf("statut Moov inconnu: %s", p.Status)
	}

	return &NormalizedEvent{
		Operator:     model.OperatorMoov,
		TxReference:  p.Reference,
		OperatorTxID: p.ExternalID,
		EventKind:    kind,
		Amount:       int64(p.Amount),
		RawPayload:   raw,
	}, nil
}

func (h *Handler) verifyHMAC(body []byte, receivedSig, secret string) bool {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(receivedSig))
}

func (h *Handler) resolveConnector(op model.OperatorName) operator.IOperatorConnector {
	switch op {
	case model.OperatorOrange:
		return h.orangeConn
	case model.OperatorMoov:
		return h.moovConn
	default:
		panic("operateur non supporte: " + op)
	}
}

func (h *Handler) isAlreadyProcessed(tx *model.Transaction, event *NormalizedEvent) bool {
	switch event.EventKind {
	case EventDebitConfirmed:
		return tx.Status != model.TxStatusPending
	case EventDebitFailed:
		return tx.Status == model.TxStatusFailed || tx.Status.IsTerminal()
	case EventCreditConfirmed:
		return tx.Status == model.TxStatusSuccess
	case EventCreditFailed:
		return tx.Status == model.TxStatusRefunding || tx.Status == model.TxStatusRefunded
	default:
		return true
	}
}

func (h *Handler) isValidTransition(current model.TxStatus, event EventKind) bool {
	switch event {
	case EventDebitConfirmed:
		return current == model.TxStatusPending
	case EventDebitFailed:
		return current == model.TxStatusPending
	case EventCreditConfirmed:
		return current == model.TxStatusDebited
	case EventCreditFailed:
		return current == model.TxStatusDebited
	default:
		return false
	}
}

func formatAmount(amount int64) string {
	return fmt.Sprintf("%d", amount)
}

func maskPhone(phone string) string {
	if len(phone) < 8 {
		return "***"
	}
	return phone[:4] + "****" + phone[len(phone)-2:]
}
