package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	litellmerr "github.com/jymchng/litellm-go/pkg/errors"
	"github.com/jymchng/litellm-go/pkg/utils"

	"github.com/jymchng/litellm-go/internal/auth"
	"github.com/jymchng/litellm-go/internal/budget"
	"github.com/jymchng/litellm-go/internal/database"
)

// keyGenerateRequest mirrors upstream GenerateKeyRequest.
type keyGenerateRequest struct {
	KeyAlias       string         `json:"key_alias"`
	Duration       string         `json:"duration,omitempty"` // "1h"/"30d" or ISO datetime
	Models         []string       `json:"models,omitempty"`
	Teams          []string       `json:"teams,omitempty"`
	TeamID         string         `json:"team_id,omitempty"`
	UserID         string         `json:"user_id,omitempty"`
	BudgetID       string         `json:"budget_id,omitempty"`
	BudgetDuration string         `json:"budget_duration,omitempty"`
	MaxBudget      *float64       `json:"max_budget,omitempty"`
	TpmLimit       *int           `json:"tpm_limit,omitempty"`
	RpmLimit       *int           `json:"rpm_limit,omitempty"`
	Metadata       map[string]any `json:"metadata,omitempty"`
	Permissions    map[string]any `json:"permissions,omitempty"`
	Tags           []string       `json:"tags,omitempty"`
}

func (s *Server) handleKeyGenerate(c *fiber.Ctx) error {
	var req keyGenerateRequest
	if len(c.Body()) > 0 {
		if err := json.Unmarshal(c.Body(), &req); err != nil {
			return writeError(c, litellmerr.BadRequest("Invalid JSON body: %v", err))
		}
	}
	// Validate team exists when specified.
	if req.TeamID != "" {
		if _, err := s.store.GetTeam(c.Context(), req.TeamID); err != nil {
			return writeError(c, litellmerr.BadRequest("BadRequestError: team_id %q does not exist.", req.TeamID))
		}
	}
	plaintext, hash := auth.GenerateKey()
	now := time.Now()
	key := &database.Key{
		Token:             hash,
		KeyAlias:          req.KeyAlias,
		Models:            req.Models,
		Teams:             req.Teams,
		TeamID:            req.TeamID,
		UserID:            req.UserID,
		BudgetID:          req.BudgetID,
		MaxBudget:         req.MaxBudget,
		TpmLimit:          req.TpmLimit,
		RpmLimit:          req.RpmLimit,
		Metadata:          req.Metadata,
		Permissions:       req.Permissions,
		MaxBudgetDuration: req.BudgetDuration,
	}
	if req.Duration != "" {
		if t, err := parseExpiry(req.Duration, now); err != nil {
			return writeError(c, litellmerr.BadRequest("BadRequestError: invalid duration %q: %v", req.Duration, err))
		} else {
			key.Expires = t
		}
	}
	if req.BudgetDuration != "" {
		key.BudgetResetAt = budget.NextResetAt(req.BudgetDuration, now)
	}
	if err := s.store.CreateKey(c.Context(), key); err != nil {
		return writeError(c, litellmerr.InternalError("failed to create key: %v", err))
	}
	s.audit(c, "key.generate", "key", hash, map[string]any{"alias": req.KeyAlias, "team_id": req.TeamID})
	resp := fiber.Map{
		"key":        plaintext,
		"expires":    key.Expires,
		"user_id":    key.UserID,
		"team_id":    key.TeamID,
		"max_budget": key.MaxBudget,
		"spend":      0.0,
		"token":      key.Token,
	}
	if key.BudgetID != "" {
		resp["budget_id"] = key.BudgetID
	}
	return c.JSON(resp)
}

func parseExpiry(v string, now time.Time) (*time.Time, error) {
	// ISO datetime?
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return &t, nil
	}
	// Duration form ("1h", "30d", "1mo")?
	if d, err := utils.ParseBudgetDuration(v); err == nil {
		t := now.Add(d)
		return &t, nil
	}
	return nil, fmt.Errorf("not a valid duration or RFC3339 datetime")
}

type keyUpdateRequest struct {
	Key            string         `json:"key,omitempty"`
	KeyAlias       string         `json:"key_alias,omitempty"`
	NewKeyAlias    *string        `json:"new_key_alias,omitempty"`
	MaxBudget      *float64       `json:"max_budget,omitempty"`
	Models         []string       `json:"models,omitempty"`
	TpmLimit       *int           `json:"tpm_limit,omitempty"`
	RpmLimit       *int           `json:"rpm_limit,omitempty"`
	Duration       string         `json:"duration,omitempty"`
	Metadata       map[string]any `json:"metadata,omitempty"`
	BudgetDuration string         `json:"budget_duration,omitempty"`
	Teams          []string       `json:"teams,omitempty"`
	UserID         string         `json:"user_id,omitempty"`
	Permissions    map[string]any `json:"permissions,omitempty"`
}

