package database

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore implements Store over pgxpool.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgresStore connects and verifies the database.
func NewPostgresStore(ctx context.Context, url string) (*PostgresStore, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("database: parse url: %w", err)
	}
	cfg.MaxConns = 20
	cfg.MinConns = 2
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("database: connect: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("database: ping: %w", err)
	}
	return &PostgresStore{pool: pool}, nil
}

func (s *PostgresStore) Pool() *pgxpool.Pool { return s.pool }

func (s *PostgresStore) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }
func (s *PostgresStore) Close()                         { s.pool.Close() }

//nolint:unused // helper kept for tx workflows
func (s *PostgresStore) withTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func marshalJSON(v any) []byte {
	if v == nil {
		return nil
	}
	b, _ := json.Marshal(v)
	return b
}

func unmarshalJSON(b []byte, dst any) {
	if len(b) > 0 {
		_ = json.Unmarshal(b, dst)
	}
}

// ---------- Keys ----------

const keyCols = `token, key_alias, spend, max_budget, metadata, expires, models, teams,
        team_id, user_id, permissions, tpm_limit, rpm_limit, max_budget_duration, budget_reset_at,
        budget_id, blocked, created_at, updated_at`

func scanKey(row pgx.Row) (*Key, error) {
	var k Key
	var metadata, permissions []byte
	var models, teams []string
	var expires, resetAt *time.Time
	err := row.Scan(&k.Token, &k.KeyAlias, &k.Spend, &k.MaxBudget, &metadata, &expires,
		&models, &teams, &k.TeamID, &k.UserID, &permissions, &k.TpmLimit, &k.RpmLimit,
		&k.MaxBudgetDuration, &resetAt, &k.BudgetID, &k.Blocked, &k.CreatedAt, &k.UpdatedAt)
	if err != nil {
		return nil, err
	}
	k.Models = models
	k.Teams = teams
	k.Expires = expires
	k.BudgetResetAt = resetAt
	unmarshalJSON(metadata, &k.Metadata)
	unmarshalJSON(permissions, &k.Permissions)
	return &k, nil
}

func (s *PostgresStore) CreateKey(ctx context.Context, k *Key) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO verification_tokens (`+keyCols+`) VALUES
                ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,now(),now())`,
		k.Token, k.KeyAlias, k.Spend, k.MaxBudget, marshalJSON(k.Metadata), k.Expires,
		k.Models, k.Teams, k.TeamID, k.UserID, marshalJSON(k.Permissions), k.TpmLimit,
		k.RpmLimit, k.MaxBudgetDuration, k.BudgetResetAt, k.BudgetID, k.Blocked)
	return err
}

func (s *PostgresStore) GetKey(ctx context.Context, tokenHash string) (*Key, error) {
	return scanKey(s.pool.QueryRow(ctx, `SELECT `+keyCols+` FROM verification_tokens WHERE token=$1`, tokenHash))
}

func (s *PostgresStore) UpdateKey(ctx context.Context, k *Key) error {
	_, err := s.pool.Exec(ctx, `UPDATE verification_tokens SET key_alias=$2, spend=$3, max_budget=$4,
                metadata=$5, expires=$6, models=$7, teams=$8, team_id=$9, user_id=$10, permissions=$11,
                tpm_limit=$12, rpm_limit=$13, max_budget_duration=$14, budget_reset_at=$15, budget_id=$16,
                blocked=$17, updated_at=now() WHERE token=$1`,
		k.Token, k.KeyAlias, k.Spend, k.MaxBudget, marshalJSON(k.Metadata), k.Expires,
		k.Models, k.Teams, k.TeamID, k.UserID, marshalJSON(k.Permissions), k.TpmLimit,
		k.RpmLimit, k.MaxBudgetDuration, k.BudgetResetAt, k.BudgetID, k.Blocked)
	return err
}

func (s *PostgresStore) DeleteKeys(ctx context.Context, hashes []string) (int, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM verification_tokens WHERE token = ANY($1)`, hashes)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

func (s *PostgresStore) ListKeysByTeam(ctx context.Context, teamID string) ([]*Key, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+keyCols+` FROM verification_tokens WHERE team_id=$1`, teamID)
	if err != nil {
		return nil, err
	}
	return collectKeys(rows)
}

func (s *PostgresStore) ListKeysByUser(ctx context.Context, userID string) ([]*Key, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+keyCols+` FROM verification_tokens WHERE user_id=$1`, userID)
	if err != nil {
		return nil, err
	}
	return collectKeys(rows)
}

