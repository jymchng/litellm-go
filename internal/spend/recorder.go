// Package spend implements reliable spend recording: cost calculation per
// model, atomic spend updates on keys/teams/users/orgs, and spend log
// persistence.
package spend

import (
	"context"
	"log/slog"
	"time"

	"github.com/jymchng/litellm-go/internal/database"
	"github.com/jymchng/litellm-go/pkg/cost"
	"github.com/jymchng/litellm-go/pkg/types"
)

// Recorder records usage + spend for completed calls.
type Recorder struct {
	store database.Store
	log   *slog.Logger
}

func NewRecorder(store database.Store, log *slog.Logger) *Recorder {
	if log == nil {
		log = slog.Default()
	}
	return &Recorder{store: store, log: log}
}

// CallInfo describes a completed model call.
type CallInfo struct {
	RequestID    string
	CallType     string // chat/completions, embeddings, ...
	APIKeyHash   string
	KeyAlias     string
	TeamID       string
	UserID       string // end-user (request `user` field)
	OrgID        string
	Model        string // public model name
	ModelID      string // deployment id
	Provider     string
	Usage        types.Usage
	CacheHit     bool
	StartTime    time.Time
	EndTime      time.Time
	CompletionID string
	Tags         []string
	Metadata     map[string]any
}

// CostFor returns the computed USD cost for the call.
func CostFor(info *CallInfo) float64 {
	cached := 0
	if info.Usage.PromptTokensDetails != nil {
		cached = info.Usage.PromptTokensDetails.CachedTokens
	}
	return cost.CostForUsage(info.Model, info.Usage.PromptTokens, info.Usage.CompletionTokens, cached)
}

// RecordCall persists the spend log and updates all spend counters.
// Returns the computed cost.
func (r *Recorder) RecordCall(ctx context.Context, info *CallInfo) float64 {
	costValue := CostFor(info)
	if r.store == nil {
		return costValue
	}
	log := &database.SpendLog{
		RequestID:            info.RequestID,
		CallType:             info.CallType,
		APIKey:               info.APIKeyHash,
		Spend:                costValue,
		TotalTokens:          info.Usage.TotalTokens,
		PromptTokens:         info.Usage.PromptTokens,
		CompletionTokens:     info.Usage.CompletionTokens,
		CacheReadInputTokens: cachedTokens(info.Usage),
		StartTime:            info.StartTime,
		EndTime:              info.EndTime,
		CompletionID:         info.CompletionID,
		Model:                info.Model,
		ModelID:              info.ModelID,
		UserID:               info.UserID,
		TeamID:               info.TeamID,
		OrgID:                info.OrgID,
		KeyAlias:             info.KeyAlias,
		CacheHit:             info.CacheHit,
		Provider:             info.Provider,
		RequestTags:          info.Tags,
		Metadata:             info.Metadata,
	}
	if err := r.store.InsertSpendLog(ctx, log); err != nil {
		r.log.Error("failed to insert spend log", "request_id", info.RequestID, "error", err)
	}
	if info.APIKeyHash != "" && costValue > 0 {
		if _, err := r.store.AddKeySpend(ctx, info.APIKeyHash, costValue); err != nil {
			// Master-key and unauthenticated calls have no key row; that is
			// normal and logged at debug level.
			if err == database.ErrNotFound {
				r.log.Debug("no key row for spend update", "api_key_hash", info.APIKeyHash)
			} else {
				r.log.Error("failed to update key spend", "error", err)
			}
		}
	}
	if info.TeamID != "" && costValue > 0 {
		if err := r.store.AddTeamSpend(ctx, info.TeamID, costValue); err != nil {
			r.log.Debug("failed to update team spend", "team_id", info.TeamID)
		}
	}
	if info.OrgID != "" && costValue > 0 {
		if err := r.store.AddOrgSpend(ctx, info.OrgID, costValue); err != nil {
			r.log.Debug("failed to update org spend", "org_id", info.OrgID)
		}
	}
	// Update the user record that owns the key (per-user spend), when the
	// request carries an explicit end-user we also count against that user.
	owner := ownerUserFor(info)
	if owner != "" && costValue > 0 {
		if err := r.store.AddUserSpend(ctx, owner, costValue); err != nil {
			r.log.Debug("failed to update user spend", "user_id", owner)
		}
	}
	return costValue
}

func cachedTokens(u types.Usage) int {
	if u.PromptTokensDetails != nil {
		return u.PromptTokensDetails.CachedTokens
	}
	return 0
}

func ownerUserFor(info *CallInfo) string {
	if info.UserID != "" {
		return info.UserID
	}
	return ""
}
