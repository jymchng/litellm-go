// Package config loads LiteLLM-compatible proxy configuration from YAML plus
// environment variables (values like "os.environ/MY_KEY" are expanded).
package config

import (
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/jymchng/litellm-go/pkg/utils"
)

// ModelListEntry is one entry of model_list: a public model name with one or
// more deployments (each entry = one deployment, like upstream).
type ModelListEntry struct {
	ModelName     string         `yaml:"model_name" json:"model_name"`
	LitellmParams LitellmParams  `yaml:"litellm_params" json:"litellm_params"`
	ModelInfo     map[string]any `yaml:"model_info,omitempty" json:"model_info,omitempty"`
}

// LitellmParams mirror the upstream litellm_params of a deployment.
type LitellmParams struct {
	Model         string            `yaml:"model" json:"model"`
	APIKey        string            `yaml:"api_key,omitempty" json:"api_key,omitempty"`
	APIBase       string            `yaml:"api_base,omitempty" json:"api_base,omitempty"`
	APIVersion    string            `yaml:"api_version,omitempty" json:"api_version,omitempty"`
	CustomHeaders map[string]string `yaml:"custom_llm_provider_headers,omitempty" json:"custom_llm_provider_headers,omitempty"`
	Timeout       *float64          `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	NumRetries    *int              `yaml:"num_retries,omitempty" json:"num_retries,omitempty"`
	RPM           *int              `yaml:"rpm,omitempty" json:"rpm,omitempty"`
	TPM           *int              `yaml:"tpm,omitempty" json:"tpm,omitempty"`
	Weight        *float64          `yaml:"weight,omitempty" json:"weight,omitempty"`
	Extra         map[string]any    `yaml:"-" json:"-"`
}

type RouterSettings struct {
	RoutingStrategy        string                `yaml:"routing_strategy,omitempty" json:"routing_strategy,omitempty"`
	ModelGroupAlias        map[string]string     `yaml:"model_group_alias,omitempty" json:"model_group_alias,omitempty"`
	Fallbacks              []map[string][]string `yaml:"fallbacks,omitempty" json:"fallbacks,omitempty"`
	ContentPolicyFallbacks []map[string][]string `yaml:"content_policy_fallbacks,omitempty" json:"content_policy_fallbacks,omitempty"`
	ContextWindowFallbacks []map[string][]string `yaml:"context_window_fallbacks,omitempty" json:"context_window_fallbacks,omitempty"`
	DefaultFallbacks       []string              `yaml:"default_fallbacks,omitempty" json:"default_fallbacks,omitempty"`
	NumRetries             *int                  `yaml:"num_retries,omitempty" json:"num_retries,omitempty"`
	Timeout                *float64              `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	CooldownTime           *float64              `yaml:"cooldown_time,omitempty" json:"cooldown_time,omitempty"`
	AllowedFails           *int                  `yaml:"allowed_fails,omitempty" json:"allowed_fails,omitempty"`
	EnablePreCallChecks    bool                  `yaml:"enable_pre_call_checks,omitempty" json:"enable_pre_call_checks,omitempty"`
	RetryPolicy            map[string]int        `yaml:"retry_policy,omitempty" json:"retry_policy,omitempty"`
}

type GeneralSettings struct {
	MasterKey      string `yaml:"master_key,omitempty" json:"master_key,omitempty"`
	DatabaseURL    string `yaml:"database_url,omitempty" json:"database_url,omitempty"`
	DatabaseType   string `yaml:"database_type,omitempty" json:"database_type,omitempty"`
	RedisURL       string `yaml:"redis_url,omitempty" json:"redis_url,omitempty"`
	RedisHost      string `yaml:"redis_host,omitempty" json:"redis_host,omitempty"`
	RedisPort      *int   `yaml:"redis_port,omitempty" json:"redis_port,omitempty"`
	RedisPassword  string `yaml:"redis_password,omitempty" json:"redis_password,omitempty"`
	CustomKeyStore string `yaml:"custom_key_store,omitempty" json:"custom_key_store,omitempty"`
}

type CacheParams struct {
	Type                string  `yaml:"type,omitempty" json:"type,omitempty"`
	TTL                 *int    `yaml:"ttl,omitempty" json:"ttl,omitempty"`
	Host                string  `yaml:"host,omitempty" json:"host,omitempty"`
	Port                *int    `yaml:"port,omitempty" json:"port,omitempty"`
	Namespace           string  `yaml:"namespace,omitempty" json:"namespace,omitempty"`
	SimilarityThreshold float64 `yaml:"similarity_threshold,omitempty" json:"similarity_threshold,omitempty"`
}

