package api

import (
	"context"
	"encoding/json"
	"time"

	"github.com/gofiber/fiber/v2"

	litellmerr "github.com/jymchng/litellm-go/pkg/errors"

	"github.com/jymchng/litellm-go/internal/config"
	"github.com/jymchng/litellm-go/internal/providers"
	"github.com/jymchng/litellm-go/internal/router"
)

func (s *Server) handleRoot(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{
		"status":      "ok",
		"service":     "litellm-go",
		"version":     s.Version,
		"uptime_secs": int64(time.Since(s.Started).Seconds()),
	})
}

func (s *Server) handleLiveliness(c *fiber.Ctx) error {
	return c.SendString("I'm alive!")
}

func (s *Server) handleReadiness(c *fiber.Ctx) error {
	ctx, cancel := context.WithTimeout(c.Context(), 3*time.Second)
	defer cancel()
	dbOK := false
	if s.store != nil {
		if err := s.store.Ping(ctx); err == nil {
			dbOK = true
		}
	}
	if !dbOK && s.cfg.GeneralSettings.DatabaseURL != "" {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"status": "unhealthy", "database": false,
		})
	}
	return c.JSON(fiber.Map{
		"status":        "ok",
		"database":      dbOK,
		"database_type": dbType(s.cfg),
	})
}

func (s *Server) handleHealth(c *fiber.Ctx) error {
	healthy := []map[string]any{}
	unhealthy := []map[string]any{}
	for _, group := range s.router.ModelGroups() {
		for _, d := range s.router.DeploymentsFor(group) {
			entry := map[string]any{
				"model":         group,
				"deployment_id": d.ID,
				"provider":      d.ProviderName,
				"model_id":      d.Config.Model,
			}
			ok, err := s.checkDeploymentHealth(d)
			if ok {
				healthy = append(healthy, entry)
			} else {
				entry["status"] = "unhealthy"
				if err != nil {
					entry["error"] = err.Error()
				}
				unhealthy = append(unhealthy, entry)
			}
		}
	}
	return c.JSON(fiber.Map{
		"healthy_count":       len(healthy),
		"unhealthy_count":     len(unhealthy),
		"healthy_endpoints":   healthy,
		"unhealthy_endpoints": unhealthy,
	})
}

// checkDeploymentHealth performs a lightweight provider check (models list);
// providers without a checkable endpoint are reported healthy (unknown).
func (s *Server) checkDeploymentHealth(d *router.Deployment) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := d.Provider.ListModels(ctx, &d.Config)
	if err != nil {
		if _, unsupported := err.(*providers.UnsupportedError); unsupported {
			return true, nil
		}
		return false, err
	}
	return true, nil
}

func (s *Server) handleListModels(c *fiber.Ctx) error {
	models := s.core.ListModels()
	return c.JSON(fiber.Map{"object": "list", "data": models})
}

func (s *Server) handleGetModel(c *fiber.Ctx) error {
	id := c.Params("model")
	for _, m := range s.core.ListModels() {
		if m.ID == id {
			return c.JSON(m)
		}
	}
	return writeError(c, litellmerr.NotFoundError("ModelError: model %q not found.", id))
}

// handleModelInfo returns the /model/info payload with provider credentials
// redacted (api_key is never returned, matching upstream security posture).
func (s *Server) handleModelInfo(c *fiber.Ctx) error {
	out := []map[string]any{}
	for _, group := range s.router.ModelGroups() {
		for _, d := range s.router.DeploymentsFor(group) {
			lp := map[string]any{"model": d.Config.LitellmModel}
			if d.Config.APIBase != "" {
				lp["api_base"] = d.Config.APIBase
			}
			if d.Config.APIVersion != "" {
				lp["api_version"] = d.Config.APIVersion
			}
			if d.RPM != nil {
				lp["rpm"] = *d.RPM
			}
			if d.TPM != nil {
				lp["tpm"] = *d.TPM
			}
			out = append(out, map[string]any{
				"model_name":     group,
				"litellm_params": lp,
				"model_info": map[string]any{
					"id":       d.ID,
					"provider": d.ProviderName,
					"mode":     "chat",
				},
			})
		}
	}
	return c.JSON(out)
}

func dbType(cfg *config.Config) string {
	if cfg.GeneralSettings.DatabaseURL != "" {
		return "postgres"
	}
	return "in-memory"
}

var _ = json.Marshal
