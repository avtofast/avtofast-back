package memory

import (
	"context"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
)

var _ domain.PaymentRepository = (*MemoryStore)(nil)

func (m *MemoryStore) CreatePayment(_ context.Context, p *domain.Payment) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p.ID, p.CreatedAt = int64(len(m.Payments)+1), time.Now()
	saved := *p
	m.Payments[p.PublicID] = &saved
	return nil
}

func (m *MemoryStore) SetPaymentOrder(_ context.Context, publicID string, orderID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.Payments[publicID]
	if !ok {
		return domain.ErrPaymentNotFound
	}
	p.OrderID = orderID
	return nil
}

func (m *MemoryStore) GetPayment(_ context.Context, publicID string) (*domain.Payment, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.Payments[publicID]
	if !ok {
		return nil, domain.ErrPaymentNotFound
	}
	out := *p
	return &out, nil
}

func (m *MemoryStore) PendingPayments(_ context.Context, since time.Time, limit int) ([]domain.Payment, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []domain.Payment
	for _, p := range m.Payments {
		if len(out) < limit && p.Status == domain.PaymentPending && p.OrderID != 0 && p.CreatedAt.After(since) {
			out = append(out, *p)
		}
	}
	return out, nil
}

func (m *MemoryStore) ApplyPaymentEvent(_ context.Context, publicID string, ev domain.PaymentEvent) (*domain.Payment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.Payments[publicID]
	if !ok {
		return nil, domain.ErrPaymentNotFound
	}
	next, err := p.Next(ev)
	if err != nil || next == p.Status {
		out := *p
		return &out, err
	}
	days := 0
	switch next {
	case domain.PaymentPaid:
		days = p.DurationDays
	case domain.PaymentRefunded:
		days = -p.DurationDays
	}
	if days != 0 {
		from := time.Now()
		if e, ok := m.Entitlements[p.UserID]; ok && e.ExpiresAt != nil && (days < 0 || e.ExpiresAt.After(from)) {
			from = *e.ExpiresAt
		}
		until := from.AddDate(0, 0, days)
		ent := &domain.Entitlement{UserID: p.UserID, Tier: domain.TierPremium, Status: "active", ExpiresAt: &until}
		if !until.After(time.Now()) {
			ent.Tier, ent.Status = domain.TierFree, "expired"
		}
		m.Entitlements[p.UserID] = ent
	}
	p.Status, p.GatewayPaymentID = next, ev.GatewayPaymentID
	out := *p
	return &out, nil
}
