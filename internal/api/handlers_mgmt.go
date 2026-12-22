package api

import (
	"encoding/json"
	"time"

	"github.com/gofiber/fiber/v2"

	litellmerr "github.com/jymchng/litellm-go/pkg/errors"
	"github.com/jymchng/litellm-go/pkg/utils"

	"github.com/jymchng/litellm-go/internal/auth"
	"github.com/jymchng/litellm-go/internal/budget"
	"github.com/jymchng/litellm-go/internal/database"
)

// ---------- Teams ----------

type teamMemberInput struct {
	UserID string `json:"user_id"`
	Role   string `json:"role"`
}

type teamRequest struct {
	TeamID                string            `json:"team_id,omitempty"`
	TeamAlias             string            `json:"team_alias,omitempty"`
	OrganizationID        string            `json:"organization_id,omitempty"`
	TeamMemberPermissions []any             `json:"team_member_permissions,omitempty"`
	MembersWithRoles      []teamMemberInput `json:"members_with_roles,omitempty"`
	Metadata              map[string]any    `json:"metadata,omitempty"`
	TpmLimit              *int              `json:"tpm_limit,omitempty"`
	RpmLimit              *int              `json:"rpm_limit,omitempty"`
	MaxBudget             *float64          `json:"max_budget,omitempty"`
	Models                []string          `json:"models,omitempty"`
	BudgetID              string            `json:"budget_id,omitempty"`
	BudgetDuration        string            `json:"budget_duration,omitempty"`
}

func (s *Server) handleTeamNew(c *fiber.Ctx) error {
	var req teamRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return writeError(c, litellmerr.BadRequest("Invalid JSON body: %v", err))
	}
	team := &database.Team{
		TeamID:         utils.RandomHex(16),
		TeamAlias:      req.TeamAlias,
		OrgID:          req.OrganizationID,
		Models:         req.Models,
		Metadata:       req.Metadata,
		TpmLimit:       req.TpmLimit,
		RpmLimit:       req.RpmLimit,
		MaxBudget:      req.MaxBudget,
		BudgetID:       req.BudgetID,
		BudgetDuration: req.BudgetDuration,
	}
	now := time.Now()
	for _, m := range req.MembersWithRoles {
		role := m.Role
		if role == "" {
			role = "user"
		}
		team.Members = append(team.Members, database.TeamMember{UserID: m.UserID, Role: role, CreatedAt: now})
	}
	if req.BudgetDuration != "" {
		team.BudgetResetAt = budget.NextResetAt(req.BudgetDuration, now)
	}
	if err := s.store.CreateTeam(c.Context(), team); err != nil {
		return writeError(c, litellmerr.InternalError("failed to create team: %v", err))
	}
	s.audit(c, "team.new", "team", team.TeamID, nil)
	return c.JSON(teamToJSON(team))
}

func teamToJSON(t *database.Team) fiber.Map {
	return fiber.Map{
		"team_id":         t.TeamID,
		"team_alias":      t.TeamAlias,
		"organization_id": t.OrgID,
		"spend":           t.Spend,
		"max_budget":      t.MaxBudget,
		"models":          t.Models,
		"members":         t.Members,
		"metadata":        t.Metadata,
		"tpm_limit":       t.TpmLimit,
		"rpm_limit":       t.RpmLimit,
		"budget_id":       t.BudgetID,
		"budget_duration": t.BudgetDuration,
		"budget_reset_at": t.BudgetResetAt,
		"blocked":         t.Blocked,
		"created_at":      t.CreatedAt,
		"updated_at":      t.UpdatedAt,
	}
}

func (s *Server) handleTeamUpdate(c *fiber.Ctx) error {
	var req teamRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return writeError(c, litellmerr.BadRequest("Invalid JSON body: %v", err))
	}
	if req.TeamID == "" {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'team_id' is required."))
	}
	team, err := s.store.GetTeam(c.Context(), req.TeamID)
	if err != nil {
		return writeError(c, litellmerr.NotFoundError("TeamNotFoundError: team %q not found.", req.TeamID))
	}
	if req.TeamAlias != "" {
		team.TeamAlias = req.TeamAlias
	}
	team.MaxBudget = req.MaxBudget
	team.Models = req.Models
	team.TpmLimit = req.TpmLimit
	team.RpmLimit = req.RpmLimit
	team.Metadata = req.Metadata
	team.BudgetID = req.BudgetID
	if req.OrganizationID != "" {
		team.OrgID = req.OrganizationID
	}
	if len(req.MembersWithRoles) > 0 {
		now := time.Now()
		for _, m := range req.MembersWithRoles {
			role := m.Role
			if role == "" {
				role = "user"
			}
			team.Members = append(team.Members, database.TeamMember{UserID: m.UserID, Role: role, CreatedAt: now})
		}
	}
	if req.BudgetDuration != "" {
		team.BudgetDuration = req.BudgetDuration
		team.BudgetResetAt = budget.NextResetAt(req.BudgetDuration, time.Now())
	}
	if err := s.store.UpdateTeam(c.Context(), team); err != nil {
		return writeError(c, litellmerr.InternalError("failed to update team: %v", err))
	}
	s.audit(c, "team.update", "team", team.TeamID, nil)
	return c.JSON(teamToJSON(team))
}