func (s *PostgresStore) ListAllKeys(ctx context.Context) ([]*Key, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+keyCols+` FROM verification_tokens`)
	if err != nil {
		return nil, err
	}
	return collectKeys(rows)
}

func collectKeys(rows pgx.Rows) ([]*Key, error) {
	defer rows.Close()
	var out []*Key
	for rows.Next() {
		k, err := scanKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *PostgresStore) AddKeySpend(ctx context.Context, tokenHash string, amount float64) (float64, error) {
	var spend float64
	err := s.pool.QueryRow(ctx,
		`UPDATE verification_tokens SET spend = spend + $2, updated_at=now() WHERE token=$1 RETURNING spend`,
		tokenHash, amount).Scan(&spend)
	return spend, err
}

// ---------- Users ----------

const userCols = `user_id, user_email, user_role, spend, max_budget, models, teams, metadata, budget_id, tpm_limit, rpm_limit, created_at, updated_at`

func scanUser(row pgx.Row) (*User, error) {
	var u User
	var metadata []byte
	var models, teams []string
	err := row.Scan(&u.UserID, &u.UserEmail, &u.UserRole, &u.Spend, &u.MaxBudget, &models, &teams, &metadata, &u.BudgetID, &u.TpmLimit, &u.RpmLimit, &u.CreatedAt, &u.UpdatedAt)
	if err != nil {
		return nil, err
	}
	u.Models = models
	u.Teams = teams
	unmarshalJSON(metadata, &u.Metadata)
	return &u, nil
}

func (s *PostgresStore) CreateUser(ctx context.Context, u *User) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO users (`+userCols+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,now(),now())`,
		u.UserID, u.UserEmail, u.UserRole, u.Spend, u.MaxBudget, u.Models, u.Teams, marshalJSON(u.Metadata), u.BudgetID, u.TpmLimit, u.RpmLimit)
	return err
}

func (s *PostgresStore) GetUser(ctx context.Context, userID string) (*User, error) {
	return scanUser(s.pool.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE user_id=$1`, userID))
}

func (s *PostgresStore) UpdateUser(ctx context.Context, u *User) error {
	_, err := s.pool.Exec(ctx, `UPDATE users SET user_email=$2, user_role=$3, spend=$4, max_budget=$5,
                models=$6, teams=$7, metadata=$8, budget_id=$9, tpm_limit=$10, rpm_limit=$11, updated_at=now() WHERE user_id=$1`,
		u.UserID, u.UserEmail, u.UserRole, u.Spend, u.MaxBudget, u.Models, u.Teams, marshalJSON(u.Metadata), u.BudgetID, u.TpmLimit, u.RpmLimit)
	return err
}

func (s *PostgresStore) DeleteUser(ctx context.Context, userID string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM users WHERE user_id=$1`, userID)
	return err
}

func (s *PostgresStore) AddUserSpend(ctx context.Context, userID string, amount float64) error {
	_, err := s.pool.Exec(ctx, `UPDATE users SET spend = spend + $2, updated_at=now() WHERE user_id=$1`, userID, amount)
	return err
}

// ---------- Teams ----------

const teamCols = `team_id, team_alias, organization_id, spend, max_budget, models, members, metadata,
        tpm_limit, rpm_limit, budget_id, budget_duration, budget_reset_at, blocked, created_at, updated_at`

func scanTeam(row pgx.Row) (*Team, error) {
	var t Team
	var members, metadata []byte
	var models []string
	var resetAt *time.Time
	err := row.Scan(&t.TeamID, &t.TeamAlias, &t.OrgID, &t.Spend, &t.MaxBudget, &models, &members, &metadata,
		&t.TpmLimit, &t.RpmLimit, &t.BudgetID, &t.BudgetDuration, &resetAt, &t.Blocked, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return nil, err
	}
	t.Models = models
	t.BudgetResetAt = resetAt
	unmarshalJSON(members, &t.Members)
	unmarshalJSON(metadata, &t.Metadata)
	return &t, nil
}

func (s *PostgresStore) CreateTeam(ctx context.Context, t *Team) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO teams (`+teamCols+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,now(),now())`,
		t.TeamID, t.TeamAlias, t.OrgID, t.Spend, t.MaxBudget, t.Models, marshalJSON(t.Members),
		marshalJSON(t.Metadata), t.TpmLimit, t.RpmLimit, t.BudgetID, t.BudgetDuration, t.BudgetResetAt, t.Blocked)
	return err
}

