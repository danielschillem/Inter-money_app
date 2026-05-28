package float

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/inter-money/internal/model"
)

const (
	ThresholdWarning  = 30
	ThresholdCritical = 15
	SyncInterval      = 30 * time.Second
	AlertCheckInterval = 10 * time.Second
	AlertCooldown     = 15 * time.Minute
	redisKeyPrefix    = "inter-money:float:"
	redisKeyOrange    = redisKeyPrefix + "orange"
	redisKeyMoov      = redisKeyPrefix + "moov"
	redisKeyCoris     = redisKeyPrefix + "coris"
)

type OperatorFloat struct {
	Operator     model.OperatorName
	Balance      int64
	InitialFloat int64
	Level        model.AlertLevel
	LastTopupAt  *time.Time
	UpdatedAt    time.Time
}

func (f *OperatorFloat) Percentage() float64 {
	if f.InitialFloat == 0 {
		return 0
	}
	return float64(f.Balance) / float64(f.InitialFloat) * 100
}

func (f *OperatorFloat) HasSufficient(amount int64) bool {
	return f.Balance >= amount && f.Level != model.AlertCritical
}

type FloatSnapshot struct {
	Orange  OperatorFloat
	Moov    OperatorFloat
	Total   int64
	TakenAt time.Time
}

type AlertEvent struct {
	Operator  model.OperatorName
	Level     model.AlertLevel
	Balance   int64
	Pct       float64
	Message   string
	OccuredAt time.Time
}

type IFloatRepository interface {
	GetAll(ctx context.Context) ([]model.FloatAccount, error)
	UpdateBalance(ctx context.Context, op model.OperatorName, newBalance int64, level model.AlertLevel) error
	RecordEvent(ctx context.Context, op model.OperatorName, evtType model.FloatEventType, amount, before, after int64, txID *string) error
}

type ICache interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string, ttl time.Duration) error
	Decrement(ctx context.Context, key string, delta int64) (int64, error)
	Increment(ctx context.Context, key string, delta int64) (int64, error)
}

type INotifier interface {
	AlertAdmin(message string)
	AlertCritical(message string)
}

type Monitor struct {
	mu           sync.RWMutex
	state        map[model.OperatorName]*OperatorFloat
	initialFloat map[model.OperatorName]int64
	repo         IFloatRepository
	cache        ICache
	notifier     INotifier
	logger       *slog.Logger
	lastAlertSent map[model.OperatorName]map[model.AlertLevel]time.Time
	AlertCh      chan AlertEvent
	stopCh       chan struct{}
}

func New(
	repo IFloatRepository,
	cache ICache,
	notifier INotifier,
	initialFloats map[model.OperatorName]int64,
) (*Monitor, error) {
	m := &Monitor{
		state:         make(map[model.OperatorName]*OperatorFloat),
		initialFloat:  initialFloats,
		repo:          repo,
		cache:         cache,
		notifier:      notifier,
		logger:        slog.Default().With("component", "float-monitor"),
		lastAlertSent: make(map[model.OperatorName]map[model.AlertLevel]time.Time),
		AlertCh:       make(chan AlertEvent, 32),
		stopCh:        make(chan struct{}),
	}

	if err := m.syncFromDB(context.Background()); err != nil {
		return nil, fmt.Errorf("float monitor init: %w", err)
	}

	if err := m.warmCache(context.Background()); err != nil {
		m.logger.Warn("warm cache echoue - operation non bloquante", "err", err)
	}

	return m, nil
}

func (m *Monitor) CanCredit(op model.OperatorName, amount int64) (bool, string) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	f, ok := m.state[op]
	if !ok {
		return false, fmt.Sprintf("operateur inconnu: %s", op)
	}

	if f.Level == model.AlertCritical {
		return false, fmt.Sprintf(
			"float %s critique (%.1f%% restant) - service temporairement limite",
			op, f.Percentage(),
		)
	}

	if !f.HasSufficient(amount) {
		return false, fmt.Sprintf(
			"float %s insuffisant: disponible %d XOF, requis %d XOF",
			op, f.Balance, amount,
		)
	}

	return true, ""
}

func (m *Monitor) Debit(ctx context.Context, op model.OperatorName, amount int64, txRef string) error {
	redisKey := m.redisKey(op)
	newBalance, err := m.cache.Decrement(ctx, redisKey, amount)
	if err != nil {
		m.logger.Warn("Redis KO pour debit float - fallback PostgreSQL", "op", op, "err", err)
		return m.debitFallback(ctx, op, amount, txRef)
	}

	if newBalance < 0 {
		m.cache.Increment(ctx, redisKey, amount)
		return fmt.Errorf("float %s insuffisant: solde apres debit serait %d XOF", op, newBalance)
	}

	m.mu.Lock()
	balanceBefore := m.state[op].Balance
	m.state[op].Balance = newBalance
	m.state[op].UpdatedAt = time.Now()
	m.state[op].Level = m.computeLevel(op, newBalance)
	m.mu.Unlock()

	go func() {
		dbCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		level := m.getLevel(op)
		m.repo.UpdateBalance(dbCtx, op, newBalance, level)
		m.repo.RecordEvent(dbCtx, op, model.FloatEventDebit, amount, balanceBefore, newBalance, &txRef)
	}()

	m.checkAndAlert(op)

	m.logger.Info("float debite",
		"operator", op,
		"amount", amount,
		"balance_after", newBalance,
		"tx_ref", txRef,
	)
	return nil
}

