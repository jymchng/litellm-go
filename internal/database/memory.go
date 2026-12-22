package database

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// MemoryStore implements Store in-process. Used when no database_url is
// configured (master-key-only mode, like upstream) and by tests.
type MemoryStore struct {
	mu      sync.RWMutex
	keys    map[string]*Key
	users   map[string]*User
	teams   map[string]*Team
	orgs    map[string]*Organization
	budgets map[string]*Budget
	logs    []*SpendLog
	audits  []*AuditLog
	nextID  int64
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		keys:    map[string]*Key{},
		users:   map[string]*User{},
		teams:   map[string]*Team{},
		orgs:    map[string]*Organization{},
		budgets: map[string]*Budget{},
	}
}

func (s *MemoryStore) Ping(ctx context.Context) error { return nil }
func (s *MemoryStore) Close()                         {}

func (s *MemoryStore) copyKey(k *Key) *Key {
	c := *k
	return &c
}

// ---------- Keys ----------

func (s *MemoryStore) CreateKey(_ context.Context, k *Key) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.keys[k.Token]; ok {
		return fmt.Errorf("key already exists")
	}
	now := time.Now()
	k.CreatedAt = now
	k.UpdatedAt = now
	s.keys[k.Token] = k
	return nil
}

func (s *MemoryStore) GetKey(_ context.Context, tokenHash string) (*Key, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	k, ok := s.keys[tokenHash]
	if !ok {
		return nil, ErrNotFound
	}
	return s.copyKey(k), nil
}

func (s *MemoryStore) UpdateKey(_ context.Context, k *Key) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.keys[k.Token]; !ok {
		return ErrNotFound
	}
	k.UpdatedAt = time.Now()
	s.keys[k.Token] = k
	return nil
}

func (s *MemoryStore) DeleteKeys(_ context.Context, hashes []string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, h := range hashes {
		if _, ok := s.keys[h]; ok {
			delete(s.keys, h)
			n++
		}
	}
	return n, nil
}

func (s *MemoryStore) ListKeysByTeam(_ context.Context, teamID string) ([]*Key, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*Key
	for _, k := range s.keys {
		if k.TeamID == teamID {
			out = append(out, s.copyKey(k))
		}
	}
	return out, nil
}

func (s *MemoryStore) ListKeysByUser(_ context.Context, userID string) ([]*Key, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*Key
	for _, k := range s.keys {
		if k.UserID == userID {
			out = append(out, s.copyKey(k))
		}
	}
	return out, nil
}

func (s *MemoryStore) ListAllKeys(_ context.Context) ([]*Key, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Key, 0, len(s.keys))
	for _, k := range s.keys {
		out = append(out, s.copyKey(k))
	}
	return out, nil
}

func (s *MemoryStore) AddKeySpend(_ context.Context, tokenHash string, amount float64) (float64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k, ok := s.keys[tokenHash]
	if !ok {
		return 0, ErrNotFound
	}
	k.Spend += amount
	k.UpdatedAt = time.Now()
	return k.Spend, nil
}

// ---------- Users ----------

func (s *MemoryStore) CreateUser(_ context.Context, u *User) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[u.UserID]; ok {
		return fmt.Errorf("user already exists")
	}
	now := time.Now()
	u.CreatedAt = now
	u.UpdatedAt = now
	s.users[u.UserID] = u
	return nil
}

func (s *MemoryStore) GetUser(_ context.Context, userID string) (*User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u, ok := s.users[userID]
	if !ok {
		return nil, ErrNotFound
	}
	c := *u
	return &c, nil
}

func (s *MemoryStore) UpdateUser(_ context.Context, u *User) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[u.UserID]; !ok {
		return ErrNotFound
	}
	u.UpdatedAt = time.Now()
	s.users[u.UserID] = u
	return nil
}

func (s *MemoryStore) DeleteUser(_ context.Context, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[userID]; !ok {
		return ErrNotFound
	}
	delete(s.users, userID)
	return nil
}

func (s *MemoryStore) AddUserSpend(_ context.Context, userID string, amount float64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[userID]
	if !ok {
		return ErrNotFound
	}
	u.Spend += amount
	return nil
}

// ---------- Teams ----------

func (s *MemoryStore) CreateTeam(_ context.Context, t *Team) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.teams[t.TeamID]; ok {
		return fmt.Errorf("team already exists")
	}
	now := time.Now()
	t.CreatedAt = now
	t.UpdatedAt = now
	s.teams[t.TeamID] = t
	return nil
}