func (s *PostgresStore) GetTeam(ctx context.Context, teamID string) (*Team, error) {
	return scanTeam(s.pool.QueryRow(ctx, `SELECT `+teamCols+` FROM teams WHERE team_id=$1`, teamID))
}

func (s *PostgresStore) UpdateTeam(ctx context.Context, t *Team) error {
	_, err := s.pool.Exec(ctx, `UPDATE teams SET team_alias=$2, organization_id=$3, spend=$4, max_budget=$5,
                models=$6, members=$7, metadata=$8, tpm_limit=$9, rpm_limit=$10, budget_id=$11, budget_duration=$12,
                budget_reset_at=$13, blocked=$14, updated_at=now() WHERE team_id=$1`,
		t.TeamID, t.TeamAlias, t.OrgID, t.Spend, t.MaxBudget, t.Models, marshalJSON(t.Members),
		marshalJSON(t.Metadata), t.TpmLimit, t.RpmLimit, t.BudgetID, t.BudgetDuration, t.BudgetResetAt, t.Blocked)
	return err
}

func (s *PostgresStore) DeleteTeams(ctx context.Context, teamIDs []string) (int, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM teams WHERE team_id = ANY($1)`, teamIDs)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

func (s *PostgresStore) ListTeams(ctx context.Context) ([]*Team, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+teamCols+` FROM teams`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Team
	for rows.Next() {
		t, err := scanTeam(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *PostgresStore) AddTeamSpend(ctx context.Context, teamID string, amount float64) error {
	_, err := s.pool.Exec(ctx, `UPDATE teams SET spend = spend + $2, updated_at=now() WHERE team_id=$1`, teamID, amount)
	return err
}

// ---------- Organizations ----------

const orgCols = `organization_id, organization_alias, spend, max_budget, models, members, metadata, budget_id, created_at, updated_at`

func scanOrg(row pgx.Row) (*Organization, error) {
	var o Organization
	var members, metadata []byte
	var models []string
	err := row.Scan(&o.OrganizationID, &o.OrganizationAlias, &o.Spend, &o.MaxBudget, &models, &members, &metadata, &o.BudgetID, &o.CreatedAt, &o.UpdatedAt)
	if err != nil {
		return nil, err
	}
	o.Models = models
	unmarshalJSON(members, &o.Members)
	unmarshalJSON(metadata, &o.Metadata)
	return &o, nil
}

func (s *PostgresStore) CreateOrg(ctx context.Context, o *Organization) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO organizations (`+orgCols+`) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,now(),now())`,
		o.OrganizationID, o.OrganizationAlias, o.Spend, o.MaxBudget, o.Models, marshalJSON(o.Members), marshalJSON(o.Metadata), o.BudgetID)
	return err
}

func (s *PostgresStore) GetOrg(ctx context.Context, orgID string) (*Organization, error) {
	return scanOrg(s.pool.QueryRow(ctx, `SELECT `+orgCols+` FROM organizations WHERE organization_id=$1`, orgID))
}

func (s *PostgresStore) UpdateOrg(ctx context.Context, o *Organization) error {
	_, err := s.pool.Exec(ctx, `UPDATE organizations SET organization_alias=$2, spend=$3, max_budget=$4,
                models=$5, members=$6, metadata=$7, budget_id=$8, updated_at=now() WHERE organization_id=$1`,
		o.OrganizationID, o.OrganizationAlias, o.Spend, o.MaxBudget, o.Models, marshalJSON(o.Members), marshalJSON(o.Metadata), o.BudgetID)
	return err
}

func (s *PostgresStore) DeleteOrg(ctx context.Context, orgID string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM organizations WHERE organization_id=$1`, orgID)
	return err
}

func (s *PostgresStore) ListOrgs(ctx context.Context) ([]*Organization, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+orgCols+` FROM organizations`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Organization
	for rows.Next() {
		o, err := scanOrg(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *PostgresStore) AddOrgSpend(ctx context.Context, orgID string, amount float64) error {
	_, err := s.pool.Exec(ctx, `UPDATE organizations SET spend = spend + $2, updated_at=now() WHERE organization_id=$1`, orgID, amount)
	return err
}

// ---------- Budgets ----------

func (s *PostgresStore) CreateBudget(ctx context.Context, b *Budget) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO budgets (budget_id, max_budget, soft_budget, budget_duration, budget_reset_at, created_at, updated_at)
                VALUES ($1,$2,$3,$4,$5,now(),now())`, b.BudgetID, b.MaxBudget, b.SoftBudget, b.BudgetDuration, b.BudgetResetAt)
	return err
}

