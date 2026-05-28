package middleware

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

type Claims struct {
	UserID string `json:"user_id"`
	Phone  string `json:"phone"`
	Role   string `json:"role"`
	jwt.RegisteredClaims
}

func JWTAuth() fiber.Handler {
	secret := []byte(os.Getenv("JWT_SECRET"))

	return func(c *fiber.Ctx) error {
		tokenStr := extractToken(c)
		if tokenStr == "" {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "token manquant",
			})
		}

		claims, err := parseToken(tokenStr, secret)
		if err != nil {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "token invalide ou expire",
			})
		}

		userID, err := uuid.Parse(claims.UserID)
		if err != nil {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "user_id invalide",
			})
		}

		c.Locals("user_id", userID)
		c.Locals("phone", claims.Phone)
		c.Locals("role", claims.Role)

		return c.Next()
	}
}

func AdminAuth() fiber.Handler {
	secret := []byte(os.Getenv("JWT_SECRET"))

	return func(c *fiber.Ctx) error {
		tokenStr := extractToken(c)
		if tokenStr == "" {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "token admin manquant",
			})
		}

		claims, err := parseToken(tokenStr, secret)
		if err != nil {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "token invalide",
			})
		}

		if claims.Role != "admin" && claims.Role != "operator" {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
				"error": "acces reserve aux administrateurs",
			})
		}

		c.Locals("admin_id", claims.UserID)
		c.Locals("role", claims.Role)
		return c.Next()
	}
}

func GenerateToken(userID uuid.UUID, phone, role string) (string, error) {
	secret := []byte(os.Getenv("JWT_SECRET"))

	expiry := 24 * time.Hour
	if role == "admin" {
		expiry = 8 * time.Hour
	}

	claims := Claims{
		UserID: userID.String(),
		Phone:  phone,
		Role:   role,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(expiry)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			Issuer:    "inter-money.bf",
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(secret)
}

func extractToken(c *fiber.Ctx) string {
	auth := c.Get("Authorization")
	if auth == "" {
		return c.Query("token")
	}
	parts := strings.SplitN(auth, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "bearer") {
		return ""
	}
	return parts[1]
}

func parseToken(tokenStr string, secret []byte) (*Claims, error) {
	token, err := jwt.ParseWithClaims(tokenStr, &Claims{}, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("algorithme de signature inattendu")
		}
		return secret, nil
	})
	if err != nil {
		return nil, err
	}
	claims, ok := token.Claims.(*Claims)
	if !ok || !token.Valid {
		return nil, errors.New("claims invalides")
	}
	return claims, nil
}

type rateLimiter struct {
	mu      sync.Mutex
	buckets map[string]*bucket
}

type bucket struct {
	count   int
	resetAt time.Time
}

var globalLimiter = &rateLimiter{buckets: make(map[string]*bucket)}

func RateLimit(maxReq int, window time.Duration) fiber.Handler {
	return func(c *fiber.Ctx) error {
		key := fmt.Sprintf("ip:%s", c.IP())
		if !globalLimiter.allow(key, maxReq, window) {
			return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{
				"error": "trop de requetes - reessayez dans quelques secondes",
			})
		}
		return c.Next()
	}
}

func RateLimitTransfer() fiber.Handler {
	return func(c *fiber.Ctx) error {
		phone, ok := c.Locals("phone").(string)
		if !ok {
			return c.Next()
		}
		key := fmt.Sprintf("transfer:%s", phone)
		if !globalLimiter.allow(key, 5, time.Hour) {
			return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{
				"error": "limite de transferts atteinte (5 par heure)",
			})
		}
		return c.Next()
	}
}

func (r *rateLimiter) allow(key string, max int, window time.Duration) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	b, exists := r.buckets[key]
	now := time.Now()

	if !exists || now.After(b.resetAt) {
		r.buckets[key] = &bucket{count: 1, resetAt: now.Add(window)}
		return true
	}

	if b.count >= max {
		return false
	}
	b.count++
	return true
}
