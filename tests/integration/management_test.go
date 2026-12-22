package integration

import (
	"encoding/json"
	"strings"
	"testing"
)

// ---- Key management (port of tests/proxy_server/test_key_generate.py and
// related key lifecycle tests) ----

func TestKeyGenerateAndUse(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.do(t, "POST", "/key/generate", MasterKey, map[string]any{
		"key_alias":  "ci-key",
		"models":     []string{"gpt-4o"},
		"max_budget": 100.0,
	}, nil)
	env.mustStatus(t, status, body, 200)
	resp := jsonMap(t, body)
	key := resp["key"].(string)
	if !strings.HasPrefix(key, "sk-") {
		t.Errorf("generated key format: %q", key)
	}
	if resp["spend"].(float64) != 0 {
		t.Errorf("initial spend = %v", resp["spend"])
	}
	if resp["max_budget"].(float64) != 100 {
		t.Errorf("max_budget = %v", resp["max_budget"])
	}
	// The plaintext key must work immediately.
	status, body = env.do(t, "POST", "/v1/chat/completions", key, map[string]any{
		"model":    "gpt-4o",
		"messages": []map[string]any{{"role": "user", "content": "hi"}},
	}, nil)
	env.mustStatus(t, status, body, 200)
	// /key/info returns the hash + info (never the plaintext).
	status, body = env.do(t, "GET", "/key/info?key="+key, MasterKey, nil, nil)
	env.mustStatus(t, status, body, 200)
	info := jsonMap(t, body)
	if info["key"] == key {
		t.Error("key/info must return the hash, not plaintext")
	}
	kinfo := info["info"].(map[string]any)
	if kinfo["key_alias"] != "ci-key" {
		t.Errorf("alias = %v", kinfo["key_alias"])
	}
	// Model restriction enforced: embeddings on a chat-only key -> 403.
	status, body = env.do(t, "POST", "/v1/embeddings", key, map[string]any{
		"model": "text-embedding-3-small",
		"input": "x",
	}, nil)
	if status != 403 {
		t.Errorf("restricted model status = %d, want 403; body=%s", status, body)
	}
}

func TestKeyUpdateDeleteLifecycle(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.do(t, "POST", "/key/generate", MasterKey, map[string]any{"key_alias": "life"}, nil)
	key := jsonMap(t, body)["key"].(string)
	// Update max_budget
	status, body = env.do(t, "POST", "/key/update", MasterKey, map[string]any{
		"key": key, "max_budget": 42.0, "key_alias": "renamed",
	}, nil)
	env.mustStatus(t, status, body, 200)
	updated := jsonMap(t, body)["updated_key"].(map[string]any)
	if updated["max_budget"].(float64) != 42 {
		t.Errorf("updated max_budget = %v", updated["max_budget"])
	}
	// Delete the key -> subsequent use is 401.
	status, body = env.do(t, "POST", "/key/delete", MasterKey, map[string]any{"keys": []string{key}}, nil)
	env.mustStatus(t, status, body, 200)
	if n := len(jsonMap(t, body)["deleted_keys"].([]any)); n != 1 {
		t.Errorf("deleted_keys = %d", n)
	}
	status, body = env.do(t, "POST", "/v1/chat/completions", key, map[string]any{
		"model": "gpt-4o", "messages": []map[string]any{{"role": "user", "content": "x"}},
	}, nil)
	env.mustStatus(t, status, body, 401)
}

func TestKeyBlockUnblock(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.do(t, "POST", "/key/generate", MasterKey, nil, nil)
	key := jsonMap(t, body)["key"].(string)
	status, body = env.do(t, "POST", "/key/block", MasterKey, map[string]any{"key": key}, nil)
	env.mustStatus(t, status, body, 200)
	status, _ = env.do(t, "POST", "/v1/chat/completions", key, map[string]any{
		"model": "gpt-4o", "messages": []map[string]any{{"role": "user", "content": "x"}},
	}, nil)
	if status != 401 {
		t.Errorf("blocked key status = %d, want 401", status)
	}
	status, body = env.do(t, "POST", "/key/unblock", MasterKey, map[string]any{"key": key}, nil)
	env.mustStatus(t, status, body, 200)
	status, _ = env.do(t, "POST", "/v1/chat/completions", key, map[string]any{
		"model": "gpt-4o", "messages": []map[string]any{{"role": "user", "content": "x"}},
	}, nil)
	if status != 200 {
		t.Errorf("unblocked key status = %d, want 200", status)
	}
}