func (s *PostgresStore) GetBudget(ctx context.Context, budgetID string) (*Budget, error) {
	var b Budget
	err := s.pool.QueryRow(ctx, `SELECT budget_id, max_budget, soft_budget, budget_duration, budget_reset_at, created_at, updated_at FROM budgets WHERE budget_id=$1`, budgetID).
		Scan(&b.BudgetID, &b.MaxBudget, &b.SoftBudget, &b.BudgetDuration, &b.BudgetResetAt, &b.CreatedAt, &b.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &b, nil
}

func (s *PostgresStore) UpdateBudget(ctx context.Context, b *Budget) error {
	_, err := s.pool.Exec(ctx, `UPDATE budgets SET max_budget=$2, soft_budget=$3, budget_duration=$4, budget_reset_at=$5, updated_at=now() WHERE budget_id=$1`,
		b.BudgetID, b.MaxBudget, b.SoftBudget, b.BudgetDuration, b.BudgetResetAt)
	return err
}

func (s *PostgresStore) DeleteBudget(ctx context.Context, budgetID string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM budgets WHERE budget_id=$1`, budgetID)
	return err
}

// ---------- Spend logs ----------

func (s *PostgresStore) InsertSpendLog(ctx context.Context, l *SpendLog) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO spend_logs (request_id, api_key, call_type, model, model_id, spend,
                total_tokens, prompt_tokens, completion_tokens, cache_read_input_tokens, start_time, end_time,
                completion_id, user_id, team_id, organization_id, key_alias, cache_hit, provider, request_tags, metadata)
                VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)`,
		l.RequestID, l.APIKey, l.CallType, l.Model, l.ModelID, l.Spend,
		l.TotalTokens, l.PromptTokens, l.CompletionTokens, l.CacheReadInputTokens, l.StartTime, l.EndTime,
		l.CompletionID, l.UserID, l.TeamID, l.OrgID, l.KeyAlias, l.CacheHit, l.Provider, l.RequestTags, marshalJSON(l.Metadata))
	return err
}

func (s *PostgresStore) QuerySpendLogs(ctx context.Context, f SpendLogsFilter) ([]*SpendLog, int, error) {
	where, args := buildSpendFilter(f)
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM spend_logs `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Limit <= 0 {
		f.Limit = 100
	}
	args = append(args, f.Limit, f.Offset)
	q := fmt.Sprintf(`SELECT request_id, api_key, call_type, model, model_id, spend,
                total_tokens, prompt_tokens, completion_tokens, cache_read_input_tokens, start_time, end_time,
                completion_id, user_id, team_id, organization_id, key_alias, cache_hit, provider, request_tags, metadata
                FROM spend_logs %s ORDER BY start_time DESC LIMIT $%d OFFSET $%d`, where, len(args)-1, len(args))
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []*SpendLog
	for rows.Next() {
		var l SpendLog
		var tags []string
		var metadata []byte
		if err := rows.Scan(&l.RequestID, &l.APIKey, &l.CallType, &l.Model, &l.ModelID, &l.Spend,
			&l.TotalTokens, &l.PromptTokens, &l.CompletionTokens, &l.CacheReadInputTokens, &l.StartTime, &l.EndTime,
			&l.CompletionID, &l.UserID, &l.TeamID, &l.OrgID, &l.KeyAlias, &l.CacheHit, &l.Provider, &tags, &metadata); err != nil {
			return nil, 0, err
		}
		l.RequestTags = tags
		unmarshalJSON(metadata, &l.Metadata)
		out = append(out, &l)
	}
	return out, total, rows.Err()
}

func buildSpendFilter(f SpendLogsFilter) (string, []any) {
	where := "WHERE TRUE"
	var args []any
	add := func(expr string, v any) {
		args = append(args, v)
		where += fmt.Sprintf(" AND %s = $%d", expr, len(args))
	}
	if f.APIKey != "" {
		add("api_key", f.APIKey)
	}
	if f.TeamID != "" {
		add("team_id", f.TeamID)
	}
	if f.UserID != "" {
		add("user_id", f.UserID)
	}
	if f.Model != "" {
		add("model", f.Model)
	}
	if f.StartTime != nil {
		args = append(args, *f.StartTime)
		where += fmt.Sprintf(" AND start_time >= $%d", len(args))
	}
	if f.EndTime != nil {
		args = append(args, *f.EndTime)
		where += fmt.Sprintf(" AND start_time <= $%d", len(args))
	}
	return where, args
}

func (s *PostgresStore) SpendByKeys(ctx context.Context, start, end *time.Time, limit int) ([]SpendAggregate, error) {
	return s.aggregate(ctx, "api_key", start, end, limit)
}

func (s *PostgresStore) SpendByModels(ctx context.Context, start, end *time.Time, limit int) ([]SpendAggregate, error) {
	return s.aggregate(ctx, "model", start, end, limit)
}

func (s *PostgresStore) SpendByProviders(ctx context.Context, start, end *time.Time, limit int) ([]SpendAggregate, error) {
	return s.aggregate(ctx, "provider", start, end, limit)
}

func (s *PostgresStore) aggregate(ctx context.Context, col string, start, end *time.Time, limit int) ([]SpendAggregate, error) {
	where, args := buildSpendFilter(SpendLogsFilter{StartTime: start, EndTime: end})
	if limit <= 0 {
		limit = 50
	}
	args = append(args, limit)
	q := fmt.Sprintf(`SELECT COALESCE(%s,'unknown') AS g, SUM(spend), COUNT(*) FROM spend_logs %s GROUP BY g ORDER BY SUM(spend) DESC LIMIT $%d`, col, where, len(args))
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SpendAggregate
	for rows.Next() {
		var a SpendAggregate
		if err := rows.Scan(&a.GroupID, &a.Spend, &a.Count); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *PostgresStore) TotalSpend(ctx context.Context, start, end *time.Time) (float64, error) {
	where, args := buildSpendFilter(SpendLogsFilter{StartTime: start, EndTime: end})
	var total float64
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(SUM(spend),0) FROM spend_logs `+where, args...).Scan(&total)
	return total, err
}

