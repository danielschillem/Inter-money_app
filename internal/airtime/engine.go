package airtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/inter-money/internal/model"
)

type OperatorNetwork string

const (
	NetworkOrange  OperatorNetwork = "orange"
	NetworkMoov    OperatorNetwork = "moov"
	NetworkTelecel OperatorNetwork = "telecel"
)

func AllNetworks() []OperatorNetwork {
	return []OperatorNetwork{NetworkOrange, NetworkMoov, NetworkTelecel}
}

type AirtimeStatus string

const (
	AirtimeSuccess AirtimeStatus = "success"
	AirtimeFailed  AirtimeStatus = "failed"
)

type AirtimeOrder struct {
	SourcePhone    string
	SourceOperator model.OperatorName
	TargetPhone    string
	TargetNetwork  OperatorNetwork
	Amount         int64
	InitiatedBy    *uuid.UUID
	IPAddress      string
}

func (o *AirtimeOrder) Commission() int64 {
	return 50 + (o.Amount / 100)
}

func (o *AirtimeOrder) TotalDebited() int64 {
	return o.Amount + o.Commission()
}

type AirtimeResult struct {
	Status          AirtimeStatus
	OrderID         uuid.UUID
	Reference       string
	TargetPhone     string
	TargetNetwork   OperatorNetwork
	AmountRecharged int64
	Commission      int64
	TotalDebited    int64
	OperatorRef     string
	Message         string
	CompletedAt     time.Time
}

const (
	AirtimeMinAmount int64 = 100
	AirtimeMaxAmount int64 = 50_000
	AirtimeTimeout         = 10 * time.Second
)

type IAirtimeConnector interface {
	Recharge(ctx context.Context, req RechargeRequest) (*RechargeResponse, error)
	CheckNumber(ctx context.Context, phone string) (bool, error)
	Network() OperatorNetwork
}

type RechargeRequest struct {
	Phone     string
	Amount    int64
	Reference string
}

type RechargeResponse struct {
	OperatorRef string
	Status      string
	Message     string
}

var (
	ErrAirtimeOperatorDown   = errors.New("reseau de recharge indisponible")
	ErrAirtimeInvalidNumber  = errors.New("numero invalide pour ce reseau")
	ErrAirtimeAmountRejected = errors.New("montant refuse par l'operateur")
	ErrAirtimeDuplicate      = errors.New("recharge deja traitee")
)

type OrangeAirtimeConnector struct {
	baseURL    string
	partnerID  string
	apiKey     string
	httpClient *http.Client
}

func NewOrangeAirtimeConnector(baseURL, partnerID, apiKey string) *OrangeAirtimeConnector {
	return &OrangeAirtimeConnector{
		baseURL:    baseURL,
		partnerID:  partnerID,
		apiKey:     apiKey,
		httpClient: &http.Client{Timeout: AirtimeTimeout},
	}
}

func (c *OrangeAirtimeConnector) Network() OperatorNetwork { return NetworkOrange }

func (c *OrangeAirtimeConnector) CheckNumber(ctx context.Context, phone string) (bool, error) {
	return strings.HasPrefix(phone, "+22670") ||
		strings.HasPrefix(phone, "+22671") ||
		strings.HasPrefix(phone, "+22672") ||
		strings.HasPrefix(phone, "+22673") ||
		strings.HasPrefix(phone, "+22674") ||
		strings.HasPrefix(phone, "+22675") ||
		strings.HasPrefix(phone, "+22676") ||
		strings.HasPrefix(phone, "+22677"), nil
}

func (c *OrangeAirtimeConnector) Recharge(ctx context.Context, req RechargeRequest) (*RechargeResponse, error) {
	endpoint := fmt.Sprintf("%s/airtime/topup", c.baseURL)

	payload := fmt.Sprintf(`{
		"partner_id": "%s",
		"msisdn": "%s",
		"amount": %d,
		"reference": "%s",
		"currency": "XOF"
	}`, c.partnerID, req.Phone, req.Amount, req.Reference)

	httpReq, err := http.NewRequestWithContext(ctx, "POST", endpoint,
		strings.NewReader(payload))
	if err != nil {
		return nil, ErrAirtimeOperatorDown
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
	httpReq.Header.Set("X-Partner-ID", c.partnerID)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, ErrAirtimeOperatorDown
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case 200, 201:
		return &RechargeResponse{
			OperatorRef: fmt.Sprintf("ORANGE-AIR-%s", req.Reference),
			Status:      "SUCCESS",
		}, nil
	case 400:
		return nil, ErrAirtimeInvalidNumber
	case 409:
		return nil, ErrAirtimeDuplicate
	default:
		return nil, ErrAirtimeOperatorDown
	}
}

type MoovAirtimeConnector struct {
	baseURL    string
	apiKey     string
	httpClient *http.Client
}

func NewMoovAirtimeConnector(baseURL, apiKey string) *MoovAirtimeConnector {
	return &MoovAirtimeConnector{
		baseURL:    baseURL,
		apiKey:     apiKey,
		httpClient: &http.Client{Timeout: AirtimeTimeout},
	}
}