// Budget enforcement (port of budget tests: exceeding max_budget -> 429).
func TestBudgetExceeded429(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.do(t, "POST", "/key/generate", MasterKey, map[string]any{"max_budget": 0.0}, nil)
	env.mustStatus(t, status, body, 200)
	key := jsonMap(t, body)["key"].(string)
	status, body = env.do(t, "POST", "/v1/chat/completions", key, map[string]any{
		"model": "gpt-4o", "messages": []map[string]any{{"role": "user", "content": "x"}},
	}, nil)
	env.mustStatus(t, status, body, 429)
	if !strings.Contains(body, "Budget") && !strings.Contains(body, "budget") {
		t.Errorf("budget error body = %s", body)
	}
}

// RPM rate limiting per key (port of parallel request limiter tests).
func TestKeyRPMLimit(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.do(t, "POST", "/key/generate", MasterKey, map[string]any{"rpm_limit": 2}, nil)
	key := jsonMap(t, body)["key"].(string)
	req := map[string]any{"model": "gpt-4o", "messages": []map[string]any{{"role": "user", "content": "x"}}}
	for i := 0; i < 2; i++ {
		status, _ = env.do(t, "POST", "/v1/chat/completions", key, req, nil)
		if status != 200 {
			t.Fatalf("request %d = %d, want 200", i+1, status)
		}
	}
	status, body = env.do(t, "POST", "/v1/chat/completions", key, req, nil)
	env.mustStatus(t, status, body, 429)
	if !strings.Contains(body, "rpm") {
		t.Errorf("rpm error body = %s", body)
	}
}

// ---- Teams (port of tests/proxy_server/test_team_management.py) ----

func TestTeamLifecycle(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.do(t, "POST", "/team/new", MasterKey, map[string]any{
		"team_alias":         "eng",
		"members_with_roles": []map[string]any{{"user_id": "u1", "role": "admin"}},
		"max_budget":         500.0,
	}, nil)
	env.mustStatus(t, status, body, 200)
	teamID := jsonMap(t, body)["team_id"].(string)
	if teamID == "" {
		t.Fatal("team_id missing")
	}
	// Key bound to the team inherits team budget.
	status, body = env.do(t, "POST", "/key/generate", MasterKey, map[string]any{"team_id": teamID}, nil)
	key := jsonMap(t, body)["key"].(string)
	env.do(t, "POST", "/v1/chat/completions", key, map[string]any{
		"model": "gpt-4o", "messages": []map[string]any{{"role": "user", "content": "team spend"}},
	}, nil)
	status, body = env.do(t, "GET", "/team/info?team_id="+teamID, MasterKey, nil, nil)
	env.mustStatus(t, status, body, 200)
	info := jsonMap(t, body)
	if info["team_id"] != teamID {
		t.Errorf("team_info id = %v", info["team_id"])
	}
	tinfo := info["team_info"].(map[string]any)
	if len(tinfo["members"].([]any)) != 1 {
		t.Errorf("members = %v", tinfo["members"])
	}
	keys := info["keys"].([]any)
	if len(keys) != 1 {
		t.Errorf("team keys = %d", len(keys))
	}
	if tinfo["spend"].(float64) <= 0 {
		t.Errorf("team spend not tracked: %v", tinfo["spend"])
	}
	// Deleting the team deletes its keys.
	status, body = env.do(t, "POST", "/team/delete", MasterKey, map[string]any{"team_ids": []string{teamID}}, nil)
	env.mustStatus(t, status, body, 200)
	status, _ = env.do(t, "POST", "/v1/chat/completions", key, map[string]any{
		"model": "gpt-4o", "messages": []map[string]any{{"role": "user", "content": "x"}},
	}, nil)
	if status != 401 {
		t.Errorf("team key after team delete = %d, want 401", status)
	}
}

