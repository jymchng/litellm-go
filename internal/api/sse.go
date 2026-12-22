package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"

	"github.com/gofiber/fiber/v2"
	"github.com/valyala/fasthttp"

	"github.com/jymchng/litellm-go/internal/core"
)

// litellmErr matches pkg/errors.LiteLLMError without importing it here.
type litellmErr interface {
	error
	Body() map[string]any
}

// streamSSE writes the normalized chunk stream as Server-Sent Events with
// OpenAI-compatible framing. Client disconnects cancel ctx so provider
// streams are torn down promptly.
func (s *Server) streamSSE(c *fiber.Ctx, ctx context.Context, cancel context.CancelFunc, res *core.StreamResult) error {
	c.Set(fiber.HeaderContentType, "text/event-stream; charset=utf-8")
	c.Set(fiber.HeaderCacheControl, "no-cache")
	c.Set(fiber.HeaderConnection, "keep-alive")
	c.Set("X-Accel-Buffering", "no")

	c.Context().SetBodyStreamWriter(fasthttp.StreamWriter(func(w *bufio.Writer) {
		defer cancel()
		for ev := range res.Chunks {
			if ev.Err != nil {
				payload, _ := json.Marshal(errorPayload(ev.Err))
				_, _ = fmt.Fprintf(w, "data: %s\n\n", payload)
				_ = w.Flush()
				return
			}
			b, err := json.Marshal(ev.Chunk)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return // client gone
			}
			if err := w.Flush(); err != nil {
				return // client gone
			}
		}
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		_ = w.Flush()
	}))
	return nil
}

func errorPayload(err error) map[string]any {
	if e, ok := err.(litellmErr); ok {
		return e.Body()
	}
	return map[string]any{
		"error": map[string]any{"message": err.Error(), "type": "internal_error", "code": "500"},
	}
}
