// Package router implements LiteLLM-compatible model routing: multiple
// deployments per model group, pluggable load-balancing strategies, cooldowns,
// retries, fallbacks, and health checks.
package router

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jymchng/litellm-go/internal/config"
	"github.com/jymchng/litellm-go/internal/providers"
	"github.com/jymchng/litellm-go/internal/ratelimit"
	"github.com/jymchng/litellm-go/pkg/cost"
	"github.com/jymchng/litellm-go/pkg/errors"
	"github.com/jymchng/litellm-go/pkg/types"
)

// Deployment is one configured endpoint for a model group.
type Deployment struct {
	ID           string
	ModelName    string // public model group name
	ProviderName string
	Provider     providers.Provider
	Config       providers.ProviderConfig
	Weight       float64
	RPM          *int
	TPM          *int

	mu            sync.Mutex
	failures      int
	cooldownUntil time.Time

	inFlight   atomic.Int64
	latencyEMA float64 // milliseconds
	totalCalls atomic.Int64
	totalFails atomic.Int64
}

// SetCooldown places the deployment out of rotation for d.
func (d *Deployment) SetCooldown(dur time.Duration) {
	d.mu.Lock()
	d.cooldownUntil = time.Now().Add(dur)
	d.failures = 0
	d.mu.Unlock()
}

// InCooldown reports whether the deployment is currently cooling down.
func (d *Deployment) InCooldown() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return time.Now().Before(d.cooldownUntil)
}

// InFlight returns the current number of in-flight requests.
func (d *Deployment) InFlight() int64 { return d.inFlight.Load() }

// LatencyEMA returns the rolling average latency in milliseconds.
func (d *Deployment) LatencyEMA() float64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.latencyEMA
}

// RecordSuccess updates latency/failure counters after a successful call.
func (d *Deployment) RecordSuccess(latency time.Duration) {
	d.inFlight.Add(-1)
	d.totalCalls.Add(1)
	d.mu.Lock()
	lat := float64(latency.Milliseconds())
	if d.latencyEMA == 0 {
		d.latencyEMA = lat
	} else {
		d.latencyEMA = 0.5*d.latencyEMA + 0.5*lat
	}
	d.failures = 0
	d.mu.Unlock()
}

// RecordFailure decrements in-flight and applies cooldown policy. Returns
// true when the deployment entered cooldown.
func (d *Deployment) RecordFailure(err error, allowedFails int, cooldownTime time.Duration) bool {
	d.inFlight.Add(-1)
	d.totalFails.Add(1)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.failures++
	if errors.IsCooldownWorthy(err) || d.failures >= allowedFails {
		dur := cooldownTime
		if errors.IsRetryable(err) && !errors.IsCooldownWorthy(err) {
			dur = cooldownTime // same window
		}
		d.cooldownUntil = time.Now().Add(dur)
		d.failures = 0
		return true
	}
	return false
}

// Router selects deployments for incoming requests.
type Router struct {
	mu                     sync.RWMutex
	groups                 map[string][]*Deployment
	groupOrder             []string // group names in config order
	aliases                map[string]string
	strategy               string
	allowedFails           int
	cooldownTime           time.Duration
	numRetries             int
	fallbacks              map[string][]string
	contentPolicyFallbacks map[string][]string
	contextWindowFallbacks map[string][]string
	defaultFallbacks       []string
	limiter                ratelimit.Limiter
	rr                     atomic.Int64
	preCallChecks          bool
}

// New builds the router from the LiteLLM-compatible config.
func New(cfg *config.Config, limiter ratelimit.Limiter) (*Router, error) {
	r := &Router{
		groups:                 map[string][]*Deployment{},
		aliases:                map[string]string{},
		strategy:               cfg.RouterSettings.RoutingStrategy,
		allowedFails:           3,
		cooldownTime:           5 * time.Second,
		numRetries:             2,
		fallbacks:              map[string][]string{},
		contentPolicyFallbacks: map[string][]string{},
		contextWindowFallbacks: map[string][]string{},
		limiter:                limiter,
		preCallChecks:          cfg.RouterSettings.EnablePreCallChecks,
	}
	if cfg.RouterSettings.AllowedFails != nil {
		r.allowedFails = *cfg.RouterSettings.AllowedFails
	}
	if cfg.RouterSettings.CooldownTime != nil {
		r.cooldownTime = time.Duration(*cfg.RouterSettings.CooldownTime * float64(time.Second))
	}
	if cfg.RouterSettings.NumRetries != nil {
		r.numRetries = *cfg.RouterSettings.NumRetries
	}
	for alias, target := range cfg.RouterSettings.ModelGroupAlias {
		r.aliases[alias] = target
	}
	for i := range cfg.ModelList {
		entry := cfg.ModelList[i]
		d, err := buildDeployment(&entry, cfg)
		if err != nil {
			return nil, err
		}
		if _, seen := r.groups[entry.ModelName]; !seen {
			r.groupOrder = append(r.groupOrder, entry.ModelName)
		}
		r.groups[entry.ModelName] = append(r.groups[entry.ModelName], d)
	}
	// Flatten fallback configurations into per-model maps.
	for _, fb := range cfg.RouterSettings.Fallbacks {
		for model, targets := range fb {
			r.fallbacks[model] = targets
		}
	}
	for _, fb := range cfg.RouterSettings.ContentPolicyFallbacks {
		for model, targets := range fb {
			r.contentPolicyFallbacks[model] = targets
		}
	}
	for _, fb := range cfg.RouterSettings.ContextWindowFallbacks {
		for model, targets := range fb {
			r.contextWindowFallbacks[model] = targets
		}
	}
	r.defaultFallbacks = cfg.RouterSettings.DefaultFallbacks
	return r, nil
}