type LiteLLMSettings struct {
	DropParams           *bool       `yaml:"drop_params,omitempty" json:"drop_params,omitempty"`
	NumRetries           *int        `yaml:"num_retries,omitempty" json:"num_retries,omitempty"`
	RequestTimeout       *float64    `yaml:"request_timeout,omitempty" json:"request_timeout,omitempty"`
	SuccessCallbacks     []string    `yaml:"success_callback,omitempty" json:"success_callback,omitempty"`
	FailureCallbacks     []string    `yaml:"failure_callback,omitempty" json:"failure_callback,omitempty"`
	Cache                *bool       `yaml:"cache,omitempty" json:"cache,omitempty"`
	CacheParams          CacheParams `yaml:"cache_params,omitempty" json:"cache_params,omitempty"`
	CustomModelPricing   string      `yaml:"custom_model_pricing,omitempty" json:"custom_model_pricing,omitempty"`
	DisableSpendLogs     bool        `yaml:"disable_spend_logs,omitempty" json:"disable_spend_logs,omitempty"`
	MaxRetries           *int        `yaml:"max_retries,omitempty" json:"max_retries,omitempty"`
	SetVerbose           *bool       `yaml:"set_verbose,omitempty" json:"set_verbose,omitempty"`
	Guardrails           []Guardrail `yaml:"-"`
	RedactMessagesInLogs bool        `yaml:"redact_messages_in_logs,omitempty" json:"redact_messages_in_logs,omitempty"`
}

type Guardrail struct {
	GuardrailName string    `yaml:"guardrail_name" json:"guardrail_name"`
	Modes         []string  `yaml:"mode,omitempty" json:"mode,omitempty"` // pre_call | post_call
	Type          string    `yaml:"type" json:"type"`                     // keyword | pii | custom_endpoint
	DenyKeywords  []string  `yaml:"deny_keywords,omitempty" json:"deny_keywords,omitempty"`
	PIIAction     string    `yaml:"pii_action,omitempty" json:"pii_action,omitempty"` // MASK | BLOCK
	PIIEntities   []string  `yaml:"pii_entities,omitempty" json:"pii_entities,omitempty"`
	EndpointURL   string    `yaml:"endpoint_url,omitempty" json:"endpoint_url,omitempty"`
	FailOpen      bool      `yaml:"fail_open,omitempty" json:"fail_open,omitempty"`
	Extra         yaml.Node `yaml:",inline" json:"-"`
}

type Config struct {
	ModelList            []ModelListEntry  `yaml:"model_list,omitempty"`
	RouterSettings       RouterSettings    `yaml:"router_settings,omitempty"`
	GeneralSettings      GeneralSettings   `yaml:"general_settings,omitempty"`
	LiteLLMSettings      LiteLLMSettings   `yaml:"litellm_settings,omitempty"`
	EnvironmentVariables map[string]string `yaml:"environment_variables,omitempty"`
}

// Load reads a config file (or defaults), applies env var expansion and env
// overrides, and validates the result.
func Load(path string) (*Config, error) {
	cfg := &Config{}
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("config: read %s: %w", path, err)
		}
		if err := yaml.Unmarshal(b, cfg); err != nil {
			return nil, fmt.Errorf("config: parse %s: %w", path, err)
		}
	}
	if err := cfg.expand(); err != nil {
		return nil, err
	}
	cfg.applyEnvOverrides()
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *Config) expand() error {
	for i := range c.ModelList {
		p := &c.ModelList[i].LitellmParams
		if v, err := utils.ExpandEnvString(p.APIKey, false); err != nil {
			return err
		} else {
			p.APIKey = v
		}
		if v, err := utils.ExpandEnvString(p.APIBase, false); err != nil {
			return err
		} else {
			p.APIBase = v
		}
	}
	g := &c.GeneralSettings
	var err error
	if v, e := utils.ExpandEnvString(g.MasterKey, false); e != nil {
		return e
	} else {
		g.MasterKey = v
	}
	if v, e := utils.ExpandEnvString(g.DatabaseURL, false); e != nil {
		return e
	} else {
		g.DatabaseURL = v
	}
	if v, e := utils.ExpandEnvString(g.RedisURL, false); e != nil {
		return e
	} else {
		g.RedisURL = v
	}
	if v, e := utils.ExpandEnvString(g.RedisPassword, false); e != nil {
		return e
	} else {
		g.RedisPassword = v
	}
	_ = err
	for k, v := range c.EnvironmentVariables {
		if ev, e := utils.ExpandEnvString(v, false); e == nil {
			os.Setenv(k, ev)
		} else {
			os.Setenv(k, v)
		}
	}
	return nil
}