func (m *Monitor) Credit(ctx context.Context, op model.OperatorName, amount int64, txRef string) error {
	redisKey := m.redisKey(op)
	newBalance, err := m.cache.Increment(ctx, redisKey, amount)
	if err != nil {
		m.logger.Warn("Redis KO pour credit float", "op", op, "err", err)
		return m.creditFallback(ctx, op, amount, txRef)
	}

	m.mu.Lock()
	balanceBefore := m.state[op].Balance
	m.state[op].Balance = newBalance
	m.state[op].UpdatedAt = time.Now()
	m.state[op].Level = m.computeLevel(op, newBalance)
	m.mu.Unlock()

	go func() {
		dbCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		level := m.getLevel(op)
		m.repo.UpdateBalance(dbCtx, op, newBalance, level)
		m.repo.RecordEvent(dbCtx, op, model.FloatEventRefund, amount, balanceBefore, newBalance, &txRef)
	}()

	m.logger.Info("float recredite (remboursement)",
		"operator", op,
		"amount", amount,
		"balance_after", newBalance,
	)
	return nil
}

func (m *Monitor) Topup(ctx context.Context, op model.OperatorName, amount int64, note string) error {
	if amount <= 0 {
		return fmt.Errorf("montant de recharge invalide: %d", amount)
	}

	redisKey := m.redisKey(op)
	newBalance, err := m.cache.Increment(ctx, redisKey, amount)
	if err != nil {
		return fmt.Errorf("redis increment topup: %w", err)
	}

	now := time.Now()
	m.mu.Lock()
	balanceBefore := m.state[op].Balance
	m.state[op].Balance = newBalance
	m.state[op].LastTopupAt = &now
	m.state[op].UpdatedAt = now
	m.state[op].Level = m.computeLevel(op, newBalance)
	m.mu.Unlock()

	level := m.getLevel(op)
	if err := m.repo.UpdateBalance(ctx, op, newBalance, level); err != nil {
		return fmt.Errorf("DB update topup: %w", err)
	}
	m.repo.RecordEvent(ctx, op, model.FloatEventTopup, amount, balanceBefore, newBalance, nil)

	m.logger.Info("float recharge",
		"operator", op,
		"amount", amount,
		"balance_after", newBalance,
		"note", note,
	)

	m.checkAndAlert(op)
	return nil
}

func (m *Monitor) Snapshot() FloatSnapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()

	snap := FloatSnapshot{TakenAt: time.Now()}
	for op, f := range m.state {
		switch op {
		case model.OperatorOrange:
			snap.Orange = *f
		case model.OperatorMoov:
			snap.Moov = *f
		}
		snap.Total += f.Balance
	}
	return snap
}

func (m *Monitor) Start() {
	go m.syncLoop()
	go m.alertLoop()
	m.logger.Info("float monitor demarre")
}

func (m *Monitor) Stop() {
	close(m.stopCh)
}

func (m *Monitor) syncLoop() {
	ticker := time.NewTicker(SyncInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			if err := m.syncFromDB(ctx); err != nil {
				m.logger.Error("sync DB echouee", "err", err)
			}
			cancel()
		case <-m.stopCh:
			return
		}
	}
}

func (m *Monitor) alertLoop() {
	ticker := time.NewTicker(AlertCheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			m.mu.RLock()
			for op := range m.state {
				m.checkAndAlert(op)
			}
			m.mu.RUnlock()
		case <-m.stopCh:
			return
		}
	}
}

func (m *Monitor) syncFromDB(ctx context.Context) error {
	accounts, err := m.repo.GetAll(ctx)
	if err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	for _, acc := range accounts {
		initial, ok := m.initialFloat[acc.Operator]
		if !ok {
			initial = acc.Balance
		}
		m.state[acc.Operator] = &OperatorFloat{
			Operator:     acc.Operator,
			Balance:      acc.Balance,
			InitialFloat: initial,
			Level:        acc.AlertLevel,
			LastTopupAt:  acc.LastTopupAt,
			UpdatedAt:    acc.UpdatedAt,
		}
	}
	return nil
}

func (m *Monitor) warmCache(ctx context.Context) error {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for op, f := range m.state {
		key := m.redisKey(op)
		val := fmt.Sprintf("%d", f.Balance)
		if err := m.cache.Set(ctx, key, val, 24*time.Hour); err != nil {
			return fmt.Errorf("warm cache %s: %w", op, err)
		}
	}
	return nil
}

