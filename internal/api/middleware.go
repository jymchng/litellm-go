package api

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	litellmerr "github.com/jymchng/litellm-go/pkg/errors"

	"github.com/jymchng/litellm-go/internal/auth"
	"github.com/jymchng/litellm-go/internal/core"
)

// authHolder stores the resolved AuthContext in Fiber locals.
type authHolder struct{ ac *auth.AuthContext }

// registerMiddleware wires request-id, metrics, logging.
func (s *Server) registerMiddleware() {
	s.app.Use(func(c *fiber.Ctx) error {
		start := time.Now()
		s.metrics.InFlight.Inc()
		defer s.metrics.InFlight.Dec()

		reqID := c.Get("x-request-id")
		if reqID == "" {
			reqID = uuid.NewString()
		}
		c.Locals("request_id", reqID)
		c.Set("x-request-id", reqID)

		err := c.Next()

		route := routeLabel(c)
		status := fmt.Sprintf("%d", c.Response().StatusCode())
		s.metrics.RequestsTotal.WithLabelValues(route, status, "-", "-").Inc()
		s.log.Debug("http request",
			"method", c.Method(), "path", c.Path(), "status", c.Response().StatusCode(),
			"duration_ms", time.Since(start).Milliseconds(), "request_id", reqID)
		return err
	})
}

func routeLabel(c *fiber.Ctx) string {
	p := c.Path()
	for _, prefix := range []string{"/v1/chat/completions", "/v1/completions", "/v1/embeddings",
		"/v1/images/generations", "/v1/audio", "/v1/rerank", "/v1/models", "/chat/completions",
		"/key/", "/team/", "/user/", "/organization/", "/budget/", "/spend/", "/global/spend/"} {
		if strings.HasPrefix(p, prefix) {
			return prefix
		}
	}
	return p
}

// requestContext builds the core RequestContext from Fiber locals.
func (s *Server) requestContext(c *fiber.Ctx) *core.RequestContext {
	reqID, _ := c.Locals("request_id").(string)
	rc := &core.RequestContext{RequestID: reqID}
	if h, ok := c.Locals("auth").(*authHolder); ok && h != nil {
		rc.Auth = h.ac
		if h.ac != nil && h.ac.Key != nil {
			rc.TeamID = h.ac.Key.TeamID
		}
	}
	if md, ok := c.Locals("request_metadata").(map[string]any); ok {
		rc.Metadata = md
		rc.EndUser, _ = md["user"].(string)
		if tags, ok := md["tags"].([]any); ok {
			for _, t := range tags {
				if ts, ok := t.(string); ok {
					rc.Tags = append(rc.Tags, ts)
				}
			}
		}
		if teamID, ok := md["team_id"].(string); ok && rc.TeamID == "" {
			rc.TeamID = teamID
		}
		if lm, ok := md["litellm_metadata"].(map[string]any); ok {
			if o, ok := lm["organization_id"].(string); ok {
				rc.OrgID = o
			}
		}
	}
	if cc := c.Get("Cache-Control"); strings.Contains(strings.ToLower(cc), "no-store") {
		rc.CacheNoStore = true
	}
	if tags := c.Get("x-litellm-tags"); tags != "" {
		for _, t := range strings.Split(tags, ",") {
			if t = strings.TrimSpace(t); t != "" {
				rc.Tags = append(rc.Tags, t)
			}
		}
	}
	return rc
}

// handlerCtx returns the per-request context (with timeout) set by withTimeout.
func handlerCtx(c *fiber.Ctx) context.Context {
	if ctx, ok := c.Locals("ctx").(context.Context); ok && ctx != nil {
		return ctx
	}
	return c.Context()
}

// withTimeout wraps handlers with the configured request timeout.
func (s *Server) withTimeout(handler fiber.Handler) fiber.Handler {
	timeout := time.Duration(*s.cfg.LiteLLMSettings.RequestTimeout * float64(time.Second))
	return func(c *fiber.Ctx) error {
		ctx, cancel := context.WithTimeout(c.Context(), timeout)
		defer cancel()
		c.Locals("ctx", ctx)
		return handler(c)
	}
}

// requireAuth authenticates the request; when adminOnly, enforces admin.
func (s *Server) requireAuth(adminOnly bool) fiber.Handler {
	return func(c *fiber.Ctx) error {
		bearer, err := extractBearer(c)
		if err != nil {
			return writeError(c, err)
		}
		ac, err := s.auth.Authenticate(c.Context(), bearer)
		if err != nil {
			return writeError(c, err)
		}
		if adminOnly && s.auth.MasterKeyConfigured() && !ac.IsAdmin {
			return writeError(c, litellmerr.PermissionDenied("PermissionDeniedError: admin access required for %s.", c.Path()))
		}
		c.Locals("auth", &authHolder{ac: ac})
		return c.Next()
	}
}

func extractBearer(c *fiber.Ctx) (string, error) {
	header := c.Get("Authorization")
	if header == "" {
		if k := c.Get("x-api-key"); k != "" {
			return k, nil
		}
		return "", litellmerr.AuthenticationError("Authentication Error: No API key provided. Pass Authorization: Bearer <key>.")
	}
	parts := strings.SplitN(header, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "bearer") || parts[1] == "" {
		return "", litellmerr.AuthenticationError("Authentication Error: Malformed Authorization header. Expected 'Bearer <key>'.")
	}
	return strings.TrimSpace(parts[1]), nil
}
