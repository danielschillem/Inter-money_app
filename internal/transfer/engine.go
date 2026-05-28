package transfer

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/inter-money/internal/float"
	"github.com/inter-money/internal/ledger"
	"github.com/inter-money/internal/model"
	"github.com/inter-money/internal/notify"
	"github.com/inter-money/internal/operator"
)

type Engine struct {
	orangeConn   operator.IOperatorConnector
	moovConn     operator.IOperatorConnector
	ledger       *ledger.Service
	floatMonitor *float.Monitor
	notifier     *notify.Service
}

func NewEngine(
	orange operator.IOperatorConnector,
	moov operator.IOperatorConnector,
	l *ledger.Service,
	fm *float.Monitor,
	n *notify.Service,
) *Engine {
	return &Engine{
		orangeConn:   orange,
		moovConn:     moov,
		ledger:       l,
		floatMonitor: fm,
		notifier:     n,
	}
}

func (e *Engine) Execute(ctx context.Context, req model.TransferRequest) (*model.TransferResult, error) {
	canCredit, reason := e.floatMonitor.CanCredit(req.TargetOperator, req.Amount)
	if !canCredit {
		return &model.TransferResult{
			Status:  model.TxStatusFailed,
			Message: "Service momentanement indisponible. " + reason,
		}, nil
	}

	if err := e.checkKYCLimits(ctx, req); err != nil {
		return &model.TransferResult{
			Status:  model.TxStatusFailed,
			Message: err.Error(),
		}, nil
	}

	fee := req.CalculateFee()

	txID, ref, err := e.ledger.CreatePending(ctx, req, fee)
	if err != nil {
		return nil, fmt.Errorf("CreatePending: %w", err)
	}

	sourceConn := e.resolveConnector(req.SourceOperator)
	debitCtx, cancelDebit := context.WithTimeout(ctx, model.OperatorTimeoutSeconds*time.Second)
	defer cancelDebit()

	debitResp, err := sourceConn.Debit(debitCtx, operator.DebitRequest{
		Phone:     req.SourcePhone,
		Amount:    req.Amount + fee,
		Reference: ref,
		Note:      "Transfert Inter-Money vers " + string(req.TargetOperator),
	})
	if err != nil {
		e.ledger.MarkFailed(ctx, txID, userMessageForError(err))
		return &model.TransferResult{
			Status:    model.TxStatusFailed,
			Message:   userMessageForError(err),
			TxID:      txID,
			Reference: ref,
		}, nil
	}

	e.ledger.MarkDebitInitiated(ctx, txID, debitResp.OperatorTxID)

	return &model.TransferResult{
		Status:    model.TxStatusPending,
		TxID:      txID,
		Reference: ref,
		Message:   "Transfert initie. Confirmation en cours.",
	}, nil
}

func (e *Engine) checkKYCLimits(ctx context.Context, req model.TransferRequest) error {
	if req.Amount > model.BCEAOMaxTxAmount {
		return fmt.Errorf("montant depasse le plafond autorise de %d XOF", model.BCEAOMaxTxAmount)
	}
	return nil
}

func (e *Engine) resolveConnector(op model.OperatorName) operator.IOperatorConnector {
	switch op {
	case model.OperatorOrange:
		return e.orangeConn
	case model.OperatorMoov:
		return e.moovConn
	default:
		panic("operateur non supporte: " + op)
	}
}

func userMessageForError(err error) string {
	switch {
	case errors.Is(err, operator.ErrOperatorDown):
		return "Reseau momentanement indisponible. Reessayez dans quelques minutes."
	case errors.Is(err, operator.ErrInsufficientFloat):
		return "Service momentanement limite. Reessayez dans quelques minutes."
	default:
		return "Transfert impossible. Verifiez les informations et reessayez."
	}
}