func buildDeployment(entry *config.ModelListEntry, cfg *config.Config) (*Deployment, error) {
	p, m := providers.ParseModelString(entry.LitellmParams.Model)
	prov, err := providers.New(p)
	if err != nil {
		return nil, fmt.Errorf("model %q: %w", entry.ModelName, err)
	}
	var weight float64
	if entry.LitellmParams.Weight != nil {
		weight = *entry.LitellmParams.Weight
	} else {
		weight = 1.0
	}
	id := fmt.Sprintf("%s-%s", entry.ModelName, types.SHA256Hex(entry.LitellmParams.Model + entry.LitellmParams.APIBase)[:12])
	d := &Deployment{
		ID:           id,
		ModelName:    entry.ModelName,
		ProviderName: p,
		Provider:     prov,
		Weight:       weight,
		RPM:          entry.LitellmParams.RPM,
		TPM:          entry.LitellmParams.TPM,
		Config: providers.ProviderConfig{
			Provider:      p,
			Model:         m,
			APIKey:        entry.LitellmParams.APIKey,
			APIBase:       entry.LitellmParams.APIBase,
			APIVersion:    entry.LitellmParams.APIVersion,
			Timeout:       config.DeploymentTimeout(cfg, &entry.LitellmParams),
			NumRetries:    config.DeploymentRetries(cfg, &entry.LitellmParams),
			RPM:           entry.LitellmParams.RPM,
			TPM:           entry.LitellmParams.TPM,
			Weight:        weight,
			CustomHeaders: entry.LitellmParams.CustomHeaders,
			LitellmModel:  entry.LitellmParams.Model,
		},
	}
	if d.Config.APIBase == "" {
		d.Config.APIBase = providers.DefaultAPIBase(p)
	}
	return d, nil
}

// resolveGroupName applies model_group_alias.
func (r *Router) resolveGroupName(name string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if t, ok := r.aliases[name]; ok {
		return t
	}
	return name
}

// Select picks a deployment for the given model group and operation.
func (r *Router) Select(_ context.Context, modelName string, op providers.Operation) (*Deployment, error) {
	group := r.resolveGroupName(modelName)
	r.mu.RLock()
	deployments := r.groups[group]
	r.mu.RUnlock()
	if len(deployments) == 0 {
		return nil, errors.ModelGroupNotFoundError(modelName)
	}
	healthy := make([]*Deployment, 0, len(deployments))
	supporting := make([]*Deployment, 0, len(deployments))
	for _, d := range deployments {
		if !d.InCooldown() {
			healthy = append(healthy, d)
		}
		if d.Provider.Supports(op) {
			supporting = append(supporting, d)
		}
	}
	if len(supporting) == 0 {
		return nil, errors.BadRequest("UnsupportedError: no deployment of model %q supports operation %s", modelName, op)
	}
	pool := intersect(healthy, supporting)
	if len(pool) == 0 {
		return nil, errors.ServiceUnavailableError("No deployments available for model %q (all in cooldown). Try again shortly.", modelName)
	}
	return r.runStrategy(pool, group), nil
}

func intersect(healthy, supporting []*Deployment) []*Deployment {
	set := map[*Deployment]bool{}
	for _, d := range supporting {
		set[d] = true
	}
	out := make([]*Deployment, 0, len(healthy))
	for _, d := range healthy {
		if set[d] {
			out = append(out, d)
		}
	}
	return out
}

// FallbacksFor returns fallback model groups for a model and error kind.
func (r *Router) FallbacksFor(modelName string, kind string) []string {
	group := r.resolveGroupName(modelName)
	switch kind {
	case "content_policy":
		if f, ok := r.contentPolicyFallbacks[group]; ok {
			return f
		}
	case "context_window":
		if f, ok := r.contextWindowFallbacks[group]; ok {
			return f
		}
	}
	if f, ok := r.fallbacks[group]; ok {
		return f
	}
	return r.defaultFallbacks
}

// NumRetries returns the configured retry count.
func (r *Router) NumRetries() int { return r.numRetries }

