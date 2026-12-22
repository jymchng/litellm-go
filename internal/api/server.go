// Package api assembles the Fiber HTTP server: middleware, routes, and
// handlers for the OpenAI-compatible model APIs and the LiteLLM management
// APIs.
package api

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/recover"

	litellmerr "github.com/jymchng/litellm-go/pkg/errors"

	"github.com/jymchng/litellm-go/internal/auth"
	"github.com/jymchng/litellm-go/internal/config"
	"github.com/jymchng/litellm-go/internal/core"
	"github.com/jymchng/litellm-go/internal/database"
	"github.com/jymchng/litellm-go/internal/observability"
	"github.com/jymchng/litellm-go/internal/router"
)

// Server is the HTTP transport layer.
type Server struct {
	app     *fiber.App
	cfg     *config.Config
	core    *core.Service
	auth    *auth.Authenticator
	store   database.Store
	router  *router.Router
	metrics *observability.Metrics
	log     *slog.Logger
	Version string
	Started time.Time
}

// New builds the Fiber app with all middleware and routes.
func New(cfg *config.Config, svc *core.Service, auther *auth.Authenticator, store database.Store, r *router.Router, metrics *observability.Metrics, log *slog.Logger, version string) *Server {
	app := fiber.New(fiber.Config{
		AppName:               "litellm-go",
		ServerHeader:          "litellm-go",
		ReadTimeout:           120 * time.Second,
		WriteTimeout:          0, // streaming must not be cut off
		IdleTimeout:           120 * time.Second,
		BodyLimit:             100 * 1024 * 1024, // 100MB like upstream
		DisableStartupMessage: true,
		ErrorHandler:          defaultErrorHandler,
	})
	s := &Server{
		app: app, cfg: cfg, core: svc, auth: auther, store: store,
		router: r, metrics: metrics, log: log, Version: version, Started: time.Now(),
	}
	app.Use(recover.New(recover.Config{EnableStackTrace: false}))
	s.registerMiddleware()
	s.registerRoutes()
	return s
}

func defaultErrorHandler(c *fiber.Ctx, err error) error {
	code := fiber.StatusInternalServerError
	if e, ok := err.(*fiber.Error); ok {
		code = e.Code
	}
	return c.Status(code).JSON(fiber.Map{
		"error": fiber.Map{"message": err.Error(), "type": "internal_error", "code": fmt.Sprintf("%d", code)},
	})
}

func (s *Server) App() *fiber.App { return s.app }

// writeError maps pkg/errors errors to the OpenAI error envelope.
func writeError(c *fiber.Ctx, err error) error {
	if e, ok := err.(*litellmerr.LiteLLMError); ok {
		return c.Status(e.HTTPStatus).JSON(e.Body())
	}
	return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
		"error": fiber.Map{"message": err.Error(), "type": "internal_error", "code": "500"},
	})
}