func (s *Server) handleTeamDelete(c *fiber.Ctx) error {
	var req struct {
		TeamIDs []string `json:"team_ids"`
	}
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return writeError(c, litellmerr.BadRequest("Invalid JSON body: %v", err))
	}
	if len(req.TeamIDs) == 0 {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'team_ids' is required."))
	}
	// Delete keys belonging to the teams (upstream behavior).
	deletedKeys := []string{}
	for _, teamID := range req.TeamIDs {
		keys, err := s.store.ListKeysByTeam(c.Context(), teamID)
		if err == nil {
			for _, k := range keys {
				if _, err := s.store.DeleteKeys(c.Context(), []string{k.Token}); err == nil {
					deletedKeys = append(deletedKeys, k.Token)
					s.auth.InvalidateKeyCache(k.Token)
				}
			}
		}
	}
	n, err := s.store.DeleteTeams(c.Context(), req.TeamIDs)
	if err != nil {
		return writeError(c, litellmerr.InternalError("failed to delete teams: %v", err))
	}
	s.audit(c, "team.delete", "team", joinStrings(req.TeamIDs), nil)
	return c.JSON(fiber.Map{"deleted_keys": deletedKeys, "deleted_teams": n})
}

func joinStrings(xs []string) string {
	out := ""
	for i, x := range xs {
		if i > 0 {
			out += ","
		}
		out += x
	}
	return out
}

func (s *Server) handleTeamInfo(c *fiber.Ctx) error {
	teamID := c.Query("team_id")
	if teamID == "" {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'team_id' query param is required (use /team/list for all teams)."))
	}
	team, err := s.store.GetTeam(c.Context(), teamID)
	if err != nil {
		return writeError(c, litellmerr.NotFoundError("TeamNotFoundError: team %q not found.", teamID))
	}
	keys, _ := s.store.ListKeysByTeam(c.Context(), teamID)
	if keys == nil {
		keys = []*database.Key{}
	}
	return c.JSON(fiber.Map{
		"team_id":   team.TeamID,
		"team_info": teamToJSON(team),
		"keys":      keys,
	})
}

func (s *Server) handleTeamList(c *fiber.Ctx) error {
	teams, err := s.store.ListTeams(c.Context())
	if err != nil {
		return writeError(c, litellmerr.InternalError("failed to list teams: %v", err))
	}
	out := []fiber.Map{}
	for _, t := range teams {
		out = append(out, teamToJSON(t))
	}
	return c.JSON(out)
}

// ---------- Users ----------

type userRequest struct {
	UserID         string         `json:"user_id,omitempty"`
	UserEmail      string         `json:"user_email,omitempty"`
	UserRole       string         `json:"user_role,omitempty"`
	Teams          []string       `json:"teams,omitempty"`
	MaxBudget      *float64       `json:"max_budget,omitempty"`
	Metadata       map[string]any `json:"metadata,omitempty"`
	TpmLimit       *int           `json:"tpm_limit,omitempty"`
	RpmLimit       *int           `json:"rpm_limit,omitempty"`
	Models         []string       `json:"models,omitempty"`
	BudgetID       string         `json:"budget_id,omitempty"`
	BudgetDuration string         `json:"budget_duration,omitempty"`
	Duration       string         `json:"duration,omitempty"`
	GenerateKey    *bool          `json:"generate_key,omitempty"`
	KeyAlias       string         `json:"key_alias,omitempty"`
}

