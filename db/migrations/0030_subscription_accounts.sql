-- Several claude.ai logins for the Claude Code adapter. The config directory is
-- derived from the account id at run time and is never stored.
CREATE TABLE IF NOT EXISTS subscription_accounts (
    id         BIGSERIAL PRIMARY KEY,
    provider   TEXT NOT NULL CHECK (provider IN ('claude-code')),
    label      TEXT NOT NULL CHECK (char_length(label) BETWEEN 1 AND 60),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_subscription_accounts_label ON subscription_accounts(provider, lower(label));
ALTER TABLE llm_profiles ADD COLUMN IF NOT EXISTS subscription_account_id BIGINT REFERENCES subscription_accounts(id) ON DELETE SET NULL;
