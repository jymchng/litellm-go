-- LiteLLM-compatible schema for the Go proxy. Table names use snake_case
-- (upstream uses Prisma PascalCase models like LiteLLM_VerificationToken;
-- this is a documented deviation, see docs/API_COMPATIBILITY.md).

CREATE TABLE IF NOT EXISTS verification_tokens (
    token TEXT PRIMARY KEY,
    key_alias TEXT,
    spend DOUBLE PRECISION DEFAULT 0,
    max_budget DOUBLE PRECISION,
    metadata JSONB,
    expires TIMESTAMPTZ,
    models TEXT[] DEFAULT '{}',
    teams TEXT[] DEFAULT '{}',
    team_id TEXT,
    user_id TEXT,
    permissions JSONB,
    tpm_limit INTEGER,
    rpm_limit INTEGER,
    max_budget_duration TEXT,
    budget_reset_at TIMESTAMPTZ,
    budget_id TEXT,
    blocked BOOLEAN DEFAULT FALSE,
    created_at TIMESTAMPTZ DEFAULT now(),
    updated_at TIMESTAMPTZ DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_verification_tokens_team ON verification_tokens(team_id);
CREATE INDEX IF NOT EXISTS idx_verification_tokens_user ON verification_tokens(user_id);

CREATE TABLE IF NOT EXISTS users (
    user_id TEXT PRIMARY KEY,
    user_email TEXT,
    user_role TEXT,
    spend DOUBLE PRECISION DEFAULT 0,
    max_budget DOUBLE PRECISION,
    models TEXT[] DEFAULT '{}',
    teams TEXT[] DEFAULT '{}',
    metadata JSONB,
    budget_id TEXT,
    tpm_limit INTEGER,
    rpm_limit INTEGER,
    created_at TIMESTAMPTZ DEFAULT now(),
    updated_at TIMESTAMPTZ DEFAULT now()
);

CREATE TABLE IF NOT EXISTS teams (
    team_id TEXT PRIMARY KEY,
    team_alias TEXT,
    organization_id TEXT,
    spend DOUBLE PRECISION DEFAULT 0,
    max_budget DOUBLE PRECISION,
    models TEXT[] DEFAULT '{}',
    members JSONB DEFAULT '[]',
    metadata JSONB,
    tpm_limit INTEGER,
    rpm_limit INTEGER,
    budget_id TEXT,
    budget_duration TEXT,
    budget_reset_at TIMESTAMPTZ,
    blocked BOOLEAN DEFAULT FALSE,
    created_at TIMESTAMPTZ DEFAULT now(),
    updated_at TIMESTAMPTZ DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_teams_org ON teams(organization_id);

CREATE TABLE IF NOT EXISTS organizations (
    organization_id TEXT PRIMARY KEY,
    organization_alias TEXT,
    spend DOUBLE PRECISION DEFAULT 0,
    max_budget DOUBLE PRECISION,
    models TEXT[] DEFAULT '{}',
    members JSONB DEFAULT '[]',
    metadata JSONB,
    budget_id TEXT,
    created_at TIMESTAMPTZ DEFAULT now(),
    updated_at TIMESTAMPTZ DEFAULT now()
);

CREATE TABLE IF NOT EXISTS budgets (
    budget_id TEXT PRIMARY KEY,
    max_budget DOUBLE PRECISION,
    soft_budget DOUBLE PRECISION,
    budget_duration TEXT,
    budget_reset_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ DEFAULT now(),
    updated_at TIMESTAMPTZ DEFAULT now()
);

CREATE TABLE IF NOT EXISTS spend_logs (
    request_id TEXT,
    api_key TEXT,
    call_type TEXT,
    model TEXT,
    model_id TEXT,
    spend DOUBLE PRECISION DEFAULT 0,
    total_tokens INTEGER DEFAULT 0,
    prompt_tokens INTEGER DEFAULT 0,
    completion_tokens INTEGER DEFAULT 0,
    cache_read_input_tokens INTEGER DEFAULT 0,
    start_time TIMESTAMPTZ,
    end_time TIMESTAMPTZ,
    completion_id TEXT,
    user_id TEXT,
    team_id TEXT,
    organization_id TEXT,
    key_alias TEXT,
    cache_hit BOOLEAN DEFAULT FALSE,
    provider TEXT,
    request_tags TEXT[] DEFAULT '{}',
    metadata JSONB
);
CREATE INDEX IF NOT EXISTS idx_spend_logs_key_time ON spend_logs(api_key, start_time);
CREATE INDEX IF NOT EXISTS idx_spend_logs_team ON spend_logs(team_id);
CREATE INDEX IF NOT EXISTS idx_spend_logs_model ON spend_logs(model);
CREATE INDEX IF NOT EXISTS idx_spend_logs_start ON spend_logs(start_time);

CREATE TABLE IF NOT EXISTS audit_logs (
    id BIGSERIAL PRIMARY KEY,
    action TEXT,
    actor TEXT,
    object_type TEXT,
    object_id TEXT,
    payload JSONB,
    created_at TIMESTAMPTZ DEFAULT now()
);