func (c *MoovAirtimeConnector) Network() OperatorNetwork { return NetworkMoov }

func (c *MoovAirtimeConnector) CheckNumber(ctx context.Context, phone string) (bool, error) {
	return strings.HasPrefix(phone, "+22660") ||
		strings.HasPrefix(phone, "+22661") ||
		strings.HasPrefix(phone, "+22662") ||
		strings.HasPrefix(phone, "+22665") ||
		strings.HasPrefix(phone, "+22666") ||
		strings.HasPrefix(phone, "+22667"), nil
}

func (c *MoovAirtimeConnector) Recharge(ctx context.Context, req RechargeRequest) (*RechargeResponse, error) {
	endpoint := fmt.Sprintf("%s/api/recharge", c.baseURL)

	payload := fmt.Sprintf(`{
		"phone_number": "%s",
		"amount": %d,
		"external_ref": "%s",
		"product_type": "airtime"
	}`, req.Phone, req.Amount, req.Reference)

	httpReq, err := http.NewRequestWithContext(ctx, "POST", endpoint,
		strings.NewReader(payload))
	if err != nil {
		return nil, ErrAirtimeOperatorDown
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, ErrAirtimeOperatorDown
	}
	defer resp.Body.Close()

	if resp.StatusCode == 200 {
		return &RechargeResponse{
			OperatorRef: fmt.Sprintf("MOOV-AIR-%s", req.Reference),
			Status:      "SUCCESS",
		}, nil
	}
	return nil, ErrAirtimeOperatorDown
}

type TelecelAirtimeConnector struct {
	baseURL    string
	username   string
	password   string
	httpClient *http.Client
}

func NewTelecelAirtimeConnector(baseURL, username, password string) *TelecelAirtimeConnector {
	return &TelecelAirtimeConnector{
		baseURL:    baseURL,
		username:   username,
		password:   password,
		httpClient: &http.Client{Timeout: AirtimeTimeout},
	}
}

func (c *TelecelAirtimeConnector) Network() OperatorNetwork { return NetworkTelecel }

func (c *TelecelAirtimeConnector) CheckNumber(ctx context.Context, phone string) (bool, error) {
	return strings.HasPrefix(phone, "+22678") ||
		strings.HasPrefix(phone, "+22679"), nil
}

func (c *TelecelAirtimeConnector) Recharge(ctx context.Context, req RechargeRequest) (*RechargeResponse, error) {
	endpoint := fmt.Sprintf("%s/topup/airtime", c.baseURL)

	payload := fmt.Sprintf(`{
		"subscriber": "%s",
		"amount": %d,
		"transaction_id": "%s"
	}`, req.Phone, req.Amount, req.Reference)

	httpReq, err := http.NewRequestWithContext(ctx, "POST", endpoint,
		strings.NewReader(payload))
	if err != nil {
		return nil, ErrAirtimeOperatorDown
	}
	httpReq.SetBasicAuth(c.username, c.password)
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, ErrAirtimeOperatorDown
	}
	defer resp.Body.Close()

	if resp.StatusCode == 200 {
		return &RechargeResponse{
			OperatorRef: fmt.Sprintf("TELECEL-AIR-%s", req.Reference),
			Status:      "SUCCESS",
		}, nil
	}
	return nil, ErrAirtimeOperatorDown
}

type Engine struct {
	connectors map[OperatorNetwork]IAirtimeConnector
	walletSvc  IWalletService
	ledger     IAirtimeLedger
	notifier   IAirtimeNotifier
	logger     *slog.Logger
}

type IWalletService interface {
	Debit(ctx context.Context, phone string, op model.OperatorName, amount int64, ref string) (string, error)
	Credit(ctx context.Context, phone string, op model.OperatorName, amount int64, ref string) error
}

type IAirtimeLedger interface {
	Create(ctx context.Context, order AirtimeOrder, commission int64) (uuid.UUID, string, error)
	MarkSuccess(ctx context.Context, id uuid.UUID, operatorRef string) error
	MarkFailed(ctx context.Context, id uuid.UUID, reason string) error
}

type IAirtimeNotifier interface {
	SendSMS(phone, message string)
}

func NewEngine(
	connectors []IAirtimeConnector,
	wallet IWalletService,
	ledger IAirtimeLedger,
	notifier IAirtimeNotifier,
) *Engine {
	connMap := make(map[OperatorNetwork]IAirtimeConnector)
	for _, c := range connectors {
		connMap[c.Network()] = c
	}
	return &Engine{
		connectors: connMap,
		walletSvc:  wallet,
		ledger:     ledger,
		notifier:   notifier,
		logger:     slog.Default().With("component", "airtime-engine"),
	}
}