func TestTeamUpdateAddsMember(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.do(t, "POST", "/team/new", MasterKey, map[string]any{"team_alias": "t2"}, nil)
	teamID := jsonMap(t, body)["team_id"].(string)
	status, body = env.do(t, "POST", "/team/update", MasterKey, map[string]any{
		"team_id":            teamID,
		"members_with_roles": []map[string]any{{"user_id": "u9", "role": "user"}},
	}, nil)
	env.mustStatus(t, status, body, 200)
	team := jsonMap(t, body)
	if len(team["members"].([]any)) != 1 {
		t.Errorf("members after update = %v", team["members"])
	}
}

// ---- Users ----

func TestUserNewGeneratesKey(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.do(t, "POST", "/user/new", MasterKey, map[string]any{
		"user_email": "dev@example.com", "user_role": "internal_user", "max_budget": 25.0,
	}, nil)
	env.mustStatus(t, status, body, 200)
	resp := jsonMap(t, body)
	userID := resp["user_id"].(string)
	key := resp["key"].(string)
	if !strings.HasPrefix(key, "sk-") {
		t.Errorf("user key missing: %s", body)
	}
	// The user key works for inference.
	status, _ = env.do(t, "POST", "/v1/chat/completions", key, map[string]any{
		"model": "gpt-4o", "messages": []map[string]any{{"role": "user", "content": "x"}},
	}, nil)
	if status != 200 {
		t.Errorf("user key chat status = %d", status)
	}
	// /user/info
	status, body = env.do(t, "GET", "/user/info?user_id="+userID, MasterKey, nil, nil)
	env.mustStatus(t, status, body, 200)
	info := jsonMap(t, body)
	uinfo := info["user_info"].(map[string]any)
	if uinfo["user_role"] != "internal_user" {
		t.Errorf("user_role = %v", uinfo["user_role"])
	}
	if len(info["keys"].([]any)) != 1 {
		t.Errorf("user keys = %v", info["keys"])
	}
}

// ---- Organizations ----

func TestOrganizationLifecycle(t *testing.T) {
	env := newTestEnv(t)
	status, body := env.do(t, "POST", "/organization/new", MasterKey, map[string]any{
		"organization_alias": "acme", "models": []string{"gpt-4o"},
	}, nil)
	env.mustStatus(t, status, body, 200)
	orgID := jsonMap(t, body)["organization_id"].(string)
	status, body = env.do(t, "GET", "/organization/info?organization_id="+orgID, MasterKey, nil, nil)
	env.mustStatus(t, status, body, 200)
	info := jsonMap(t, body)["organization_info"].(map[string]any)
	if info["organization_alias"] != "acme" {
		t.Errorf("alias = %v", info["organization_alias"])
	}
	status, _ = env.do(t, "POST", "/organization/delete", MasterKey, map[string]any{"organization_ids": []string{orgID}}, nil)
	if status != 200 {
		t.Errorf("org delete = %d", status)
	}
}

// ---- Global spend aggregates ----

func TestGlobalSpendAggregates(t *testing.T) {
	env := newTestEnv(t)
	env.do(t, "POST", "/v1/chat/completions", MasterKey, map[string]any{
		"model": "gpt-4o", "messages": []map[string]any{{"role": "user", "content": "agg"}},
	}, nil)
	status, body := env.do(t, "GET", "/global/spend/keys", MasterKey, nil, nil)
	env.mustStatus(t, status, body, 200)
	arr := mustArray(t, body)
	if len(arr) != 1 {
		t.Fatalf("spend by keys = %d entries", len(arr))
	}
	e := arr[0].(map[string]any)
	if e["spend"].(float64) <= 0 {
		t.Errorf("spend = %v", e["spend"])
	}
	status, body = env.do(t, "GET", "/global/spend/models", MasterKey, nil, nil)
	env.mustStatus(t, status, body, 200)
	if len(mustArray(t, body)) != 1 {
		t.Error("spend by models expected 1 entry")
	}
}

func mustArray(t *testing.T, body string) []any {
	t.Helper()
	var arr []any
	if err := json.Unmarshal([]byte(body), &arr); err != nil {
		t.Fatalf("not an array: %s", body)
	}
	return arr
}
