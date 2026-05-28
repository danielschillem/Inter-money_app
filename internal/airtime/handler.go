package airtime

import (
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/inter-money/internal/model"
)

type Handler struct {
	engine *Engine
}

func NewHandler(engine *Engine) *Handler {
	return &Handler{engine: engine}
}

type rechargeBody struct {
	SourcePhone    string `json:"source_phone"`
	SourceOperator string `json:"source_operator"`
	TargetPhone    string `json:"target_phone"`
	TargetNetwork  string `json:"target_network"`
	Amount         int64  `json:"amount"`
}

func (h *Handler) HandleRecharge(c *fiber.Ctx) error {
	var body rechargeBody

	if err := c.BodyParser(&body); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "corps de requete invalide"})
	}

	if body.SourcePhone == "" || body.TargetPhone == "" {
		return c.Status(400).JSON(fiber.Map{"error": "numeros source et cible requis"})
	}
	if body.Amount <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "montant invalide"})
	}

	userID := c.Locals("user_id")

	order := AirtimeOrder{
		SourcePhone:    body.SourcePhone,
		SourceOperator: model.OperatorName(body.SourceOperator),
		TargetPhone:    body.TargetPhone,
		TargetNetwork:  OperatorNetwork(body.TargetNetwork),
		Amount:         body.Amount,
		IPAddress:      c.IP(),
	}

	if uid, ok := userID.(uuid.UUID); ok {
		order.InitiatedBy = &uid
	}

	result, err := h.engine.Execute(c.Context(), order)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": "erreur interne"})
	}

	if result.Status == AirtimeFailed {
		return c.Status(422).JSON(fiber.Map{
			"status":  "failed",
			"message": result.Message,
		})
	}

	return c.Status(200).JSON(fiber.Map{
		"status":           "success",
		"order_id":         result.OrderID,
		"reference":        result.Reference,
		"target_phone":     result.TargetPhone,
		"target_network":   result.TargetNetwork,
		"amount_recharged": result.AmountRecharged,
		"commission":       result.Commission,
		"total_debited":    result.TotalDebited,
		"operator_ref":     result.OperatorRef,
		"message":          result.Message,
		"completed_at":     result.CompletedAt,
	})
}

func (h *Handler) HandleNetworks(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{
		"networks": []fiber.Map{
			{
				"id":       "orange",
				"name":     "Orange Burkina",
				"prefixes": []string{"70", "71", "72", "73", "74", "75", "76", "77"},
				"active":   true,
			},
			{
				"id":       "moov",
				"name":     "Moov Africa Burkina",
				"prefixes": []string{"60", "61", "62", "65", "66", "67"},
				"active":   true,
			},
			{
				"id":       "telecel",
				"name":     "Telecel Faso",
				"prefixes": []string{"78", "79"},
				"active":   true,
			},
		},
		"min_amount": AirtimeMinAmount,
		"max_amount": AirtimeMaxAmount,
	})
}

func (h *Handler) HandleGetOrder(c *fiber.Ctx) error {
	ref := c.Params("ref")
	if ref == "" {
		return c.Status(400).JSON(fiber.Map{"error": "reference requise"})
	}
	return c.Status(501).JSON(fiber.Map{"error": "not implemented"})
}

type NetworkInfo struct {
	Network  OperatorNetwork
	Name     string
	Prefixes []string
}

var burkinaPrefixes = []NetworkInfo{
	{
		Network:  NetworkOrange,
		Name:     "Orange Burkina",
		Prefixes: []string{"+22670", "+22671", "+22672", "+22673", "+22674", "+22675", "+22676", "+22677"},
	},
	{
		Network:  NetworkMoov,
		Name:     "Moov Africa Burkina",
		Prefixes: []string{"+22660", "+22661", "+22662", "+22665", "+22666", "+22667"},
	},
	{
		Network:  NetworkTelecel,
		Name:     "Telecel Faso",
		Prefixes: []string{"+22678", "+22679"},
	},
}

func DetectNetwork(phone string) *NetworkInfo {
	normalized := normalizePhone(phone)
	if normalized == "" {
		return nil
	}

	for _, info := range burkinaPrefixes {
		for _, prefix := range info.Prefixes {
			if strings.HasPrefix(normalized, prefix) {
				return &info
			}
		}
	}
	return nil
}

func normalizePhone(phone string) string {
	phone = strings.TrimSpace(phone)
	phone = strings.ReplaceAll(phone, " ", "")
	phone = strings.ReplaceAll(phone, "-", "")

	switch {
	case strings.HasPrefix(phone, "+226"):
		return phone
	case strings.HasPrefix(phone, "00226"):
		return "+" + phone[2:]
	case len(phone) == 8:
		return "+226" + phone
	default:
		return ""
	}
}
