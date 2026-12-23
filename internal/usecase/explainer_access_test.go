package usecase_test

import (
	"context"
	"testing"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/avtofast/avtofast-back/internal/repository/memory"
	"github.com/avtofast/avtofast-back/internal/usecase"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExplainerTrialRule(t *testing.T) {
	from := domain.ExplainerTrialFrom
	old, late := from.AddDate(0, -2, 0), from.AddDate(0, 1, 0)
	const day = 24 * time.Hour
	for _, c := range []struct {
		name    string
		premium bool
		joined  time.Time
		now     time.Time
		want    string
	}{
		{"just joined", false, late, late, domain.ExplainerTrial},
		{"last second of day three", false, late, late.Add(3*day - time.Second), domain.ExplainerTrial},
		{"three days over", false, late, late.Add(3 * day), domain.ExplainerLocked},
		{"early member before the launch", false, old, from.Add(-time.Hour), domain.ExplainerTrial},
		{"early member starts at the launch", false, old, from.Add(2 * day), domain.ExplainerTrial},
		{"early member, three days over", false, old, from.Add(3 * day), domain.ExplainerLocked},
		{"premium", true, old, from.Add(90 * day), domain.ExplainerPremium},
	} {
		assert.Equal(t, c.want, domain.NewExplainerAccess(c.premium, c.joined, c.now).State, c.name)
	}
}

func TestExplainerAccessFollowsJoinDateAndPremium(t *testing.T) {
	ctx := context.Background()
	mem := memory.New()
	user, err := mem.GetOrCreateByProvider(ctx, "telegram", "1", "", "", "Learner")
	require.NoError(t, err)
	defer func(v time.Time) { domain.ExplainerTrialFrom = v }(domain.ExplainerTrialFrom)
	domain.ExplainerTrialFrom = time.Now().AddDate(0, -2, 0)

	uc := usecase.NewBillingUsecase(mem, mem, mem)
	state := func(joined time.Time) string {
		user.CreatedAt = joined
		mem.Users[user.ID] = user
		ent, err := uc.GetEntitlement(ctx, user.ID)
		require.NoError(t, err)
		return ent.Explainers.State
	}

	now := time.Now()
	assert.Equal(t, domain.ExplainerTrial, state(now.AddDate(0, 0, -2)))
	assert.Equal(t, domain.ExplainerLocked, state(now.AddDate(0, 0, -4)))

	require.NoError(t, mem.SaveEntitlement(ctx, &domain.Entitlement{UserID: user.ID, Tier: domain.TierPremium, Status: "active"}))
	assert.Equal(t, domain.ExplainerPremium, state(now.AddDate(0, 0, -4)))
}