func (s *Server) handleUserNew(c *fiber.Ctx) error {
	var req userRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return writeError(c, litellmerr.BadRequest("Invalid JSON body: %v", err))
	}
	if req.UserID == "" && req.UserEmail == "" {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'user_id' or 'user_email' is required."))
	}
	userID := req.UserID
	if userID == "" {
		userID = utils.RandomHex(16)
	}
	user := &database.User{
		UserID:    userID,
		UserEmail: req.UserEmail,
		UserRole:  req.UserRole,
		MaxBudget: req.MaxBudget,
		Models:    req.Models,
		Teams:     req.Teams,
		Metadata:  req.Metadata,
		BudgetID:  req.BudgetID,
		TpmLimit:  req.TpmLimit,
		RpmLimit:  req.RpmLimit,
	}
	if err := s.store.CreateUser(c.Context(), user); err != nil {
		return writeError(c, litellmerr.BadRequest("BadRequestError: user %q already exists.", userID))
	}
	s.audit(c, "user.new", "user", userID, nil)
	resp := fiber.Map{
		"user_id":    user.UserID,
		"user_email": user.UserEmail,
		"user_role":  user.UserRole,
		"max_budget": user.MaxBudget,
		"spend":      user.Spend,
	}
	generate := true
	if req.GenerateKey != nil {
		generate = *req.GenerateKey
	}
	if generate {
		plaintext, hash := auth.GenerateKey()
		key := &database.Key{
			Token:     hash,
			UserID:    userID,
			KeyAlias:  req.KeyAlias,
			MaxBudget: req.MaxBudget,
			Models:    req.Models,
			Teams:     req.Teams,
			TpmLimit:  req.TpmLimit,
			RpmLimit:  req.RpmLimit,
			Metadata:  req.Metadata,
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
		if err := s.store.CreateKey(c.Context(), key); err != nil {
			return writeError(c, litellmerr.InternalError("failed to create user key: %v", err))
		}
		resp["key"] = plaintext
		resp["expires"] = key.Expires
	}
	return c.JSON(resp)
}

func (s *Server) handleUserUpdate(c *fiber.Ctx) error {
	var req userRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return writeError(c, litellmerr.BadRequest("Invalid JSON body: %v", err))
	}
	if req.UserID == "" {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'user_id' is required."))
	}
	user, err := s.store.GetUser(c.Context(), req.UserID)
	if err != nil {
		return writeError(c, litellmerr.NotFoundError("UserNotFoundError: user %q not found.", req.UserID))
	}
	if req.UserEmail != "" {
		user.UserEmail = req.UserEmail
	}
	if req.UserRole != "" {
		user.UserRole = req.UserRole
	}
	user.MaxBudget = req.MaxBudget
	user.Models = req.Models
	user.TpmLimit = req.TpmLimit
	user.RpmLimit = req.RpmLimit
	user.Metadata = req.Metadata
	if len(req.Teams) > 0 {
		user.Teams = req.Teams
	}
	user.BudgetID = req.BudgetID
	if err := s.store.UpdateUser(c.Context(), user); err != nil {
		return writeError(c, litellmerr.InternalError("failed to update user: %v", err))
	}
	s.audit(c, "user.update", "user", user.UserID, nil)
	return c.JSON(fiber.Map{"user_id": user.UserID, "updated": true})
}

func (s *Server) handleUserDelete(c *fiber.Ctx) error {
	var req struct {
		UserIDs []string `json:"user_ids"`
	}
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return writeError(c, litellmerr.BadRequest("Invalid JSON body: %v", err))
	}
	if len(req.UserIDs) == 0 {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'user_ids' is required."))
	}
	deleted := []string{}
	deletedKeys := []string{}
	for _, userID := range req.UserIDs {
		keys, _ := s.store.ListKeysByUser(c.Context(), userID)
		for _, k := range keys {
			if _, err := s.store.DeleteKeys(c.Context(), []string{k.Token}); err == nil {
				deletedKeys = append(deletedKeys, k.Token)
			}
		}
		if err := s.store.DeleteUser(c.Context(), userID); err == nil {
			deleted = append(deleted, userID)
		}
	}
	s.audit(c, "user.delete", "user", joinStrings(deleted), nil)
	return c.JSON(fiber.Map{"deleted_users": deleted, "deleted_keys": deletedKeys})
}