func (s *Server) handleKeyUpdate(c *fiber.Ctx) error {
	var req keyUpdateRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return writeError(c, litellmerr.BadRequest("Invalid JSON body: %v", err))
	}
	var key *database.Key
	var err error
	if req.Key != "" {
		key, err = s.lookupKey(c.Context(), req.Key)
	} else if req.KeyAlias != "" {
		key, err = s.lookupKeyByAlias(c.Context(), req.KeyAlias)
	} else {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'key' or 'key_alias' is required."))
	}
	if err != nil {
		return writeError(c, litellmerr.NotFoundError("KeyNotFoundError: key not found."))
	}
	if req.NewKeyAlias != nil {
		key.KeyAlias = *req.NewKeyAlias
	} else if req.KeyAlias != "" {
		key.KeyAlias = req.KeyAlias
	}
	key.MaxBudget = req.MaxBudget
	key.Models = req.Models
	key.TpmLimit = req.TpmLimit
	key.RpmLimit = req.RpmLimit
	key.Metadata = req.Metadata
	key.Permissions = req.Permissions
	if len(req.Teams) > 0 {
		key.Teams = req.Teams
	}
	if req.UserID != "" {
		key.UserID = req.UserID
	}
	if req.Duration != "" {
		if t, err := parseExpiry(req.Duration, time.Now()); err == nil {
			key.Expires = t
		}
	}
	if req.BudgetDuration != "" {
		key.MaxBudgetDuration = req.BudgetDuration
		key.BudgetResetAt = budget.NextResetAt(req.BudgetDuration, time.Now())
	}
	if err := s.store.UpdateKey(c.Context(), key); err != nil {
		return writeError(c, litellmerr.InternalError("failed to update key: %v", err))
	}
	s.auth.InvalidateKeyCache(key.Token)
	s.audit(c, "key.update", "key", key.Token, nil)
	return c.JSON(fiber.Map{"updated_key": auth.ToRedactedJSON(key)})
}

// lookupKey accepts either a plaintext key or a token hash.
func (s *Server) lookupKey(ctx context.Context, key string) (*database.Key, error) {
	if k, err := s.store.GetKey(ctx, key); err == nil {
		return k, nil
	}
	return s.store.GetKey(ctx, auth.HashKey(key))
}

// lookupKeyByAlias finds the first key with the given alias.
func (s *Server) lookupKeyByAlias(ctx context.Context, alias string) (*database.Key, error) {
	keys, err := s.store.ListAllKeys(ctx)
	if err != nil {
		return nil, err
	}
	for _, k := range keys {
		if k.KeyAlias == alias {
			return k, nil
		}
	}
	return nil, database.ErrNotFound
}

type keyDeleteRequest struct {
	Keys []string `json:"keys"`
}

func (s *Server) handleKeyDelete(c *fiber.Ctx) error {
	var req keyDeleteRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return writeError(c, litellmerr.BadRequest("Invalid JSON body: %v", err))
	}
	if len(req.Keys) == 0 {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'keys' list is required."))
	}
	deleted := []string{}
	for _, k := range req.Keys {
		hash := k
		if _, err := s.store.GetKey(c.Context(), k); err != nil {
			hash = auth.HashKey(k)
		}
		n, err := s.store.DeleteKeys(c.Context(), []string{hash})
		if err == nil && n > 0 {
			deleted = append(deleted, hash)
			s.auth.InvalidateKeyCache(hash)
		}
	}
	s.audit(c, "key.delete", "key", strings.Join(deleted, ","), nil)
	return c.JSON(fiber.Map{"deleted_keys": deleted, "key_ids": deleted})
}

func (s *Server) handleKeyBlock(block bool) fiber.Handler {
	return func(c *fiber.Ctx) error {
		var req struct {
			Key  string   `json:"key"`
			Keys []string `json:"keys"`
		}
		if err := json.Unmarshal(c.Body(), &req); err != nil {
			return writeError(c, litellmerr.BadRequest("Invalid JSON body: %v", err))
		}
		keys := req.Keys
		if req.Key != "" {
			keys = append(keys, req.Key)
		}
		if len(keys) == 0 {
			return writeError(c, litellmerr.BadRequest("BadRequestError: 'key' or 'keys' is required."))
		}
		updated := []string{}
		for _, k := range keys {
			key, err := s.lookupKey(c.Context(), k)
			if err != nil {
				continue
			}
			key.Blocked = block
			if err := s.store.UpdateKey(c.Context(), key); err == nil {
				s.auth.InvalidateKeyCache(key.Token)
				updated = append(updated, key.Token)
			}
		}
		s.audit(c, map[bool]string{true: "key.block", false: "key.unblock"}[block], "key", strings.Join(updated, ","), nil)
		return c.JSON(fiber.Map{"keys": updated, "blocked": block})
	}
}

func (s *Server) handleKeyInfo(c *fiber.Ctx) error {
	keyParam := c.Query("key")
	if keyParam == "" {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'key' query param is required."))
	}
	key, err := s.lookupKey(c.Context(), keyParam)
	if err != nil {
		return writeError(c, litellmerr.NotFoundError("KeyNotFoundError: key not found."))
	}
	return c.JSON(fiber.Map{"key": key.Token, "info": auth.ToRedactedJSON(key)})
}

// audit writes an audit log entry (best-effort).
func (s *Server) audit(c *fiber.Ctx, action, objectType, objectID string, payload map[string]any) {
	if s.store == nil {
		return
	}
	actor := "master"
	if h, ok := c.Locals("auth").(*authHolder); ok && h != nil && h.ac != nil && h.ac.Hash != "" {
		actor = h.ac.Hash
	}
	_ = s.store.InsertAuditLog(c.Context(), &database.AuditLog{
		Action: action, Actor: actor, ObjectType: objectType, ObjectID: objectID, Payload: payload,
	})
}
