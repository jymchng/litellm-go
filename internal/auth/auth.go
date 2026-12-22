// Package auth implements LiteLLM-compatible authentication and authorization:
// master key, virtual keys (hashed, never stored plaintext), expiry, blocking,
// model access control, and admin resolution.
package auth

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/jymchng/litellm-go/internal/database"
	"github.com/jymchng/litellm-go/pkg/errors"
	"github.com/jymchng/litellm-go/pkg/types"
	"github.com/jymchng/litellm-go/pkg/utils"
)

// Authenticator resolves bearer tokens to an AuthContext.
type Authenticator struct {
	masterKey string
	store     database.Store

	cacheMu  sync.RWMutex
	keyCache map[string]cacheEntry
	cacheTTL time.Duration
}

type cacheEntry struct {
	key     *database.Key
	fetched time.Time
}

// AuthContext carries the resolved identity through the request pipeline.
type AuthContext struct {
	AuthType string // "master_key" | "virtual_key"
	Token    string // raw bearer token (never logged)
	Hash     string // sha256 hash (used in logs)
	Key      *database.Key
	IsAdmin  bool
}

// NewAuthenticator builds the authenticator. masterKey may be empty (no auth
// mode like upstream when no master key is configured).
func NewAuthenticator(masterKey string, store database.Store) *Authenticator {
	return &Authenticator{
		masterKey: masterKey,
		store:     store,
		keyCache:  map[string]cacheEntry{},
		cacheTTL:  60 * time.Second,
	}
}

// MasterKeyConfigured reports whether authentication is enforced.
func (a *Authenticator) MasterKeyConfigured() bool { return a.masterKey != "" }

// GenerateKey returns (plaintext, hash).
func GenerateKey() (string, string) {
	plaintext := utils.RandomKey()
	return plaintext, types.SHA256Hex(plaintext)
}

// HashKey hashes a raw key for storage/lookup.
func HashKey(raw string) string { return types.SHA256Hex(raw) }

// ExtractBearer parses an Authorization header.
func ExtractBearer(header string) (string, error) {
	if header == "" {
		return "", errors.AuthenticationError("Authentication Error: No API key provided. Pass Authorization: Bearer <key>.")
	}
	parts := strings.SplitN(header, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "bearer") || parts[1] == "" {
		return "", errors.AuthenticationError("Authentication Error: Malformed Authorization header. Expected 'Bearer <key>'.")
	}
	return strings.TrimSpace(parts[1]), nil
}

// Authenticate resolves and validates a bearer token.
func (a *Authenticator) Authenticate(ctx context.Context, bearer string) (*AuthContext, error) {
	if a.masterKey == "" {
		// No master key configured: unauthenticated mode, like upstream.
		return &AuthContext{AuthType: "unauthenticated", Token: bearer}, nil
	}
	if bearer == a.masterKey {
		return &AuthContext{AuthType: "master_key", Token: bearer, Hash: HashKey(bearer), IsAdmin: true}, nil
	}
	hash := HashKey(bearer)
	key, err := a.lookup(ctx, hash)
	if err != nil {
		return nil, errors.AuthenticationError("Authentication Error: Invalid API key.")
	}
	now := time.Now()
	if key.Expires != nil && now.After(*key.Expires) {
		return nil, errors.AuthenticationError("Authentication Error: Expired API key.")
	}
	if key.Blocked {
		return nil, errors.AuthenticationError("Authentication Error: Blocked API key.")
	}
	isAdmin := false
	if key.UserID != "" {
		if user, err := a.store.GetUser(ctx, key.UserID); err == nil {
			isAdmin = user.UserRole == "proxy_admin"
		}
	}
	if v, ok := key.Permissions["admin"].(bool); ok && v {
		isAdmin = true
	}
	return &AuthContext{
		AuthType: "virtual_key",
		Token:    bearer,
		Hash:     hash,
		Key:      key,
		IsAdmin:  isAdmin,
	}, nil
}

// lookup fetches a key by hash, with a short-lived in-memory cache (mirrors
// upstream's cached-key behavior; Redis-cached keys handled by cache layer).
func (a *Authenticator) lookup(ctx context.Context, hash string) (*database.Key, error) {
	a.cacheMu.RLock()
	if e, ok := a.keyCache[hash]; ok && time.Since(e.fetched) < a.cacheTTL {
		a.cacheMu.RUnlock()
		return e.key, nil
	}
	a.cacheMu.RUnlock()
	key, err := a.store.GetKey(ctx, hash)
	if err != nil {
		return nil, err
	}
	a.cacheMu.Lock()
	a.keyCache[hash] = cacheEntry{key: key, fetched: time.Now()}
	a.cacheMu.Unlock()
	return key, nil
}

// InvalidateKeyCache drops a key from the cache (call after updates).
func (a *Authenticator) InvalidateKeyCache(hash string) {
	a.cacheMu.Lock()
	delete(a.keyCache, hash)
	a.cacheMu.Unlock()
}

// CheckModelAccess enforces the key's model allowlist (empty = all models).
func CheckModelAccess(ac *AuthContext, model string) error {
	if ac.Key == nil {
		return nil
	}
	if len(ac.Key.Models) == 0 {
		return nil
	}
	for _, m := range ac.Key.Models {
		if m == model {
			return nil
		}
	}
	return errors.PermissionDenied("PermissionDeniedError: API key does not have access to model %q. Allowed models: %v.", model, ac.Key.Models)
}

// RequireAdmin enforces admin access for management endpoints.
func RequireAdmin(ac *AuthContext) error {
	if !ac.IsAdmin {
		return errors.PermissionDenied("PermissionDeniedError: admin access required. Use the master key or a key belonging to a proxy_admin user.")
	}
	return nil
}

// ToRedactedJSON returns key info safe to return from management APIs
// (no plaintext key; token is the hash, matching upstream behavior).
func ToRedactedJSON(k *database.Key) map[string]any {
	b, _ := json.Marshal(k)
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return map[string]any{}
	}
	if _, ok := m["metadata"]; !ok {
		m["metadata"] = map[string]any{}
	}
	return m
}