func (s *Server) handleUserInfo(c *fiber.Ctx) error {
	userID := c.Query("user_id")
	if userID == "" {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'user_id' query param is required."))
	}
	user, err := s.store.GetUser(c.Context(), userID)
	if err != nil {
		return writeError(c, litellmerr.NotFoundError("UserNotFoundError: user %q not found.", userID))
	}
	keys, _ := s.store.ListKeysByUser(c.Context(), userID)
	if keys == nil {
		keys = []*database.Key{}
	}
	teams, _ := s.store.ListTeams(c.Context())
	userTeams := []fiber.Map{}
	for _, t := range teams {
		for _, m := range t.Members {
			if m.UserID == userID {
				userTeams = append(userTeams, teamToJSON(t))
			}
		}
	}
	return c.JSON(fiber.Map{
		"user_id":   user.UserID,
		"user_info": user,
		"keys":      keys,
		"teams":     userTeams,
	})
}

// ---------- Organizations ----------

type orgRequest struct {
	OrganizationID    string   `json:"organization_id,omitempty"`
	OrganizationAlias string   `json:"organization_alias,omitempty"`
	Models            []string `json:"models,omitempty"`
	Members           []struct {
		UserID string `json:"user_id"`
		Role   string `json:"role"`
	} `json:"members,omitempty"`
	BudgetID  string         `json:"budget_id,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	MaxBudget *float64       `json:"max_budget,omitempty"`
}

func (s *Server) handleOrgNew(c *fiber.Ctx) error {
	var req orgRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return writeError(c, litellmerr.BadRequest("Invalid JSON body: %v", err))
	}
	orgID := req.OrganizationID
	if orgID == "" {
		orgID = utils.RandomHex(16)
	}
	org := &database.Organization{
		OrganizationID:    orgID,
		OrganizationAlias: req.OrganizationAlias,
		Models:            req.Models,
		BudgetID:          req.BudgetID,
		Metadata:          req.Metadata,
		MaxBudget:         req.MaxBudget,
	}
	for _, m := range req.Members {
		role := m.Role
		if role == "" {
			role = "member"
		}
		org.Members = append(org.Members, database.OrganizationMember{UserID: m.UserID, Role: role, CreatedAt: time.Now()})
	}
	if err := s.store.CreateOrg(c.Context(), org); err != nil {
		return writeError(c, litellmerr.InternalError("failed to create organization: %v", err))
	}
	s.audit(c, "organization.new", "organization", orgID, nil)
	return c.JSON(orgToJSON(org))
}

func orgToJSON(o *database.Organization) fiber.Map {
	return fiber.Map{
		"organization_id":    o.OrganizationID,
		"organization_alias": o.OrganizationAlias,
		"spend":              o.Spend,
		"max_budget":         o.MaxBudget,
		"models":             o.Models,
		"members":            o.Members,
		"metadata":           o.Metadata,
		"budget_id":          o.BudgetID,
		"created_at":         o.CreatedAt,
		"updated_at":         o.UpdatedAt,
	}
}

func (s *Server) handleOrgUpdate(c *fiber.Ctx) error {
	var req orgRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return writeError(c, litellmerr.BadRequest("Invalid JSON body: %v", err))
	}
	orgID := req.OrganizationID
	if orgID == "" {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'organization_id' is required."))
	}
	org, err := s.store.GetOrg(c.Context(), orgID)
	if err != nil {
		return writeError(c, litellmerr.NotFoundError("OrganizationNotFoundError: organization %q not found.", orgID))
	}
	if req.OrganizationAlias != "" {
		org.OrganizationAlias = req.OrganizationAlias
	}
	org.Models = req.Models
	org.BudgetID = req.BudgetID
	org.Metadata = req.Metadata
	org.MaxBudget = req.MaxBudget
	for _, m := range req.Members {
		role := m.Role
		if role == "" {
			role = "member"
		}
		org.Members = append(org.Members, database.OrganizationMember{UserID: m.UserID, Role: role, CreatedAt: time.Now()})
	}
	if err := s.store.UpdateOrg(c.Context(), org); err != nil {
		return writeError(c, litellmerr.InternalError("failed to update organization: %v", err))
	}
	s.audit(c, "organization.update", "organization", orgID, nil)
	return c.JSON(orgToJSON(org))
}

func (s *Server) handleOrgDelete(c *fiber.Ctx) error {
	var req struct {
		OrganizationIDs []string `json:"organization_ids"`
	}
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return writeError(c, litellmerr.BadRequest("Invalid JSON body: %v", err))
	}
	if len(req.OrganizationIDs) == 0 {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'organization_ids' is required."))
	}
	deleted := []string{}
	for _, orgID := range req.OrganizationIDs {
		if err := s.store.DeleteOrg(c.Context(), orgID); err == nil {
			deleted = append(deleted, orgID)
		}
	}
	s.audit(c, "organization.delete", "organization", joinStrings(deleted), nil)
	return c.JSON(fiber.Map{"deleted_organizations": deleted})
}

func (s *Server) handleOrgInfo(c *fiber.Ctx) error {
	orgID := c.Query("organization_id")
	if orgID == "" {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'organization_id' query param is required."))
	}
	org, err := s.store.GetOrg(c.Context(), orgID)
	if err != nil {
		return writeError(c, litellmerr.NotFoundError("OrganizationNotFoundError: organization %q not found.", orgID))
	}
	return c.JSON(fiber.Map{
		"organization_id":   org.OrganizationID,
		"organization_info": orgToJSON(org),
	})
}

// ---------- Budgets ----------

type budgetRequest struct {
	BudgetID       string   `json:"budget_id,omitempty"`
	MaxBudget      *float64 `json:"max_budget,omitempty"`
	SoftBudget     *float64 `json:"soft_budget,omitempty"`
	BudgetDuration string   `json:"budget_duration,omitempty"`
}

func (s *Server) handleBudgetNew(c *fiber.Ctx) error {
	var req budgetRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return writeError(c, litellmerr.BadRequest("Invalid JSON body: %v", err))
	}
	b := &database.Budget{
		BudgetID:       req.BudgetID,
		MaxBudget:      req.MaxBudget,
		SoftBudget:     req.SoftBudget,
		BudgetDuration: req.BudgetDuration,
	}
	if b.BudgetID == "" {
		b.BudgetID = utils.RandomHex(16)
	}
	if req.BudgetDuration != "" {
		b.BudgetResetAt = budget.NextResetAt(req.BudgetDuration, time.Now())
	}
	if err := s.store.CreateBudget(c.Context(), b); err != nil {
		return writeError(c, litellmerr.InternalError("failed to create budget: %v", err))
	}
	s.audit(c, "budget.new", "budget", b.BudgetID, nil)
	return c.JSON(budgetToJSON(b))
}

func budgetToJSON(b *database.Budget) fiber.Map {
	return fiber.Map{
		"budget_id":       b.BudgetID,
		"max_budget":      b.MaxBudget,
		"soft_budget":     b.SoftBudget,
		"budget_duration": b.BudgetDuration,
		"budget_reset_at": b.BudgetResetAt,
	}
}

func (s *Server) handleBudgetUpdate(c *fiber.Ctx) error {
	var req budgetRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return writeError(c, litellmerr.BadRequest("Invalid JSON body: %v", err))
	}
	if req.BudgetID == "" {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'budget_id' is required."))
	}
	b, err := s.store.GetBudget(c.Context(), req.BudgetID)
	if err != nil {
		return writeError(c, litellmerr.NotFoundError("BudgetNotFoundError: budget %q not found.", req.BudgetID))
	}
	b.MaxBudget = req.MaxBudget
	b.SoftBudget = req.SoftBudget
	if req.BudgetDuration != "" {
		b.BudgetDuration = req.BudgetDuration
		b.BudgetResetAt = budget.NextResetAt(req.BudgetDuration, time.Now())
	}
	if err := s.store.UpdateBudget(c.Context(), b); err != nil {
		return writeError(c, litellmerr.InternalError("failed to update budget: %v", err))
	}
	return c.JSON(budgetToJSON(b))
}

func (s *Server) handleBudgetDelete(c *fiber.Ctx) error {
	var req budgetRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return writeError(c, litellmerr.BadRequest("Invalid JSON body: %v", err))
	}
	if req.BudgetID == "" {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'budget_id' is required."))
	}
	if err := s.store.DeleteBudget(c.Context(), req.BudgetID); err != nil {
		return writeError(c, litellmerr.NotFoundError("BudgetNotFoundError: budget %q not found.", req.BudgetID))
	}
	return c.JSON(fiber.Map{"deleted": req.BudgetID})
}

func (s *Server) handleBudgetInfo(c *fiber.Ctx) error {
	budgetID := c.Query("budget_id")
	if budgetID == "" {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'budget_id' query param is required."))
	}
	b, err := s.store.GetBudget(c.Context(), budgetID)
	if err != nil {
		return writeError(c, litellmerr.NotFoundError("BudgetNotFoundError: budget %q not found.", budgetID))
	}
	return c.JSON(budgetToJSON(b))
}
