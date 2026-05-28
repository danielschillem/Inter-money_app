package notify

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Service struct {
	smsAPIKey    string
	smsSenderID  string
	adminPhone   string
	slackWebhook string
	httpClient   *http.Client
	logger       *slog.Logger
}

func New(smsAPIKey, smsSenderID, adminPhone, slackWebhook string) *Service {
	return &Service{
		smsAPIKey:    smsAPIKey,
		smsSenderID:  smsSenderID,
		adminPhone:   adminPhone,
		slackWebhook: slackWebhook,
		httpClient:   &http.Client{Timeout: 8 * time.Second},
		logger:       slog.Default().With("component", "notify"),
	}
}

func (s *Service) SendSMS(phone, message string) {
	go func() {
		if err := s.sendSMS(phone, message); err != nil {
			s.logger.Warn("SMS echoue",
				"phone", maskPhone(phone),
				"err", err,
			)
		}
	}()
}

func (s *Service) sendSMS(phone, message string) error {
	endpoint := "https://api.africastalking.com/version1/messaging"

	data := url.Values{}
	data.Set("username", "intermoney")
	data.Set("to", phone)
	data.Set("message", message)
	data.Set("from", s.smsSenderID)

	req, err := http.NewRequest("POST", endpoint, strings.NewReader(data.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("apiKey", s.smsAPIKey)
	req.Header.Set("Accept", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != 201 {
		return fmt.Errorf("Africa's Talking: status %d", resp.StatusCode)
	}
	return nil
}

func (s *Service) AlertAdmin(message string) {
	go func() {
		s.sendSMS(s.adminPhone, "[ALERTE] "+message)
		if s.slackWebhook != "" {
			s.sendSlack(message, "#ffaa00")
		}
	}()
}

func (s *Service) AlertCritical(message string) {
	go func() {
		s.sendSMS(s.adminPhone, "[CRITIQUE] "+message)
		if s.slackWebhook != "" {
			s.sendSlack("@channel "+message, "#ff0000")
		}
		slog.Error("ALERTE CRITIQUE", "message", message)
	}()
}

func (s *Service) sendSlack(message, color string) error {
	payload := map[string]interface{}{
		"attachments": []map[string]interface{}{
			{
				"color":  color,
				"text":   message,
				"footer": "Inter-Money Monitor",
				"ts":     time.Now().Unix(),
			},
		},
	}
	body, _ := json.Marshal(payload)

	resp, err := s.httpClient.Post(s.slackWebhook, "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return nil
}

func maskPhone(phone string) string {
	if len(phone) < 8 {
		return "***"
	}
	return phone[:4] + "****" + phone[len(phone)-2:]
}