// ---------- Budget resets ----------

func (s *PostgresStore) ResetExpiredBudgets(ctx context.Context, now time.Time) (int, error) {
	n := 0
	tag, err := s.pool.Exec(ctx, `UPDATE verification_tokens SET spend=0,
                budget_reset_at = CASE WHEN max_budget_duration='1h' THEN now()+interval '1 hour'
                        WHEN max_budget_duration='1d' THEN now()+interval '1 day'
                        WHEN max_budget_duration='7d' THEN now()+interval '7 days'
                        WHEN max_budget_duration='30d' THEN now()+interval '30 days'
                        WHEN max_budget_duration='1mo' THEN now()+interval '30 days'
                        ELSE now()+interval '30 days' END
                WHERE budget_reset_at IS NOT NULL AND budget_reset_at <= $1`, now)
	if err == nil {
		n += int(tag.RowsAffected())
	}
	tag2, err2 := s.pool.Exec(ctx, `UPDATE teams SET spend=0, budget_reset_at = now()+interval '30 days'
                WHERE budget_reset_at IS NOT NULL AND budget_reset_at <= $1`, now)
	if err2 == nil {
		n += int(tag2.RowsAffected())
	}
	tag3, err3 := s.pool.Exec(ctx, `UPDATE users u SET spend=0 FROM budgets b
                WHERE u.budget_id = b.budget_id AND b.budget_reset_at IS NOT NULL AND b.budget_reset_at <= $1`, now)
	if err3 == nil {
		n += int(tag3.RowsAffected())
	}
	tag4, err4 := s.pool.Exec(ctx, `UPDATE budgets SET budget_reset_at = now()+interval '30 days'
                WHERE budget_reset_at IS NOT NULL AND budget_reset_at <= $1`, now)
	if err4 == nil {
		n += int(tag4.RowsAffected())
	}
	return n, nil
}

// ---------- Audit ----------

func (s *PostgresStore) InsertAuditLog(ctx context.Context, l *AuditLog) error {
	return s.pool.QueryRow(ctx, `INSERT INTO audit_logs (action, actor, object_type, object_id, payload)
                VALUES ($1,$2,$3,$4,$5) RETURNING id, created_at`, l.Action, l.Actor, l.ObjectType, l.ObjectID, marshalJSON(l.Payload)).
		Scan(&l.ID, &l.CreatedAt)
}

func (s *PostgresStore) ListAuditLogs(ctx context.Context, limit, offset int) ([]*AuditLog, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `SELECT id, action, actor, object_type, object_id, payload, created_at
                FROM audit_logs ORDER BY id DESC LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*AuditLog
	for rows.Next() {
		var l AuditLog
		var payload []byte
		if err := rows.Scan(&l.ID, &l.Action, &l.Actor, &l.ObjectType, &l.ObjectID, &payload, &l.CreatedAt); err != nil {
			return nil, err
		}
		unmarshalJSON(payload, &l.Payload)
		out = append(out, &l)
	}
	return out, rows.Err()
}
