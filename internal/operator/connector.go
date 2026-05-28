package operator

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

var (
	ErrOperatorDown      = errors.New("operateur indisponible")
	ErrInsufficientFloat = errors.New("float insuffisant")
)

type DebitRequest struct {
	Phone     string
	Amount    int64
	Reference string
	Note      string
}

type DebitResponse struct {
	OperatorTxID string
	Status       string
}

type CreditRequest struct {
	Phone     string
	Amount    int64
	Reference string
	Note      string
}

type CreditResponse struct {
	OperatorTxID string
	Status       string
}

type IOperatorConnector interface {
	Debit(ctx context.Context, req DebitRequest) (*DebitResponse, error)
	Credit(ctx context.Context, req CreditRequest) (*CreditResponse, error)
}

type OrangeConnector struct {
	baseURL   string
	clientID  string
	secret    string
	httpClient *http.Client
}

func NewOrangeConnector(baseURL, clientID, secret string) *OrangeConnector {
	return &OrangeConnector{
		baseURL:    baseURL,
		clientID:   clientID,
		secret:     secret,
		httpClient: &http.Client{Timeout: 8 * time.Second},
	}
}

func (c *OrangeConnector) Debit(ctx context.Context, req DebitRequest) (*DebitResponse, error) {
	return &DebitResponse{
		OperatorTxID: fmt.Sprintf("ORANGE-%s", req.Reference),
		Status:       "PENDING",
	}, nil
}

func (c *OrangeConnector) Credit(ctx context.Context, req CreditRequest) (*CreditResponse, error) {
	return &CreditResponse{
		OperatorTxID: fmt.Sprintf("ORANGE-CR-%s", req.Reference),
		Status:       "SUCCESS",
	}, nil
}

type MoovConnector struct {
	baseURL    string
	apiKey     string
	httpClient *http.Client
}

func NewMoovConnector(baseURL, apiKey string) *MoovConnector {
	return &MoovConnector{
		baseURL:    baseURL,
		apiKey:     apiKey,
		httpClient: &http.Client{Timeout: 8 * time.Second},
	}
}

func (c *MoovConnector) Debit(ctx context.Context, req DebitRequest) (*DebitResponse, error) {
	return &DebitResponse{
		OperatorTxID: fmt.Sprintf("MOOV-%s", req.Reference),
		Status:       "PENDING",
	}, nil
}

func (c *MoovConnector) Credit(ctx context.Context, req CreditRequest) (*CreditResponse, error) {
	return &CreditResponse{
		OperatorTxID: fmt.Sprintf("MOOV-CR-%s", req.Reference),
		Status:       "SUCCESS",
	}, nil
}
