package api

import (
	"github.com/gofiber/fiber/v2"
)

// registerRoutes wires every endpoint (both /v1-prefixed and bare paths, like
// upstream which serves /chat/completions and /v1/chat/completions).
func (s *Server) registerRoutes() {
	// ---- health & ops (unauthenticated, like upstream) ----
	s.app.Get("/", s.handleRoot)
	s.app.Get("/health/liveliness", s.handleLiveliness)
	s.app.Get("/health/readiness", s.handleReadiness)
	s.app.Get("/health", s.handleHealth)
	s.app.Get("/metrics", adaptorHTTPHandler(s.metrics.Handler()))

	// ---- OpenAI-compatible model APIs ----
	modelAPI := func(g fiber.Router) {
		g.Post("/chat/completions", s.requireAuth(false), s.withTimeout(s.handleChatCompletions))
		g.Post("/completions", s.requireAuth(false), s.withTimeout(s.handleCompletions))
		g.Post("/embeddings", s.requireAuth(false), s.withTimeout(s.handleEmbeddings))
		g.Post("/images/generations", s.requireAuth(false), s.withTimeout(s.handleImageGeneration))
		g.Post("/images/edits", s.requireAuth(false), s.withTimeout(s.handleImageEdits))
		g.Post("/audio/speech", s.requireAuth(false), s.withTimeout(s.handleAudioSpeech))
		g.Post("/audio/transcriptions", s.requireAuth(false), s.withTimeout(s.handleAudioTranscriptions))
		g.Post("/audio/translations", s.requireAuth(false), s.withTimeout(s.handleAudioTranslations))
		g.Post("/rerank", s.requireAuth(false), s.withTimeout(s.handleRerank))
		g.Get("/models", s.requireAuth(false), s.handleListModels)
		g.Get("/models/:model", s.requireAuth(false), s.handleGetModel)
	}
	v1 := s.app.Group("/v1")
	modelAPI(v1)
	root := s.app.Group("/")
	modelAPI(root) // bare aliases: /chat/completions, /completions, ...
	s.app.Post("/rerank", s.requireAuth(false), s.withTimeout(s.handleRerank))

	// ---- model info ----
	s.app.Get("/model/info", s.requireAuth(true), s.handleModelInfo)
	s.app.Get("/v1/model/info", s.requireAuth(true), s.handleModelInfo)

	// ---- key management (admin) ----
	s.app.Post("/key/generate", s.requireAuth(true), s.handleKeyGenerate)
	s.app.Post("/key/update", s.requireAuth(true), s.handleKeyUpdate)
	s.app.Post("/key/delete", s.requireAuth(true), s.handleKeyDelete)
	s.app.Post("/key/block", s.requireAuth(true), s.handleKeyBlock(true))
	s.app.Post("/key/unblock", s.requireAuth(true), s.handleKeyBlock(false))
	s.app.Get("/key/info", s.requireAuth(true), s.handleKeyInfo)

	// ---- team management (admin) ----
	s.app.Post("/team/new", s.requireAuth(true), s.handleTeamNew)
	s.app.Post("/team/update", s.requireAuth(true), s.handleTeamUpdate)
	s.app.Post("/team/delete", s.requireAuth(true), s.handleTeamDelete)
	s.app.Get("/team/info", s.requireAuth(true), s.handleTeamInfo)
	s.app.Get("/team/list", s.requireAuth(true), s.handleTeamList)

	// ---- user management (admin) ----
	s.app.Post("/user/new", s.requireAuth(true), s.handleUserNew)
	s.app.Post("/user/update", s.requireAuth(true), s.handleUserUpdate)
	s.app.Post("/user/delete", s.requireAuth(true), s.handleUserDelete)
	s.app.Get("/user/info", s.requireAuth(true), s.handleUserInfo)

	// ---- organization management (admin) ----
	s.app.Post("/organization/new", s.requireAuth(true), s.handleOrgNew)
	s.app.Post("/organization/update", s.requireAuth(true), s.handleOrgUpdate)
	s.app.Post("/organization/delete", s.requireAuth(true), s.handleOrgDelete)
	s.app.Get("/organization/info", s.requireAuth(true), s.handleOrgInfo)

	// ---- budgets (admin) ----
	s.app.Post("/budget/new", s.requireAuth(true), s.handleBudgetNew)
	s.app.Post("/budget/update", s.requireAuth(true), s.handleBudgetUpdate)
	s.app.Post("/budget/delete", s.requireAuth(true), s.handleBudgetDelete)
	s.app.Get("/budget/info", s.requireAuth(true), s.handleBudgetInfo)

	// ---- spend & logs (admin; /spend/logs allows self-query) ----
	s.app.Get("/spend/logs", s.requireAuth(false), s.handleSpendLogs)
	s.app.Get("/spend/calc", s.requireAuth(true), s.handleSpendCalc)
	s.app.Get("/global/spend/logs", s.requireAuth(true), s.handleGlobalSpendLogs)
	s.app.Get("/global/spend/keys", s.requireAuth(true), s.handleGlobalSpendBy("key"))
	s.app.Get("/global/spend/models", s.requireAuth(true), s.handleGlobalSpendBy("model"))
	s.app.Get("/global/spend/provider", s.requireAuth(true), s.handleGlobalSpendBy("provider"))
}
