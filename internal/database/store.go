package database

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned by lookups when the entity does not exist.
var ErrNotFound = errors.New("not found")

// Store is the persistence contract. Implemented by PostgresStore and
// MemoryStore; selection depends on whether a database_url is configured.
type Store interface {
	Ping(ctx context.Context) error
	Close()

	// Keys (virtual API keys)
	CreateKey(ctx context.Context, k *Key) error
	GetKey(ctx context.Context, tokenHash string) (*Key, error)
	UpdateKey(ctx context.Context, k *Key) error
	DeleteKeys(ctx context.Context, tokenHashes []string) (int, error)
	ListKeysByTeam(ctx context.Context, teamID string) ([]*Key, error)
	ListKeysByUser(ctx context.Context, userID string) ([]*Key, error)
	ListAllKeys(ctx context.Context) ([]*Key, error)
	AddKeySpend(ctx context.Context, tokenHash string, amount float64) (newSpend float64, err error)

	// Users
	CreateUser(ctx context.Context, u *User) error
	GetUser(ctx context.Context, userID string) (*User, error)
	UpdateUser(ctx context.Context, u *User) error
	DeleteUser(ctx context.Context, userID string) error
	AddUserSpend(ctx context.Context, userID string, amount float64) error

	// Teams
	CreateTeam(ctx context.Context, t *Team) error
	GetTeam(ctx context.Context, teamID string) (*Team, error)
	UpdateTeam(ctx context.Context, t *Team) error
	DeleteTeams(ctx context.Context, teamIDs []string) (int, error)
	ListTeams(ctx context.Context) ([]*Team, error)
	AddTeamSpend(ctx context.Context, teamID string, amount float64) error

	// Organizations
	CreateOrg(ctx context.Context, o *Organization) error
	GetOrg(ctx context.Context, orgID string) (*Organization, error)
	UpdateOrg(ctx context.Context, o *Organization) error
	DeleteOrg(ctx context.Context, orgID string) error
	ListOrgs(ctx context.Context) ([]*Organization, error)
	AddOrgSpend(ctx context.Context, orgID string, amount float64) error

	// Budgets
	CreateBudget(ctx context.Context, b *Budget) error
	GetBudget(ctx context.Context, budgetID string) (*Budget, error)
	UpdateBudget(ctx context.Context, b *Budget) error
	DeleteBudget(ctx context.Context, budgetID string) error

	// Spend logs
	InsertSpendLog(ctx context.Context, l *SpendLog) error
	QuerySpendLogs(ctx context.Context, f SpendLogsFilter) ([]*SpendLog, int, error)
	SpendByKeys(ctx context.Context, start, end *time.Time, limit int) ([]SpendAggregate, error)
	SpendByModels(ctx context.Context, start, end *time.Time, limit int) ([]SpendAggregate, error)
	SpendByProviders(ctx context.Context, start, end *time.Time, limit int) ([]SpendAggregate, error)
	TotalSpend(ctx context.Context, start, end *time.Time) (float64, error)

	// Budget resets
	ResetExpiredBudgets(ctx context.Context, now time.Time) (int, error)

	// Audit
	InsertAuditLog(ctx context.Context, l *AuditLog) error
	ListAuditLogs(ctx context.Context, limit, offset int) ([]*AuditLog, error)
}

// SpendAggregate is a grouped spend sum (for /global/spend/* endpoints).
type SpendAggregate struct {
	GroupID string  `json:"key"` // key hash / model name / provider name
	Spend   float64 `json:"spend"`
	Count   int64   `json:"total_requests"`
}
