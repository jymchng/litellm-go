package unit

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jymchng/litellm-go/internal/config"
)

func loadConfig(path string) (*config.Config, error) {
	return config.Load(path)
}

// TestConfigLoadEnvExpansion covers os.environ/ expansion and defaults,
// mirroring upstream config loading (tests/documentation_tests/test_general_setting_keys.py).
func TestConfigLoadEnvExpansion(t *testing.T) {
	os.Setenv("TEST_MASTER_KEY", "sk-test-master-123")
	defer os.Unsetenv("TEST_MASTER_KEY")
	os.Setenv("TEST_DB_URL", "postgres://localhost:5432/litellm")
	defer os.Unsetenv("TEST_DB_URL")

	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	yaml := `
model_list:
  - model_name: gpt-4o
    litellm_params:
      model: openai/gpt-4o
      api_key: os.environ/TEST_MASTER_KEY
  - model_name: claude-3-5-sonnet
    litellm_params:
      model: anthropic/claude-3-5-sonnet-latest
      api_key: os.environ/MISSING_VAR_XYZ
router_settings:
  routing_strategy: least-busy
general_settings:
  master_key: os.environ/TEST_MASTER_KEY
  database_url: os.environ/TEST_DB_URL
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Defaults()
	if cfg.ModelList[0].LitellmParams.APIKey != "sk-test-master-123" {
		t.Errorf("api_key expansion failed: %q", cfg.ModelList[0].LitellmParams.APIKey)
	}
	if cfg.ModelList[1].LitellmParams.APIKey != "" {
		t.Errorf("missing optional env should expand to empty, got %q", cfg.ModelList[1].LitellmParams.APIKey)
	}
	if cfg.GeneralSettings.MasterKey != "sk-test-master-123" {
		t.Errorf("master key expansion failed")
	}
	if cfg.GeneralSettings.DatabaseURL != "postgres://localhost:5432/litellm" {
		t.Errorf("db url expansion failed")
	}
	if cfg.RouterSettings.RoutingStrategy != "least-busy" {
		t.Errorf("routing strategy = %q", cfg.RouterSettings.RoutingStrategy)
	}
	if cfg.LiteLLMSettings.CacheParams.TTL == nil || *cfg.LiteLLMSettings.CacheParams.TTL != 60 {
		t.Errorf("default cache ttl = %v", cfg.LiteLLMSettings.CacheParams.TTL)
	}
}

// TestConfigValidation covers error on missing model fields.
func TestConfigValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(path, []byte(`
model_list:
  - model_name: gpt-4o
    litellm_params: {}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConfig(path); err == nil {
		t.Error("expected validation error for missing litellm_params.model")
	}
}