func (s *MemoryStore) GetTeam(_ context.Context, teamID string) (*Team, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.teams[teamID]
	if !ok {
		return nil, ErrNotFound
	}
	c := *t
	return &c, nil
}

func (s *MemoryStore) UpdateTeam(_ context.Context, t *Team) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.teams[t.TeamID]; !ok {
		return ErrNotFound
	}
	t.UpdatedAt = time.Now()
	s.teams[t.TeamID] = t
	return nil
}

func (s *MemoryStore) DeleteTeams(_ context.Context, teamIDs []string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, id := range teamIDs {
		if _, ok := s.teams[id]; ok {
			delete(s.teams, id)
			n++
		}
	}
	return n, nil
}

func (s *MemoryStore) ListTeams(_ context.Context) ([]*Team, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Team, 0, len(s.teams))
	for _, t := range s.teams {
		c := *t
		out = append(out, &c)
	}
	return out, nil
}

func (s *MemoryStore) AddTeamSpend(_ context.Context, teamID string, amount float64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.teams[teamID]
	if !ok {
		return ErrNotFound
	}
	t.Spend += amount
	return nil
}

// ---------- Organizations ----------

func (s *MemoryStore) CreateOrg(_ context.Context, o *Organization) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.orgs[o.OrganizationID]; ok {
		return fmt.Errorf("organization already exists")
	}
	now := time.Now()
	o.CreatedAt = now
	o.UpdatedAt = now
	s.orgs[o.OrganizationID] = o
	return nil
}

func (s *MemoryStore) GetOrg(_ context.Context, orgID string) (*Organization, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	o, ok := s.orgs[orgID]
	if !ok {
		return nil, ErrNotFound
	}
	c := *o
	return &c, nil
}

func (s *MemoryStore) UpdateOrg(_ context.Context, o *Organization) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.orgs[o.OrganizationID]; !ok {
		return ErrNotFound
	}
	o.UpdatedAt = time.Now()
	s.orgs[o.OrganizationID] = o
	return nil
}

func (s *MemoryStore) DeleteOrg(_ context.Context, orgID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.orgs[orgID]; !ok {
		return ErrNotFound
	}
	delete(s.orgs, orgID)
	return nil
}

func (s *MemoryStore) ListOrgs(_ context.Context) ([]*Organization, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Organization, 0, len(s.orgs))
	for _, o := range s.orgs {
		c := *o
		out = append(out, &c)
	}
	return out, nil
}

func (s *MemoryStore) AddOrgSpend(_ context.Context, orgID string, amount float64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.orgs[orgID]
	if !ok {
		return ErrNotFound
	}
	o.Spend += amount
	return nil
}

// ---------- Budgets ----------

func (s *MemoryStore) CreateBudget(_ context.Context, b *Budget) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.budgets[b.BudgetID] = b
	return nil
}

func (s *MemoryStore) GetBudget(_ context.Context, budgetID string) (*Budget, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, ok := s.budgets[budgetID]
	if !ok {
		return nil, ErrNotFound
	}
	c := *b
	return &c, nil
}

func (s *MemoryStore) UpdateBudget(_ context.Context, b *Budget) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.budgets[b.BudgetID] = b
	return nil
}

func (s *MemoryStore) DeleteBudget(_ context.Context, budgetID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.budgets, budgetID)
	return nil
}

// ---------- Spend logs ----------

func (s *MemoryStore) InsertSpendLog(_ context.Context, l *SpendLog) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logs = append(s.logs, l)
	if len(s.logs) > 100000 {
		s.logs = s.logs[len(s.logs)-100000:]
	}
	return nil
}

func matchLog(l *SpendLog, f SpendLogsFilter) bool {
	if f.APIKey != "" && l.APIKey != f.APIKey {
		return false
	}
	if f.TeamID != "" && l.TeamID != f.TeamID {
		return false
	}
	if f.UserID != "" && l.UserID != f.UserID {
		return false
	}
	if f.Model != "" && l.Model != f.Model {
		return false
	}
	if f.StartTime != nil && l.StartTime.Before(*f.StartTime) {
		return false
	}
	if f.EndTime != nil && l.StartTime.After(*f.EndTime) {
		return false
	}
	return true
}

func (s *MemoryStore) QuerySpendLogs(_ context.Context, f SpendLogsFilter) ([]*SpendLog, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var matched []*SpendLog
	for _, l := range s.logs {
		if matchLog(l, f) {
			matched = append(matched, l)
		}
	}
	total := len(matched)
	if f.Limit <= 0 {
		f.Limit = 100
	}
	start := f.Offset
	if start > total {
		start = total
	}
	end := start + f.Limit
	if end > total {
		end = total
	}
	out := make([]*SpendLog, 0, end-start)
	if end < start {
		end = start
	}
	// newest first
	for i := total - 1 - start; i >= total-1-end+1 && i >= 0; i-- {
		out = append(out, s.logs[i])
	}
	return out, total, nil
}

