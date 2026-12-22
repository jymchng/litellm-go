package api

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/gofiber/fiber/v2"

	litellmerr "github.com/jymchng/litellm-go/pkg/errors"
	"github.com/jymchng/litellm-go/pkg/types"
)

// extractRequestMetadata pulls metadata/user/tags from a parsed request and
// stores them for requestContext().
func extractRequestMetadata(c *fiber.Ctx, metadata map[string]any) {
	if metadata != nil {
		c.Locals("request_metadata", metadata)
	}
}

func (s *Server) handleChatCompletions(c *fiber.Ctx) error {
	var req types.ChatCompletionRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return writeError(c, litellmerr.BadRequest("Invalid JSON body: %v", err))
	}
	if req.Model == "" {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'model' is a required property."))
	}
	if len(req.Messages) == 0 {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'messages' is a required property."))
	}
	extractRequestMetadata(c, req.Metadata)
	rc := s.requestContext(c)
	ctx := handlerCtx(c)

	if req.Stream {
		// Streaming must outlive the handler (fasthttp StreamWriters run
		// after the handler returns), so the context is fresh and only
		// cancelled when the SSE writer finishes or the client disconnects.
		ctx, cancel := context.WithCancel(context.Background())
		res, _, err := s.core.ChatCompletionStream(ctx, &req, rc)
		if err != nil {
			cancel()
			return writeError(c, err)
		}
		return s.streamSSE(c, ctx, cancel, res)
	}
	resp, _, err := s.core.ChatCompletion(ctx, &req, rc)
	if err != nil {
		return writeError(c, err)
	}
	return c.JSON(resp)
}

func (s *Server) handleCompletions(c *fiber.Ctx) error {
	var req types.CompletionRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return writeError(c, litellmerr.BadRequest("Invalid JSON body: %v", err))
	}
	if req.Model == "" {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'model' is a required property."))
	}
	extractRequestMetadata(c, req.Metadata)
	rc := s.requestContext(c)
	resp, _, err := s.core.Completion(handlerCtx(c), &req, rc)
	if err != nil {
		return writeError(c, err)
	}
	return c.JSON(resp)
}

func (s *Server) handleEmbeddings(c *fiber.Ctx) error {
	var req types.EmbeddingRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return writeError(c, litellmerr.BadRequest("Invalid JSON body: %v", err))
	}
	if req.Model == "" {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'model' is a required property."))
	}
	extractRequestMetadata(c, req.Metadata)
	rc := s.requestContext(c)
	resp, _, err := s.core.Embedding(handlerCtx(c), &req, rc)
	if err != nil {
		return writeError(c, err)
	}
	return c.JSON(resp)
}

func (s *Server) handleImageGeneration(c *fiber.Ctx) error {
	var req types.ImageGenerationRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return writeError(c, litellmerr.BadRequest("Invalid JSON body: %v", err))
	}
	extractRequestMetadata(c, req.Metadata)
	rc := s.requestContext(c)
	resp, _, err := s.core.ImageGeneration(handlerCtx(c), &req, rc)
	if err != nil {
		return writeError(c, err)
	}
	return c.JSON(resp)
}

func (s *Server) handleImageEdits(c *fiber.Ctx) error {
	var req types.ImageGenerationRequest
	_ = json.Unmarshal(c.Body(), &req)
	if req.Model != "" {
		return writeError(c, litellmerr.BadRequest("UnsupportedError: images/edits is not yet supported by this implementation (see docs/KNOWN_LIMITATIONS.md)."))
	}
	return writeError(c, litellmerr.BadRequest("UnsupportedError: images/edits is not yet supported by this implementation (see docs/KNOWN_LIMITATIONS.md)."))
}

func (s *Server) handleRerank(c *fiber.Ctx) error {
	var req types.RerankRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return writeError(c, litellmerr.BadRequest("Invalid JSON body: %v", err))
	}
	if req.Model == "" {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'model' is a required property."))
	}
	extractRequestMetadata(c, req.Metadata)
	rc := s.requestContext(c)
	resp, _, err := s.core.Rerank(handlerCtx(c), &req, rc)
	if err != nil {
		return writeError(c, err)
	}
	return c.JSON(resp)
}

func (s *Server) handleAudioSpeech(c *fiber.Ctx) error {
	var req types.AudioSpeechRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return writeError(c, litellmerr.BadRequest("Invalid JSON body: %v", err))
	}
	if req.Model == "" {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'model' is a required property."))
	}
	extractRequestMetadata(c, req.Metadata)
	rc := s.requestContext(c)
	ct, body, _, err := s.core.AudioSpeech(handlerCtx(c), &req, rc)
	if err != nil {
		return writeError(c, err)
	}
	c.Set(fiber.HeaderContentType, ct)
	return c.Send(body)
}

func (s *Server) handleAudioTranscriptions(c *fiber.Ctx) error {
	return s.handleAudioUpload(c, "transcriptions")
}

func (s *Server) handleAudioTranslations(c *fiber.Ctx) error {
	return s.handleAudioUpload(c, "translations")
}

// handleAudioUpload forwards the multipart body to the provider as-is.
func (s *Server) handleAudioUpload(c *fiber.Ctx, op string) error {
	body := c.Body()
	ct := c.Get(fiber.HeaderContentType)
	if ct == "" || !strings.HasPrefix(ct, "multipart/form-data") {
		return writeError(c, litellmerr.BadRequest("BadRequestError: audio endpoints require multipart/form-data."))
	}
	model, err := multipartModelField(ct, body)
	if err != nil || model == "" {
		return writeError(c, litellmerr.BadRequest("BadRequestError: 'model' form field is required."))
	}
	rc := s.requestContext(c)
	resp, _, err := s.core.AudioTranscription(handlerCtx(c), model, ct, body, rc)
	if err != nil {
		return writeError(c, err)
	}
	return c.JSON(resp)
}
