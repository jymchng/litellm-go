package unit

import (
	"context"
	"testing"
	"time"

	"github.com/jymchng/litellm-go/internal/auth"
	"github.com/jymchng/litellm-go/internal/budget"
	"github.com/jymchng/litellm-go/internal/database"
	"github.com/jymchng/litellm-go/pkg/errors"
)

// Auth tests ported from tests/proxy_server auth behavior: master key admin,
// invalid key 401, expiry, blocking, model allowlist.
func TestAuthMasterKey(t *testing.T) {
	a := auth.NewAuthenticator("sk-master", database.NewMemoryStore())
	ac, err := a.Authenticate(context.Background(), "sk-master")
	if err != nil {
		t.Fatal(err)
	}
	if !ac.IsAdmin || ac.AuthType != "master_key" {
		t.Errorf("master key must be admin, got %+v", ac)
	}
}

func TestAuthInvalidKey(t *testing.T) {
	a := auth.NewAuthenticator("sk-master", database.NewMemoryStore())
	_, err := a.Authenticate(context.Background(), "sk-bogus")
	if err == nil {
		t.Fatal("expected 401")
	}
	e, ok := err.(*errors.LiteLLMError)
	if !ok || e.HTTPStatus != 401 {
		t.Errorf("expected 401, got %v", err)
	}
}

func TestAuthVirtualKeyLifecycle(t *testing.T) {
	store := database.NewMemoryStore()
	a := auth.NewAuthenticator("sk-master", store)
	plaintext, hash := auth.GenerateKey()
	if len(plaintext) < 20 || plaintext[:3] != "sk-" {
		t.Errorf("key format invalid: %q", plaintext)
	}
	err := store.CreateKey(context.Background(), &database.Key{Token: hash, Models: []string{"gpt-4o"}})
	if err != nil {
		t.Fatal(err)
	}
	ac, err := a.Authenticate(context.Background(), plaintext)
	if err != nil {
		t.Fatal(err)
	}
	if ac.AuthType != "virtual_key" || ac.IsAdmin {
		t.Errorf("virtual key context wrong: %+v", ac)
	}
	// Model allowlist: allowed model passes, others fail.
	if err := auth.CheckModelAccess(ac, "gpt-4o"); err != nil {
		t.Errorf("allowed model rejected: %v", err)
	}
	err = auth.CheckModelAccess(ac, "claude-3-5-sonnet")
	if err == nil {
		t.Error("non-allowed model must be rejected")
	}
	// Block the key -> 401
	ac.Key.Blocked = true
	_ = store.UpdateKey(context.Background(), ac.Key)
	a.InvalidateKeyCache(hash)
	_, err = a.Authenticate(context.Background(), plaintext)
	if err == nil {
		t.Error("blocked key must fail auth")
	}
	// Expired key -> 401
	past := time.Now().Add(-time.Hour)
	expired := &database.Key{Token: auth.HashKey("sk-exp"), Expires: &past}
	_ = store.CreateKey(context.Background(), expired)
	if _, err := a.Authenticate(context.Background(), "sk-exp"); err == nil {
		t.Error("expired key must fail auth")
	}
}

func TestBudgetCheck(t *testing.T) {
	store := database.NewMemoryStore()
	key := &database.Key{Token: "h", Spend: 10.0, MaxBudget: ptrF(5.0)}
	_ = store.CreateKey(context.Background(), key)
	err := budget.Check(context.Background(), store, key, "", "", "")
	if err == nil {
		t.Fatal("over-budget key must be rejected")
	}
	e, ok := err.(*errors.LiteLLMError)
	if !ok || e.HTTPStatus != 429 {
		t.Errorf("budget exceeded must be 429, got %v", err)
	}
	// No limit -> pass
	key2 := &database.Key{Token: "h2", Spend: 100}
	if err := budget.Check(context.Background(), store, key2, "", "", ""); err != nil {
		t.Errorf("unlimited key must pass: %v", err)
	}
}

func ptrF(v float64) *float64 { return &v }