// ModelGroups lists configured public model names (with aliases resolved).
func (r *Router) ModelGroups() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]string(nil), r.groupOrder...)
}

// DeploymentsFor returns a copy of the deployments for a model group.
func (r *Router) DeploymentsFor(modelName string) []*Deployment {
	group := r.resolveGroupName(modelName)
	r.mu.RLock()
	defer r.mu.RUnlock()
	src := r.groups[group]
	out := make([]*Deployment, 0, len(src))
	out = append(out, src...)
	return out
}

// FindDeploymentByID locates a deployment across groups.
func (r *Router) FindDeploymentByID(id string) *Deployment {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, ds := range r.groups {
		for _, d := range ds {
			if d.ID == id {
				return d
			}
		}
	}
	return nil
}

// runStrategy dispatches to the configured load-balancing strategy.
func (r *Router) runStrategy(pool []*Deployment, group string) *Deployment {
	switch strings.ToLower(r.strategy) {
	case "least-busy":
		return strategyLeastBusy(pool)
	case "latency-based-routing":
		return strategyLatencyBased(pool)
	case "usage-based-routing":
		return strategyUsageBased(r.limiter, pool, group)
	case "cost-based-routing":
		return strategyCostBased(pool)
	case "random":
		return strategyRandom(pool)
	case "round-robin":
		return strategyRoundRobin(&r.rr, pool)
	case "weighted":
		return strategyWeighted(pool)
	default: // "simple-shuffle" (LiteLLM default)
		return strategyWeighted(pool)
	}
}

// strategyWeighted implements simple-shuffle: weighted random among healthy
// deployments (weight defaults to 1.0 like upstream).
func strategyWeighted(pool []*Deployment) *Deployment {
	total := 0.0
	for _, d := range pool {
		if d.Weight <= 0 {
			total += 1.0
		} else {
			total += d.Weight
		}
	}
	target := rand.Float64() * total
	acc := 0.0
	for _, d := range pool {
		w := d.Weight
		if w <= 0 {
			w = 1.0
		}
		acc += w
		if target <= acc {
			return d
		}
	}
	return pool[len(pool)-1]
}

func strategyRandom(pool []*Deployment) *Deployment {
	return pool[rand.Intn(len(pool))]
}

func strategyRoundRobin(counter *atomic.Int64, pool []*Deployment) *Deployment {
	n := counter.Add(1)
	return pool[int(n-1)%len(pool)]
}

func strategyLeastBusy(pool []*Deployment) *Deployment {
	best := pool[0]
	for _, d := range pool[1:] {
		if d.InFlight() < best.InFlight() {
			best = d
		}
	}
	return best
}

func strategyLatencyBased(pool []*Deployment) *Deployment {
	best := pool[0]
	for _, d := range pool[1:] {
		if d.LatencyEMA() < best.LatencyEMA() {
			best = d
		}
	}
	return best
}

func strategyUsageBased(limiter ratelimit.Limiter, pool []*Deployment, group string) *Deployment {
	best, bestRemaining := pool[0], -1.0
	ctx := context.Background()
	for _, d := range pool {
		remaining := unlimitedRemaining(d)
		if d.RPM != nil && limiter != nil {
			if n, err := limiter.Count(ctx, "deployment:rpm:"+d.ID); err == nil {
				remaining = float64(*d.RPM) - float64(n)
			}
		}
		if remaining > bestRemaining {
			best, bestRemaining = d, remaining
		}
	}
	return best
}

func unlimitedRemaining(d *Deployment) float64 {
	if d.RPM == nil {
		return 1e12
	}
	return float64(*d.RPM)
}

func strategyCostBased(pool []*Deployment) *Deployment {
	best := pool[0]
	bestCost := -1.0
	for _, d := range pool {
		if p, ok := cost.Lookup(d.Config.LitellmModel); ok {
			if bestCost < 0 || p.InputCostPerToken < bestCost {
				bestCost, best = p.InputCostPerToken, d
			}
		}
	}
	return best
}

// TrackInFlight marks a deployment as handling a request (used by core).
func (r *Router) TrackInFlight(d *Deployment) {
	d.inFlight.Add(1)
}

// RecordSuccess delegates to the deployment after a successful call.
func (r *Router) RecordSuccess(d *Deployment, latency time.Duration) {
	d.RecordSuccess(latency)
}

// RecordFailure delegates to the deployment after a failed call.
func (r *Router) RecordFailure(d *Deployment, err error, allowedFails int, cooldownTime time.Duration) {
	d.RecordFailure(err, allowedFails, cooldownTime)
}

// AllowedFails returns the configured failure threshold before cooldown.
func (r *Router) AllowedFails() int { return r.allowedFails }

// CooldownTime returns the configured cooldown duration.
func (r *Router) CooldownTime() time.Duration { return r.cooldownTime }

// NumRetriesOnRouter is an alias kept for readability at call sites.
func (r *Router) RetryCount() int { return r.numRetries }
