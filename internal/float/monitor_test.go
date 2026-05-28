package float_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/inter-money/internal/float"
	"github.com/inter-money/internal/model"
)

type mockRepo struct {
	mu       sync.Mutex
	accounts []model.FloatAccount
	events   []string
}

func (r *mockRepo) GetAll(ctx context.Context) ([]model.FloatAccount, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.accounts, nil
}

func (r *mockRepo) UpdateBalance(ctx context.Context, op model.OperatorName, bal int64, level model.AlertLevel) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.accounts {
		if r.accounts[i].Operator == op {
			r.accounts[i].Balance = bal
			r.accounts[i].AlertLevel = level
		}
	}
	return nil
}

func (r *mockRepo) RecordEvent(ctx context.Context, op model.OperatorName, evtType model.FloatEventType, amount, before, after int64, txID *string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, string(evtType))
	return nil
}

type mockCache struct {
	mu   sync.Mutex
	data map[string]int64
	fail bool
}

func newMockCache(initial map[string]int64) *mockCache {
	return &mockCache{data: initial}
}

func (c *mockCache) Get(ctx context.Context, key string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v := c.data[key]
	return fmt.Sprintf("%d", v), nil
}

func (c *mockCache) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	return nil
}

func (c *mockCache) Decrement(ctx context.Context, key string, delta int64) (int64, error) {
	if c.fail {
		return 0, fmt.Errorf("redis: connection refused")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.data[key] -= delta
	return c.data[key], nil
}

func (c *mockCache) Increment(ctx context.Context, key string, delta int64) (int64, error) {
	if c.fail {
		return 0, fmt.Errorf("redis: connection refused")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.data[key] += delta
	return c.data[key], nil
}

type mockNotifier struct {
	mu     sync.Mutex
	admins []string
	crits  []string
}

func (n *mockNotifier) AlertAdmin(msg string) {
	n.mu.Lock()
	n.admins = append(n.admins, msg)
	n.mu.Unlock()
}

func (n *mockNotifier) AlertCritical(msg string) {
	n.mu.Lock()
	n.crits = append(n.crits, msg)
	n.mu.Unlock()
}

func newTestMonitor(t *testing.T, orangeBal, moovBal int64, cacheFail bool) (*float.Monitor, *mockNotifier) {
	t.Helper()

	repo := &mockRepo{
		accounts: []model.FloatAccount{
			{Operator: model.OperatorOrange, Balance: orangeBal, AlertLevel: model.AlertNormal, UpdatedAt: time.Now()},
			{Operator: model.OperatorMoov, Balance: moovBal, AlertLevel: model.AlertNormal, UpdatedAt: time.Now()},
		},
	}

	cache := newMockCache(map[string]int64{
		"inter-money:float:orange": orangeBal,
		"inter-money:float:moov":   moovBal,
	})
	cache.fail = cacheFail

	notifier := &mockNotifier{}

	initialFloats := map[model.OperatorName]int64{
		model.OperatorOrange: 1_200_000,
		model.OperatorMoov:   800_000,
	}

	m, err := float.New(repo, cache, notifier, initialFloats)
	if err != nil {
		t.Fatalf("float.New: %v", err)
	}
	return m, notifier
}

func TestDebit_Normal(t *testing.T) {
	m, _ := newTestMonitor(t, 1_200_000, 800_000, false)

	err := m.Debit(context.Background(), model.OperatorMoov, 10_000, "IM-TEST-001")
	if err != nil {
		t.Fatalf("Debit inattendu: %v", err)
	}

	snap := m.Snapshot()
	if snap.Moov.Balance != 790_000 {
		t.Errorf("solde Moov attendu 790000, got %d", snap.Moov.Balance)
	}
}

func TestCanCredit_Insufficient(t *testing.T) {
	m, _ := newTestMonitor(t, 1_200_000, 5_000, false)

	ok, reason := m.CanCredit(model.OperatorMoov, 10_000)
	if ok {
		t.Fatal("CanCredit devrait retourner false")
	}
	if reason == "" {
		t.Fatal("reason ne doit pas etre vide")
	}
	t.Logf("raison du refus: %s", reason)
}

func TestAlert_Warning(t *testing.T) {
	m, notifier := newTestMonitor(t, 1_200_000, 232_000, false)

	m.Debit(context.Background(), model.OperatorMoov, 1_000, "IM-TEST-WARN")
	time.Sleep(50 * time.Millisecond)

	notifier.mu.Lock()
	adminAlerts := len(notifier.admins)
	notifier.mu.Unlock()

	if adminAlerts == 0 {
		t.Error("une alerte admin devrait avoir ete envoyee")
	}
}

func TestAlert_Critical_BlocksTransactions(t *testing.T) {
	m, notifier := newTestMonitor(t, 1_200_000, 112_000, false)

	m.Debit(context.Background(), model.OperatorMoov, 1_000, "IM-TEST-CRIT")
	time.Sleep(50 * time.Millisecond)

	notifier.mu.Lock()
	critAlerts := len(notifier.crits)
	notifier.mu.Unlock()

	if critAlerts == 0 {
		t.Error("une alerte critique devrait avoir ete envoyee")
	}

	ok, _ := m.CanCredit(model.OperatorMoov, 5_000)
	if ok {
		t.Error("les transactions doivent etre bloquees en mode critique")
	}
}

func TestTopup_RestoresNormalLevel(t *testing.T) {
	m, _ := newTestMonitor(t, 1_200_000, 100_000, false)

	err := m.Topup(context.Background(), model.OperatorMoov, 700_000, "recharge manuelle")
	if err != nil {
		t.Fatalf("Topup: %v", err)
	}

	snap := m.Snapshot()
	if snap.Moov.Balance != 800_000 {
		t.Errorf("solde Moov attendu 800000, got %d", snap.Moov.Balance)
	}
	if snap.Moov.Level != model.AlertNormal {
		t.Errorf("niveau attendu normal, got %s", snap.Moov.Level)
	}

	ok, _ := m.CanCredit(model.OperatorMoov, 10_000)
	if !ok {
		t.Error("les transactions doivent etre acceptees apres topup")
	}
}

func TestDebit_Concurrent_NoNegativeBalance(t *testing.T) {
	m, _ := newTestMonitor(t, 1_200_000, 50_000, false)

	var wg sync.WaitGroup
	errors := make([]error, 100)

	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			errors[idx] = m.Debit(
				context.Background(),
				model.OperatorMoov,
				1_000,
				fmt.Sprintf("IM-CONCURRENT-%d", idx),
			)
		}(i)
	}
	wg.Wait()

	snap := m.Snapshot()

	if snap.Moov.Balance < 0 {
		t.Errorf("solde negatif detecte: %d", snap.Moov.Balance)
	}

	successes := 0
	failures := 0
	for _, err := range errors {
		if err == nil {
			successes++
		} else {
			failures++
		}
	}

	t.Logf("50 000 XOF, 100 debits de 1 000 XOF: %d succes, %d refus", successes, failures)

	if successes != 50 {
		t.Errorf("attendu 50 succes, got %d", successes)
	}
}

func TestDebit_RedisFail_FallbackDB(t *testing.T) {
	m, _ := newTestMonitor(t, 1_200_000, 800_000, true)

	err := m.Debit(context.Background(), model.OperatorMoov, 10_000, "IM-FALLBACK-001")
	if err != nil {
		t.Fatalf("le fallback PostgreSQL doit fonctionner: %v", err)
	}

	snap := m.Snapshot()
	if snap.Moov.Balance != 790_000 {
		t.Errorf("solde incorrect apres fallback: %d", snap.Moov.Balance)
	}
}