func (m *Monitor) computeLevel(op model.OperatorName, balance int64) model.AlertLevel {
	initial, ok := m.initialFloat[op]
	if !ok || initial == 0 {
		return model.AlertNormal
	}
	pct := float64(balance) / float64(initial) * 100
	switch {
	case pct < float64(ThresholdCritical):
		return model.AlertCritical
	case pct < float64(ThresholdWarning):
		return model.AlertWarning
	default:
		return model.AlertNormal
	}
}

func (m *Monitor) getLevel(op model.OperatorName) model.AlertLevel {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if f, ok := m.state[op]; ok {
		return f.Level
	}
	return model.AlertNormal
}

func (m *Monitor) checkAndAlert(op model.OperatorName) {
	m.mu.RLock()
	f, ok := m.state[op]
	if !ok {
		m.mu.RUnlock()
		return
	}
	level := f.Level
	pct := f.Percentage()
	balance := f.Balance
	m.mu.RUnlock()

	if level == model.AlertNormal {
		return
	}

	if m.lastAlertSent[op] == nil {
		m.lastAlertSent[op] = make(map[model.AlertLevel]time.Time)
	}
	if last, sent := m.lastAlertSent[op][level]; sent && time.Since(last) < AlertCooldown {
		return
	}

	var msg string
	switch level {
	case model.AlertWarning:
		msg = fmt.Sprintf(
			"[ALERTE] Float %s bas : %d XOF restants (%.1f%%). Recharge recommandee sous 24h.",
			op, balance, pct,
		)
		m.notifier.AlertAdmin(msg)

	case model.AlertCritical:
		msg = fmt.Sprintf(
			"[CRITIQUE] Float %s epuise : %d XOF restants (%.1f%%). Transactions REJETEES. Recharge immediate requise.",
			op, balance, pct,
		)
		m.notifier.AlertCritical(msg)
	}

	m.lastAlertSent[op][level] = time.Now()

	select {
	case m.AlertCh <- AlertEvent{
		Operator:  op,
		Level:     level,
		Balance:   balance,
		Pct:       pct,
		Message:   msg,
		OccuredAt: time.Now(),
	}:
	default:
	}
}

func (m *Monitor) debitFallback(ctx context.Context, op model.OperatorName, amount int64, txRef string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	f, ok := m.state[op]
	if !ok {
		return fmt.Errorf("operateur inconnu: %s", op)
	}

	if f.Balance < amount {
		return fmt.Errorf("float insuffisant (fallback): %d < %d", f.Balance, amount)
	}

	balanceBefore := f.Balance
	f.Balance -= amount
	f.Level = m.computeLevel(op, f.Balance)
	f.UpdatedAt = time.Now()

	if err := m.repo.UpdateBalance(ctx, op, f.Balance, f.Level); err != nil {
		f.Balance = balanceBefore
		return fmt.Errorf("DB fallback debit: %w", err)
	}
	m.repo.RecordEvent(ctx, op, model.FloatEventDebit, amount, balanceBefore, f.Balance, &txRef)

	return nil
}

func (m *Monitor) creditFallback(ctx context.Context, op model.OperatorName, amount int64, txRef string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	f, ok := m.state[op]
	if !ok {
		return fmt.Errorf("operateur inconnu: %s", op)
	}

	balanceBefore := f.Balance
	f.Balance += amount
	f.Level = m.computeLevel(op, f.Balance)
	f.UpdatedAt = time.Now()

	if err := m.repo.UpdateBalance(ctx, op, f.Balance, f.Level); err != nil {
		f.Balance = balanceBefore
		return fmt.Errorf("DB fallback credit: %w", err)
	}
	m.repo.RecordEvent(ctx, op, model.FloatEventRefund, amount, balanceBefore, f.Balance, &txRef)

	return nil
}

func (m *Monitor) redisKey(op model.OperatorName) string {
	return redisKeyPrefix + string(op)
}

func (m *Monitor) StatusJSON() ([]byte, error) {
	snap := m.Snapshot()
	report := map[string]interface{}{
		"taken_at":    snap.TakenAt,
		"total_float": snap.Total,
		"operators": map[string]interface{}{
			"orange": map[string]interface{}{
				"balance":      snap.Orange.Balance,
				"percentage":   fmt.Sprintf("%.1f%%", snap.Orange.Percentage()),
				"level":        snap.Orange.Level,
				"last_topup":   snap.Orange.LastTopupAt,
				"updated_at":   snap.Orange.UpdatedAt,
			},
			"moov": map[string]interface{}{
				"balance":      snap.Moov.Balance,
				"percentage":   fmt.Sprintf("%.1f%%", snap.Moov.Percentage()),
				"level":        snap.Moov.Level,
				"last_topup":   snap.Moov.LastTopupAt,
				"updated_at":   snap.Moov.UpdatedAt,
			},
		},
	}
	return json.MarshalIndent(report, "", "  ")
}