func (e *Engine) Execute(ctx context.Context, order AirtimeOrder) (*AirtimeResult, error) {
	if order.Amount < AirtimeMinAmount || order.Amount > AirtimeMaxAmount {
		return &AirtimeResult{
			Status:  AirtimeFailed,
			Message: fmt.Sprintf("Montant invalide. Min: %d XOF, Max: %d XOF", AirtimeMinAmount, AirtimeMaxAmount),
		}, nil
	}

	connector, ok := e.connectors[order.TargetNetwork]
	if !ok {
		return &AirtimeResult{
			Status:  AirtimeFailed,
			Message: fmt.Sprintf("Reseau %s non supporte", order.TargetNetwork),
		}, nil
	}

	validNumber, err := connector.CheckNumber(ctx, order.TargetPhone)
	if err != nil || !validNumber {
		return &AirtimeResult{
			Status:  AirtimeFailed,
			Message: fmt.Sprintf("Le numero %s n'est pas un numero %s valide", order.TargetPhone, order.TargetNetwork),
		}, nil
	}

	commission := order.Commission()
	orderID, ref, err := e.ledger.Create(ctx, order, commission)
	if err != nil {
		return nil, fmt.Errorf("ledger.Create: %w", err)
	}

	total := order.TotalDebited()

	walletRef := "AIR-" + ref
	_, err = e.walletSvc.Debit(ctx, order.SourcePhone, order.SourceOperator, total, walletRef)
	if err != nil {
		e.ledger.MarkFailed(ctx, orderID, "debit wallet echoue: "+err.Error())
		return &AirtimeResult{
			Status:  AirtimeFailed,
			Message: "Solde insuffisant ou reseau source indisponible.",
		}, nil
	}

	rechargeCtx, cancel := context.WithTimeout(ctx, AirtimeTimeout)
	defer cancel()

	rechargeResp, err := connector.Recharge(rechargeCtx, RechargeRequest{
		Phone:     order.TargetPhone,
		Amount:    order.Amount,
		Reference: ref,
	})

	if err != nil {
		e.logger.Warn("recharge echouee - remboursement immediat",
			"order_id", orderID,
			"network", order.TargetNetwork,
			"err", err,
		)

		refundErr := e.walletSvc.Credit(ctx, order.SourcePhone, order.SourceOperator, total, "REFUND-"+ref)
		if refundErr != nil {
			e.logger.Error("REMBOURSEMENT AIRTIME ECHOUE - INTERVENTION MANUELLE",
				"order_id", orderID,
				"amount", total,
				"phone", order.SourcePhone,
				"err", refundErr,
			)
			e.ledger.MarkFailed(ctx, orderID, "recharge + remboursement echoues - manuel requis")
			return &AirtimeResult{
				Status:  AirtimeFailed,
				Message: "Erreur technique. Notre equipe vous contactera sous 24h.",
			}, nil
		}

		e.ledger.MarkFailed(ctx, orderID, userMessageForAirtimeError(err))
		return &AirtimeResult{
			Status:  AirtimeFailed,
			Message: "Recharge impossible. Votre solde a ete restitue.",
		}, nil
	}

	e.ledger.MarkSuccess(ctx, orderID, rechargeResp.OperatorRef)

	e.notifier.SendSMS(order.SourcePhone, fmt.Sprintf(
		"Recharge de %d XOF effectuee vers %s (%s). Commission: %d XOF. Ref: %s",
		order.Amount, maskPhone(order.TargetPhone), order.TargetNetwork, commission, ref,
	))

	if order.TargetPhone != order.SourcePhone {
		e.notifier.SendSMS(order.TargetPhone, fmt.Sprintf(
			"Vous avez recu %d XOF de credit %s via Inter-Money.",
			order.Amount, order.TargetNetwork,
		))
	}

	e.logger.Info("recharge airtime reussie",
		"order_id", orderID,
		"network", order.TargetNetwork,
		"amount", order.Amount,
		"commission", commission,
		"operator_ref", rechargeResp.OperatorRef,
	)

	return &AirtimeResult{
		Status:          AirtimeSuccess,
		OrderID:         orderID,
		Reference:       ref,
		TargetPhone:     order.TargetPhone,
		TargetNetwork:   order.TargetNetwork,
		AmountRecharged: order.Amount,
		Commission:      commission,
		TotalDebited:    total,
		OperatorRef:     rechargeResp.OperatorRef,
		Message:         fmt.Sprintf("Recharge de %d XOF effectuee avec succes.", order.Amount),
		CompletedAt:     time.Now(),
	}, nil
}

func (e *Engine) SupportedNetworks() []OperatorNetwork {
	networks := make([]OperatorNetwork, 0, len(e.connectors))
	for n := range e.connectors {
		networks = append(networks, n)
	}
	return networks
}

func userMessageForAirtimeError(err error) string {
	switch {
	case errors.Is(err, ErrAirtimeOperatorDown):
		return "Reseau momentanement indisponible."
	case errors.Is(err, ErrAirtimeInvalidNumber):
		return "Numero beneficiaire invalide."
	case errors.Is(err, ErrAirtimeDuplicate):
		return "Cette recharge a deja ete traitee."
	default:
		return "Recharge impossible. Reessayez."
	}
}

func maskPhone(phone string) string {
	if len(phone) < 8 {
		return "***"
	}
	return phone[:4] + "****" + phone[len(phone)-2:]
}
