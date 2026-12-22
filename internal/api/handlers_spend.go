package api

import (
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/jymchng/litellm-go/internal/auth"
	"github.com/jymchng/litellm-go/internal/database"
	litellmerr "github.com/jymchng/litellm-go/pkg/errors"
)

func parseTimeQuery(v string) (*time.Time, error) {
	if v == "" {
		return nil, nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, v); err == nil {
			return &t, nil
		}
	}
	return nil, litellmerr.BadRequest("BadRequestError: invalid datetime %q (use RFC3339 or YYYY-MM-DD).", v)
}

// handleSpendLogs implements GET /spend/logs. Admins see everything; key
// holders only see their own key's logs (upstream parity).
func (s *Server) handleSpendLogs(c *fiber.Ctx) error {
	f := database.SpendLogsFilter{}
	var err error
	if f.StartTime, err = parseTimeQuery(c.Query("start_time")); err != nil {
		return writeError(c, err)
	}
	if f.EndTime, err = parseTimeQuery(c.Query("end_time")); err != nil {
		return writeError(c, err)
	}
	f.APIKey = c.Query("api_key")
	f.TeamID = c.Query("team_id")
	f.UserID = c.Query("user_id")
	f.Model = c.Query("model")

	page := 1
	size := 100
	if v := c.Query("page"); v != "" {
		if _, err := fmtSscan(v, &page); err != nil {
			return writeError(c, litellmerr.BadRequest("BadRequestError: invalid page."))
		}
	}
	if v := c.Query("size"); v != "" {
		if _, err := fmtSscan(v, &size); err != nil {
			return writeError(c, litellmerr.BadRequest("BadRequestError: invalid size."))
		}
	}
	f.Limit = size
	f.Offset = (page - 1) * size

	// Non-admin callers may only read their own key's logs.
	if h, ok := c.Locals("auth").(*authHolder); ok && h != nil && h.ac != nil {
		if h.ac.AuthType == "virtual_key" && h.ac.Hash != "" {
			if f.APIKey != "" && f.APIKey != h.ac.Hash {
				return writeError(c, litellmerr.PermissionDenied("PermissionDeniedError: cannot query spend logs for another key."))
			}
			f.APIKey = h.ac.Hash
		} else if h.ac.AuthType == "unauthenticated" {
			return writeError(c, auth.RequireAdmin(h.ac))
		}
	}
	logs, total, err := s.store.QuerySpendLogs(c.Context(), f)
	if err != nil {
		return writeError(c, litellmerr.InternalError("failed to query spend logs: %v", err))
	}
	if logs == nil {
		logs = []*database.SpendLog{}
	}
	totalPages := (total + size - 1) / size
	if totalPages < 1 {
		totalPages = 1
	}
	return c.JSON(fiber.Map{
		"results": logs,
		"metadata": fiber.Map{
			"total_count":  total,
			"total_pages":  totalPages,
			"current_page": page,
			"page_size":    size,
		},
	})
}

func fmtSscan(v string, out *int) (int, error) {
	return fmtSscanf(v, out)
}

func (s *Server) handleSpendCalc(c *fiber.Ctx) error {
	var start, end *time.Time
	var err error
	if start, err = parseTimeQuery(c.Query("start_date")); err != nil {
		return writeError(c, err)
	}
	if end, err = parseTimeQuery(c.Query("end_date")); err != nil {
		return writeError(c, err)
	}
	apiKey := c.Query("api_key")
	if apiKey != "" {
		if key, err := s.lookupKey(c.Context(), apiKey); err == nil {
			apiKey = key.Token
		}
	}
	total, err := s.store.TotalSpend(c.Context(), start, end)
	if err != nil {
		return writeError(c, litellmerr.InternalError("failed to compute spend: %v", err))
	}
	return c.JSON(fiber.Map{"spend": total})
}

func (s *Server) handleGlobalSpendLogs(c *fiber.Ctx) error {
	limit := 10
	if v := c.Query("limit"); v != "" {
		_, _ = fmtSscanf(v, &limit)
	}
	logs, _, err := s.store.QuerySpendLogs(c.Context(), database.SpendLogsFilter{Limit: limit})
	if err != nil {
		return writeError(c, litellmerr.InternalError("failed to query spend logs: %v", err))
	}
	if logs == nil {
		logs = []*database.SpendLog{}
	}
	return c.JSON(logs)
}

// handleGlobalSpendBy implements /global/spend/keys, /global/spend/models and
// /global/spend/provider aggregations.
func (s *Server) handleGlobalSpendBy(groupBy string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		var start, end *time.Time
		var err error
		if start, err = parseTimeQuery(c.Query("start_date")); err != nil {
			return writeError(c, err)
		}
		if end, err = parseTimeQuery(c.Query("end_date")); err != nil {
			return writeError(c, err)
		}
		limit := 50
		if v := c.Query("limit"); v != "" {
			_, _ = fmtSscanf(v, &limit)
		}
		var aggs []database.SpendAggregate
		switch groupBy {
		case "key":
			aggs, err = s.store.SpendByKeys(c.Context(), start, end, limit)
		case "model":
			aggs, err = s.store.SpendByModels(c.Context(), start, end, limit)
		case "provider":
			aggs, err = s.store.SpendByProviders(c.Context(), start, end, limit)
		}
		if err != nil {
			return writeError(c, litellmerr.InternalError("failed to aggregate spend: %v", err))
		}
		out := []fiber.Map{}
		for _, a := range aggs {
			out = append(out, fiber.Map{
				"key":            a.GroupID,
				"spend":          a.Spend,
				"total_requests": a.Count,
			})
		}
		return c.JSON(out)
	}
}
