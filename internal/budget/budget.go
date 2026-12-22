// Package budget enforces LiteLLM-compatible spend limits (key, team, user,
// organization) and runs periodic budget resets.
package budget

import (
	"context"
	"log/slog"
	"time"

	"github.com/jymchng/litellm-go/internal/database"
	"github.com/jymchng/litellm-go/pkg/errors"
	"github.com/jymchng/litellm-go/pkg/utils"
)

// Check enforces max_budget limits before a call. Any exceeded limit returns
// a 429 BudgetExceeded error, matching upstream behavior.
func Check(ctx context.Context, store database.Store, key *database.Key, teamID, userID, orgID string) error {
	if store == nil {
		return nil
	}
	if key != nil && key.MaxBudget != nil && key.Spend >= *key.MaxBudget {
		return errors.BudgetExceededError(key.Spend, *key.MaxBudget)
	}
	if teamID != "" {
		if team, err := store.GetTeam(ctx, teamID); err == nil && team.MaxBudget != nil && team.Spend >= *team.MaxBudget {
			return errors.BudgetExceededError(team.Spend, *team.MaxBudget)
		}
	}
	if userID != "" {
		if user, err := store.GetUser(ctx, userID); err == nil && user.MaxBudget != nil && user.Spend >= *user.MaxBudget {
			return errors.BudgetExceededError(user.Spend, *user.MaxBudget)
		}
	}
	if orgID != "" {
		if org, err := store.GetOrg(ctx, orgID); err == nil && org.MaxBudget != nil && org.Spend >= *org.MaxBudget {
			return errors.BudgetExceededError(org.Spend, *org.MaxBudget)
		}
	}
	return nil
}

// ResetLoop periodically resets spends whose budget_reset_at has passed.
func ResetLoop(ctx context.Context, store database.Store, log *slog.Logger, interval time.Duration) {
	if interval <= 0 {
		interval = 60 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			n, err := store.ResetExpiredBudgets(ctx, time.Now())
			if err != nil {
				log.Error("budget reset failed", "error", err)
			} else if n > 0 {
				log.Info("budget resets applied", "count", n)
			}
		}
	}
}

// NextResetAt computes the next reset time for a duration string.
func NextResetAt(duration string, from time.Time) *time.Time {
	d, err := utils.ParseBudgetDuration(duration)
	if err != nil {
		return nil
	}
	t := from.Add(d)
	return &t
}
