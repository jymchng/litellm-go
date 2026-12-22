package cache

import (
	"context"
	"encoding/json"
	"math"
	"sync"
	"time"

	"github.com/jymchng/litellm-go/pkg/types"
)

// SemanticCache stores entries keyed by an embedding vector and answers
// queries with cosine-similarity hits above a threshold, mirroring LiteLLM's
// semantic-cache behavior for local deployments. (Upstream's distributed
// Redis vector-set backend is NOT_STARTED; see docs/FEATURE_MATRIX.md.)
type SemanticCache struct {
	inner     Cache
	embedder  Embedder
	threshold float64
	mu        sync.RWMutex
	vectors   map[string][]float64
}

// Embedder produces the embedding for cache lookups.
type Embedder interface {
	Embed(ctx context.Context, text string) ([]float64, error)
}

func NewSemanticCache(inner Cache, e Embedder, threshold float64) *SemanticCache {
	if threshold <= 0 || threshold >= 1 {
		threshold = 0.8
	}
	return &SemanticCache{inner: inner, embedder: e, threshold: threshold, vectors: map[string][]float64{}}
}

type semanticPayload struct {
	Vector   []float64                     `json:"vector"`
	Response *types.ChatCompletionResponse `json:"response"`
	Chunks   []*types.ChatCompletionChunk  `json:"chunks,omitempty"`
}

func (s *SemanticCache) cosine(a, b []float64) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / math.Sqrt(na*nb)
}

func (s *SemanticCache) findSimilar(ctx context.Context, text string) (string, float64, bool) {
	vec, err := s.embedder.Embed(ctx, text)
	if err != nil {
		return "", 0, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	bestKey, bestScore := "", -1.0
	for k, v := range s.vectors {
		if score := s.cosine(vec, v); score > bestScore {
			bestScore, bestKey = score, k
		}
	}
	if bestScore >= s.threshold {
		return bestKey, bestScore, true
	}
	return "", 0, false
}

func (s *SemanticCache) store(ctx context.Context, key string, p semanticPayload, ttl time.Duration) {
	b, err := json.Marshal(p)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.vectors[key] = p.Vector
	s.mu.Unlock()
	s.inner.Set(ctx, key, b, ttl)
}

// LookupChat finds a semantically similar cached response for prompt.
func (s *SemanticCache) LookupChat(ctx context.Context, prompt string) (*types.ChatCompletionResponse, bool) {
	key, _, ok := s.findSimilar(ctx, prompt)
	if !ok {
		return nil, false
	}
	b, exists := s.inner.Get(ctx, key)
	if !exists {
		return nil, false
	}
	var p semanticPayload
	if err := json.Unmarshal(b, &p); err != nil || p.Response == nil {
		return nil, false
	}
	return p.Response, true
}

// StoreChat records a response under its semantic embedding.
func (s *SemanticCache) StoreChat(ctx context.Context, prompt string, resp *types.ChatCompletionResponse, ttl time.Duration) {
	vec, err := s.embedder.Embed(ctx, prompt)
	if err != nil {
		return
	}
	s.store(ctx, "sem:"+prompt, semanticPayload{Vector: vec, Response: resp}, ttl)
}