func (c *Config) applyEnvOverrides() {
	if v := os.Getenv("LITELLM_MASTER_KEY"); v != "" && c.GeneralSettings.MasterKey == "" {
		c.GeneralSettings.MasterKey = v
	}
	if v := os.Getenv("DATABASE_URL"); v != "" && c.GeneralSettings.DatabaseURL == "" {
		c.GeneralSettings.DatabaseURL = v
	}
	if v := os.Getenv("REDIS_URL"); v != "" && c.GeneralSettings.RedisURL == "" {
		c.GeneralSettings.RedisURL = v
	}
}

func (c *Config) validate() error {
	names := map[string]bool{}
	for i, m := range c.ModelList {
		if m.ModelName == "" {
			return fmt.Errorf("config: model_list[%d].model_name is required", i)
		}
		if m.LitellmParams.Model == "" {
			return fmt.Errorf("config: model_list[%d].litellm_params.model is required", i)
		}
		names[m.ModelName] = true
	}
	for alias := range c.RouterSettings.ModelGroupAlias {
		if !names[alias] && !names[c.RouterSettings.ModelGroupAlias[alias]] {
			return fmt.Errorf("config: model_group_alias %q does not match any model_name", alias)
		}
	}
	return nil
}

// Defaults fills unset values with LiteLLM-compatible defaults.
func (c *Config) Defaults() {
	if c.RouterSettings.RoutingStrategy == "" {
		c.RouterSettings.RoutingStrategy = "simple-shuffle"
	}
	if c.LiteLLMSettings.DropParams == nil {
		f := false
		c.LiteLLMSettings.DropParams = &f
	}
	if c.LiteLLMSettings.NumRetries == nil {
		n := 2
		c.LiteLLMSettings.NumRetries = &n
	}
	if c.LiteLLMSettings.RequestTimeout == nil {
		t := 600.0
		c.LiteLLMSettings.RequestTimeout = &t
	}
	if c.LiteLLMSettings.Cache == nil {
		f := false
		c.LiteLLMSettings.Cache = &f
	}
	if c.LiteLLMSettings.CacheParams.TTL == nil {
		t := 60
		c.LiteLLMSettings.CacheParams.TTL = &t
	}
	if c.LiteLLMSettings.CacheParams.SimilarityThreshold == 0 {
		c.LiteLLMSettings.CacheParams.SimilarityThreshold = 0.8
	}
	if c.LiteLLMSettings.CacheParams.Type == "" {
		c.LiteLLMSettings.CacheParams.Type = "local"
	}
}

// DeploymentTimeout returns the per-deployment timeout in seconds.
func DeploymentTimeout(cfg *Config, p *LitellmParams) time.Duration {
	if p.Timeout != nil {
		return time.Duration(*p.Timeout * float64(time.Second))
	}
	if cfg.LiteLLMSettings.RequestTimeout != nil {
		return time.Duration(*cfg.LiteLLMSettings.RequestTimeout * float64(time.Second))
	}
	return 600 * time.Second
}

// DeploymentRetries returns the per-deployment retry count.
func DeploymentRetries(cfg *Config, p *LitellmParams) int {
	if p.NumRetries != nil {
		return *p.NumRetries
	}
	if cfg.LiteLLMSettings.NumRetries != nil {
		return *cfg.LiteLLMSettings.NumRetries
	}
	return 2
}

// RoutingStrategyNames supported by the router.
var RoutingStrategyNames = map[string]bool{
	"simple-shuffle": true, "least-busy": true, "usage-based-routing": true,
	"latency-based-routing": true, "cost-based-routing": true, "weighted": true,
	"random": true, "round-robin": true,
}

// SupportedCallbacks are the callback integrations implemented in Go.
// Any other upstream integration (langfuse, langsmith, datadog, ...) is
// rejected at startup with a clear error rather than silently ignored.
var SupportedCallbacks = map[string]bool{
	"prometheus": true, "logging": true, "custom_webhook": true, "spend_logs": true,
	"opentelemetry": true,
}

// SupportedCacheTypes for cache_params.type.
var SupportedCacheTypes = map[string]bool{
	"local": true, "redis": true, "redis-semantic": true, "s3": false,
}