func inWindow(t time.Time, start, end *time.Time) bool {
	if start != nil && t.Before(*start) {
		return false
	}
	if end != nil && t.After(*end) {
		return false
	}
	return true
}

func (s *MemoryStore) SpendByKeys(_ context.Context, start, end *time.Time, limit int) ([]SpendAggregate, error) {
	return s.aggregate(func(l *SpendLog) string { return l.APIKey }, start, end, limit)
}

func (s *MemoryStore) SpendByModels(_ context.Context, start, end *time.Time, limit int) ([]SpendAggregate, error) {
	return s.aggregate(func(l *SpendLog) string { return l.Model }, start, end, limit)
}

func (s *MemoryStore) SpendByProviders(_ context.Context, start, end *time.Time, limit int) ([]SpendAggregate, error) {
	return s.aggregate(func(l *SpendLog) string { return l.Provider }, start, end, limit)
}

func (s *MemoryStore) aggregate(key func(*SpendLog) string, start, end *time.Time, limit int) ([]SpendAggregate, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m := map[string]*SpendAggregate{}
	for _, l := range s.logs {
		if !inWindow(l.StartTime, start, end) {
			continue
		}
		g := key(l)
		if g == "" {
			g = "unknown"
		}
		a, ok := m[g]
		if !ok {
			a = &SpendAggregate{GroupID: g}
			m[g] = a
		}
		a.Spend += l.Spend
		a.Count++
	}
	out := make([]SpendAggregate, 0, len(m))
	for _, a := range m {
		out = append(out, *a)
	}
	// sort desc by spend
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].Spend > out[i].Spend {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *MemoryStore) TotalSpend(_ context.Context, start, end *time.Time) (float64, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var total float64
	for _, l := range s.logs {
		if inWindow(l.StartTime, start, end) {
			total += l.Spend
		}
	}
	return total, nil
}

// ---------- Budget resets ----------

func (s *MemoryStore) ResetExpiredBudgets(_ context.Context, now time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, k := range s.keys {
		if k.BudgetResetAt != nil && k.BudgetResetAt.Before(now) {
			k.Spend = 0
			k.BudgetResetAt = nextReset(k.MaxBudgetDuration, now)
			n++
		}
	}
	for _, t := range s.teams {
		if t.BudgetResetAt != nil && t.BudgetResetAt.Before(now) {
			t.Spend = 0
			t.BudgetResetAt = nextReset(t.BudgetDuration, now)
			n++
		}
	}
	for _, b := range s.budgets {
		if b.BudgetResetAt != nil && b.BudgetResetAt.Before(now) {
			b.BudgetResetAt = nextReset(b.BudgetDuration, now)
			n++
		}
	}
	return n, nil
}

func nextReset(duration string, now time.Time) *time.Time {
	d, err := parseDurationHelper(duration)
	if err != nil {
		t := now.Add(30 * 24 * time.Hour)
		return &t
	}
	t := now.Add(d)
	return &t
}

func parseDurationHelper(s string) (time.Duration, error) {
	var n int
	unit := byte('d')
	_, err := fmt.Sscanf(s, "%d%c", &n, &unit)
	if err != nil {
		return 0, err
	}
	switch unit {
	case 'h':
		return time.Duration(n) * time.Hour, nil
	case 'd':
		return time.Duration(n) * 24 * time.Hour, nil
	case 'w':
		return time.Duration(n) * 7 * 24 * time.Hour, nil
	case 'm':
		return time.Duration(n) * time.Minute, nil
	default:
		return 30 * 24 * time.Hour, nil
	}
}

// ---------- Audit ----------

func (s *MemoryStore) InsertAuditLog(_ context.Context, l *AuditLog) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	l.ID = s.nextID
	l.CreatedAt = time.Now()
	s.audits = append(s.audits, l)
	return nil
}

func (s *MemoryStore) ListAuditLogs(_ context.Context, limit, offset int) ([]*AuditLog, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if limit <= 0 {
		limit = 100
	}
	var out []*AuditLog
	total := len(s.audits)
	for i := total - 1 - offset; i >= 0 && len(out) < limit; i-- {
		out = append(out, s.audits[i])
	}
	return out, nil
}
