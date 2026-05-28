package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/inter-money/internal/float"
	"github.com/inter-money/internal/ledger"
	"github.com/inter-money/internal/middleware"
	"github.com/inter-money/internal/model"
	"github.com/inter-money/internal/notify"
	"github.com/inter-money/internal/operator"
	"github.com/inter-money/internal/transfer"
	"github.com/inter-money/internal/webhook"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	db := ledger.ConnectPostgresMust(os.Getenv("DATABASE_URL"))
	redisClient := mustConnectRedis(os.Getenv("REDIS_URL"))

	floatRepo := floatRepository{db: db}

	notifier := notify.New(
		os.Getenv("SMS_API_KEY"),
		os.Getenv("SMS_SENDER_ID"),
		os.Getenv("ADMIN_PHONE"),
		os.Getenv("SLACK_WEBHOOK_URL"),
	)

	initialFloats := map[model.OperatorName]int64{
		model.OperatorOrange: 1_200_000,
		model.OperatorMoov:  800_000,
	}

	floatMonitor, err := float.New(&floatRepo, &redisCache{client: redisClient}, notifier, initialFloats)
	if err != nil {
		slog.Error("impossible d'initialiser le FloatMonitor", "err", err)
		os.Exit(1)
	}
	floatMonitor.Start()
	defer floatMonitor.Stop()

	orangeConn := operator.NewOrangeConnector(
		os.Getenv("ORANGE_API_URL"),
		os.Getenv("ORANGE_CLIENT_ID"),
		os.Getenv("ORANGE_SECRET"),
	)
	moovConn := operator.NewMoovConnector(
		os.Getenv("MOOV_API_URL"),
		os.Getenv("MOOV_API_KEY"),
	)

	ledgerSvc := ledger.NewService(db)
	transferEngine := transfer.NewEngine(orangeConn, moovConn, ledgerSvc, floatMonitor, notifier)
	webhookHandler := webhook.NewHandler(ledgerSvc, orangeConn, moovConn, notifier,
		os.Getenv("ORANGE_WEBHOOK_SECRET"),
		os.Getenv("MOOV_WEBHOOK_SECRET"),
	)

	app := fiber.New(fiber.Config{
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Second,
	})

	app.Post("/webhooks/orange", webhookHandler.HandleOrange)
	app.Post("/webhooks/moov", webhookHandler.HandleMoov)

	api := app.Group("/api/v1", middleware.JWTAuth())
	api.Post("/transfers", middleware.RateLimitTransfer(), makeTransferHandler(transferEngine))

	admin := app.Group("/admin", middleware.AdminAuth())
	admin.Get("/float/status", func(c *fiber.Ctx) error {
		data, err := floatMonitor.StatusJSON()
		if err != nil {
			return c.Status(500).JSON(fiber.Map{"error": err.Error()})
		}
		c.Set("Content-Type", "application/json")
		return c.Send(data)
	})
	admin.Post("/float/topup", makeTopupHandler(floatMonitor))

	go func() {
		for evt := range floatMonitor.AlertCh {
			slog.Warn("alerte float recue",
				"operator", evt.Operator,
				"level", evt.Level,
				"balance", evt.Balance,
				"pct", evt.Pct,
			)
		}
	}()

	go func() {
		if err := app.Listen(":" + os.Getenv("PORT")); err != nil {
			slog.Error("serveur arrete", "err", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	slog.Info("arret gracieux en cours...")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	app.ShutdownWithContext(ctx)
}

func makeTransferHandler(engine *transfer.Engine) fiber.Handler {
	return func(c *fiber.Ctx) error {
		var req model.TransferRequest
		if err := c.BodyParser(&req); err != nil {
			return c.Status(400).JSON(fiber.Map{"error": "requete invalide"})
		}

		result, err := engine.Execute(c.Context(), req)
		if err != nil {
			return c.Status(500).JSON(fiber.Map{"error": "erreur interne"})
		}

		return c.JSON(result)
	}
}

func makeTopupHandler(monitor *float.Monitor) fiber.Handler {
	return func(c *fiber.Ctx) error {
		var body struct {
			Operator string `json:"operator"`
			Amount   int64  `json:"amount"`
			Note     string `json:"note"`
		}
		if err := c.BodyParser(&body); err != nil {
			return c.Status(400).JSON(fiber.Map{"error": "requete invalide"})
		}

		err := monitor.Topup(c.Context(), model.OperatorName(body.Operator), body.Amount, body.Note)
		if err != nil {
			return c.Status(500).JSON(fiber.Map{"error": err.Error()})
		}

		return c.JSON(fiber.Map{"status": "ok"})
	}
}

type floatRepository struct {
	db interface{}
}

func (r *floatRepository) GetAll(ctx context.Context) ([]model.FloatAccount, error) {
	return nil, nil
}

func (r *floatRepository) UpdateBalance(ctx context.Context, op model.OperatorName, newBalance int64, level model.AlertLevel) error {
	return nil
}

func (r *floatRepository) RecordEvent(ctx context.Context, op model.OperatorName, evtType model.FloatEventType, amount, before, after int64, txID *string) error {
	return nil
}

type redisCache struct {
	client interface{}
}

func (c *redisCache) Get(ctx context.Context, key string) (string, error) {
	return "", nil
}

func (c *redisCache) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	return nil
}

func (c *redisCache) Decrement(ctx context.Context, key string, delta int64) (int64, error) {
	return 0, nil
}

func (c *redisCache) Increment(ctx context.Context, key string, delta int64) (int64, error) {
	return 0, nil
}

func mustConnectRedis(url string) interface{} {
	return nil
}
