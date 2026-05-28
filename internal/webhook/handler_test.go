package webhook

import (
	"testing"

	"github.com/inter-money/internal/model"
)

type transitionTest struct {
	name        string
	fromStatus  model.TxStatus
	event       EventKind
	shouldAllow bool
}

var validTransitions = []transitionTest{
	{"pending -> debit_confirmed", model.TxStatusPending, EventDebitConfirmed, true},
	{"pending -> debit_failed", model.TxStatusPending, EventDebitFailed, true},
	{"debited -> credit_confirmed", model.TxStatusDebited, EventCreditConfirmed, true},
	{"debited -> credit_failed", model.TxStatusDebited, EventCreditFailed, true},
	{"success -> credit_confirmed (doublon)", model.TxStatusSuccess, EventCreditConfirmed, false},
	{"failed -> debit_failed (doublon)", model.TxStatusFailed, EventDebitFailed, false},
	{"refunded -> credit_failed (doublon)", model.TxStatusRefunded, EventCreditFailed, false},
	{"pending -> credit_confirmed", model.TxStatusPending, EventCreditConfirmed, false},
	{"success -> debit_confirmed", model.TxStatusSuccess, EventDebitConfirmed, false},
	{"refunding -> debit_confirmed", model.TxStatusRefunding, EventDebitConfirmed, false},
}

func TestTransitions(t *testing.T) {
	h := &Handler{}
	for _, tc := range validTransitions {
		t.Run(tc.name, func(t *testing.T) {
			got := h.isValidTransition(tc.fromStatus, tc.event)
			if got != tc.shouldAllow {
				t.Errorf("isValidTransition(%s, %s) = %v, want %v",
					tc.fromStatus, tc.event, got, tc.shouldAllow)
			}
		})
	}
}
