// Package database implements persistence: a Store interface with a
// PostgreSQL implementation (pgx) and an in-memory implementation (for
// master-key-only deployments and tests).
package database

import "time"

// Key mirrors LiteLLM's LiteLLM_VerificationToken. Only the sha256 hash of
// the key is stored; plaintext keys are returned exactly once at creation.
type Key struct {
	Token             string         `json:"token"` // sha256 hash, primary key
	KeyAlias          string         `json:"key_alias,omitempty"`
	Spend             float64        `json:"spend"`
	MaxBudget         *float64       `json:"max_budget,omitempty"`
	Metadata          map[string]any `json:"metadata,omitempty"`
	Expires           *time.Time     `json:"expires,omitempty"`
	Models            []string       `json:"models,omitempty"` // empty = all models
	Teams             []string       `json:"teams,omitempty"`
	TeamID            string         `json:"team_id,omitempty"`
	UserID            string         `json:"user_id,omitempty"`
	Permissions       map[string]any `json:"permissions,omitempty"`
	TpmLimit          *int           `json:"tpm_limit,omitempty"`
	RpmLimit          *int           `json:"rpm_limit,omitempty"`
	MaxBudgetDuration string         `json:"max_budget_duration,omitempty"`
	BudgetResetAt     *time.Time     `json:"budget_reset_at,omitempty"`
	BudgetID          string         `json:"budget_id,omitempty"`
	Blocked           bool           `json:"blocked"`
	CreatedAt         time.Time      `json:"created_at"`
	UpdatedAt         time.Time      `json:"updated_at"`
}

// User mirrors LiteLLM_UserTable.
type User struct {
	UserID    string         `json:"user_id"`
	UserEmail string         `json:"user_email,omitempty"`
	UserRole  string         `json:"user_role,omitempty"` // proxy_admin | proxy_admin_view_only | internal_user | internal_user_viewer
	Spend     float64        `json:"spend"`
	MaxBudget *float64       `json:"max_budget,omitempty"`
	Models    []string       `json:"models,omitempty"`
	Teams     []string       `json:"teams,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	BudgetID  string         `json:"budget_id,omitempty"`
	TpmLimit  *int           `json:"tpm_limit,omitempty"`
	RpmLimit  *int           `json:"rpm_limit,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

// TeamMember mirrors members_with_roles entries.
type TeamMember struct {
	UserID    string    `json:"user_id"`
	Role      string    `json:"role"` // admin | user
	CreatedAt time.Time `json:"created_at,omitempty"`
}

// Team mirrors LiteLLM_TeamTable.
type Team struct {
	TeamID         string         `json:"team_id"`
	TeamAlias      string         `json:"team_alias,omitempty"`
	OrgID          string         `json:"organization_id,omitempty"`
	Spend          float64        `json:"spend"`
	MaxBudget      *float64       `json:"max_budget,omitempty"`
	Models         []string       `json:"models,omitempty"`
	Members        []TeamMember   `json:"members,omitempty"`
	Metadata       map[string]any `json:"metadata,omitempty"`
	TpmLimit       *int           `json:"tpm_limit,omitempty"`
	RpmLimit       *int           `json:"rpm_limit,omitempty"`
	BudgetID       string         `json:"budget_id,omitempty"`
	BudgetDuration string         `json:"budget_duration,omitempty"`
	BudgetResetAt  *time.Time     `json:"budget_reset_at,omitempty"`
	Blocked        bool           `json:"blocked"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
}

// OrganizationMember mirrors members entries.
type OrganizationMember struct {
	UserID    string    `json:"user_id"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at,omitempty"`
}

// Organization mirrors LiteLLM_OrganizationTable.
type Organization struct {
	OrganizationID    string               `json:"organization_id"`
	OrganizationAlias string               `json:"organization_alias,omitempty"`
	Spend             float64              `json:"spend"`
	MaxBudget         *float64             `json:"max_budget,omitempty"`
	Models            []string             `json:"models,omitempty"`
	Members           []OrganizationMember `json:"members,omitempty"`
	Metadata          map[string]any       `json:"metadata,omitempty"`
	BudgetID          string               `json:"budget_id,omitempty"`
	CreatedAt         time.Time            `json:"created_at"`
	UpdatedAt         time.Time            `json:"updated_at"`
}

// Budget mirrors LiteLLM_BudgetTable.
type Budget struct {
	BudgetID       string     `json:"budget_id"`
	MaxBudget      *float64   `json:"max_budget"`
	SoftBudget     *float64   `json:"soft_budget,omitempty"`
	BudgetDuration string     `json:"budget_duration,omitempty"`
	BudgetResetAt  *time.Time `json:"budget_reset_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// SpendLog mirrors LiteLLM_SpendLogs.
type SpendLog struct {
	RequestID            string         `json:"request_id"`
	CallType             string         `json:"call_type"`
	APIKey               string         `json:"api_key"` // hashed
	Spend                float64        `json:"spend"`
	TotalTokens          int            `json:"total_tokens"`
	PromptTokens         int            `json:"prompt_tokens"`
	CompletionTokens     int            `json:"completion_tokens"`
	CacheReadInputTokens int            `json:"cache_read_input_tokens,omitempty"`
	StartTime            time.Time      `json:"startTime"`
	EndTime              time.Time      `json:"endTime"`
	CompletionID         string         `json:"completion_id,omitempty"`
	Model                string         `json:"model"`
	ModelID              string         `json:"model_id,omitempty"`
	UserID               string         `json:"user,omitempty"`
	TeamID               string         `json:"team_id,omitempty"`
	OrgID                string         `json:"organization_id,omitempty"`
	KeyAlias             string         `json:"key_alias,omitempty"`
	CacheHit             bool           `json:"cache_hit,omitempty"`
	Provider             string         `json:"provider,omitempty"`
	RequestTags          []string       `json:"request_tags,omitempty"`
	Metadata             map[string]any `json:"metadata,omitempty"`
}

// AuditLog records management mutations.
type AuditLog struct {
	ID         int64          `json:"id"`
	Action     string         `json:"action"`
	Actor      string         `json:"actor"` // key hash or "master"
	ObjectType string         `json:"object_type"`
	ObjectID   string         `json:"object_id"`
	Payload    map[string]any `json:"payload,omitempty"`
	CreatedAt  time.Time      `json:"created_at"`
}

// SpendLogsFilter controls /spend/logs queries.
type SpendLogsFilter struct {
	APIKey    string
	TeamID    string
	UserID    string
	Model     string
	StartTime *time.Time
	EndTime   *time.Time
	Limit     int
	Offset    int
}
