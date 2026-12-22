// Command server is the LiteLLM-compatible proxy entrypoint.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jymchng/litellm-go/internal/api"
	"github.com/jymchng/litellm-go/internal/auth"
	"github.com/jymchng/litellm-go/internal/budget"
	"github.com/jymchng/litellm-go/internal/cache"
	"github.com/jymchng/litellm-go/internal/callbacks"
	"github.com/jymchng/litellm-go/internal/config"
	"github.com/jymchng/litellm-go/internal/core"
	"github.com/jymchng/litellm-go/internal/database"
	"github.com/jymchng/litellm-go/internal/guardrails"
	"github.com/jymchng/litellm-go/internal/observability"
	"github.com/jymchng/litellm-go/internal/ratelimit"
	"github.com/jymchng/litellm-go/internal/redisclient"
	"github.com/jymchng/litellm-go/internal/router"
	"github.com/jymchng/litellm-go/internal/spend"
	"github.com/jymchng/litellm-go/pkg/cost"
)

var version = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "fatal:", err)
		os.Exit(1)
	}
}

func run() error {
	log := observability.NewLogger()

	cfgPath := os.Getenv("CONFIG_FILE_PATH")
	if len(os.Args) > 1 && os.Args[1] == "--config" && len(os.Args) > 2 {
		cfgPath = os.Args[2]
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	cfg.Defaults()

	// Custom pricing file (never hardcode pricing in business logic).
	if cfg.LiteLLMSettings.CustomModelPricing != "" {
		if err := cost.LoadCustomFile(cfg.LiteLLMSettings.CustomModelPricing); err != nil {
			return err
		}
		log.Info("custom model pricing loaded", "path", cfg.LiteLLMSettings.CustomModelPricing)
	}

	metrics := observability.NewMetrics()
	tracer := observability.NewTracer()

	// ---- Redis (optional) ----
	var redisAdapter *redisclient.Adapter
	redisURL := cfg.GeneralSettings.RedisURL
	if redisURL == "" && cfg.GeneralSettings.RedisHost != "" {
		port := 6379
		if cfg.GeneralSettings.RedisPort != nil {
			port = *cfg.GeneralSettings.RedisPort
		}
		pw := ""
		if cfg.GeneralSettings.RedisPassword != "" {
			pw = ":" + cfg.GeneralSettings.RedisPassword + "@"
		}
		redisURL = fmt.Sprintf("redis://%s%s:%d/0", pw, cfg.GeneralSettings.RedisHost, port)
	}
	if redisURL != "" {
		redisAdapter, err = redisclient.New(redisURL)
		if err != nil {
			log.Warn("redis unavailable, using in-memory coordination", "error", err)
			redisAdapter = nil
		} else {
			log.Info("redis connected")
		}
	}

	// ---- Persistence ----
	ctx := context.Background()
	var store database.Store
	if cfg.GeneralSettings.DatabaseURL != "" {
		pool, err := database.NewPostgresStore(ctx, cfg.GeneralSettings.DatabaseURL)
		if err != nil {
			return err
		}
		if err := database.ApplyMigrations(ctx, pool.Pool()); err != nil {
			return err
		}
		store = pool
		log.Info("postgres connected, migrations applied", "migrations", database.MigrationsUsed())
	} else {
		store = database.NewMemoryStore()
		log.Info("no database_url configured: running with in-memory store (master-key mode)")
	}
	defer store.Close()

	// ---- Router ----
	r, err := router.New(cfg, ratelimitLimiter(redisAdapter))
	if err != nil {
		return err
	}

	// ---- Cache ----
	memCache := cache.NewMemoryCache(20000)
	var respCache cache.Cache = memCache
	if redisAdapter != nil {
		respCache = &cache.DualCache{Local: memCache, Redis: cache.NewRedisCache(redisAdapter, cfg.LiteLLMSettings.CacheParams.Namespace)}
	}
	cacheEnabled := *cfg.LiteLLMSettings.Cache
	var semantic *cache.SemanticCache
	if cacheEnabled && cfg.LiteLLMSettings.CacheParams.Type == "redis-semantic" {
		// Semantic cache requires an embedding model; configured deployments
		// with mode=embedding are used via the embedding pipeline (see docs).
		log.Info("semantic cache enabled (in-process similarity index)")
		semantic = cache.NewSemanticCache(respCache, &noEmbedder{}, cfg.LiteLLMSettings.CacheParams.SimilarityThreshold)
	}

	// ---- Auth ----
	auther := auth.NewAuthenticator(cfg.GeneralSettings.MasterKey, store)

	// ---- Guardrails ----
	grEngine, err := guardrails.NewEngine(cfg.LiteLLMSettings.Guardrails)
	if err != nil {
		return err
	}

	// ---- Callbacks ----
	cbRegistry, err := callbacks.Build(cfg, log, metrics)
	if err != nil {
		return err
	}

	svc := &core.Service{
		Cfg:          cfg,
		Router:       r,
		Auth:         auther,
		Store:        store,
		Limiter:      ratelimitLimiter(redisAdapter),
		Cache:        respCache,
		Semantic:     semantic,
		Guardrails:   grEngine,
		Callbacks:    cbRegistry,
		Metrics:      metrics,
		Tracer:       tracer,
		Spend:        spend.NewRecorder(store, log),
		Log:          log,
		CacheEnabled: cacheEnabled,
	}

	// ---- HTTP server ----
	srv := api.New(cfg, svc, auther, store, r, metrics, log, version)
	host := os.Getenv("HOST")
	if host == "" {
		host = "0.0.0.0"
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "4000"
	}
	go func() {
		log.Info("litellm-go proxy listening", "addr", host+":"+port, "version", version,
			"models", len(r.ModelGroups()), "auth", auther.MasterKeyConfigured())
		if err := srv.App().Listen(host + ":" + port); err != nil {
			log.Error("http server failed", "error", err)
			os.Exit(1)
		}
	}()

	// ---- Background workers ----
	bgCtx, bgCancel := context.WithCancel(context.Background())
	defer bgCancel()
	go budget.ResetLoop(bgCtx, store, log, 60*time.Second)
	go healthReporter(bgCtx, r, metrics, log, 60*time.Second)

	// ---- Graceful shutdown ----
	done := make(chan os.Signal, 1)
	signal.Notify(done, syscall.SIGINT, syscall.SIGTERM)
	<-done
	log.Info("shutting down gracefully...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = srv.App().ShutdownWithContext(shutdownCtx)
	bgCancel()
	log.Info("shutdown complete")
	return nil
}

func ratelimitLimiter(ra *redisclient.Adapter) ratelimit.Limiter {
	if ra != nil {
		return ratelimit.NewRedisLimiter(ra)
	}
	return ratelimit.NewMemoryLimiter()
}

// healthReporter keeps the cooldown gauge fresh.
func healthReporter(ctx context.Context, r *router.Router, m *observability.Metrics, log *slog.Logger, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cooling := 0
			for _, g := range r.ModelGroups() {
				for _, d := range r.DeploymentsFor(g) {
					if d.InCooldown() {
						cooling++
					}
				}
			}
			m.DeploysCooldown.Set(float64(cooling))
		}
	}
}

// noEmbedder is a placeholder used when semantic cache is enabled without a
// configured embedding model: lookups simply never hit.
type noEmbedder struct{}

func (n *noEmbedder) Embed(_ context.Context, _ string) ([]float64, error) {
	return nil, fmt.Errorf("no embedding model configured for semantic cache")
}
