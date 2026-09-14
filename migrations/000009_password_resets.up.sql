CREATE TABLE password_reset_tokens (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id UUID NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    token_hash BYTEA NOT NULL UNIQUE,
    expires_at TIMESTAMPTZ NOT NULL,
    used_at TIMESTAMPTZ,
    created_ip TEXT NOT NULL CHECK (char_length(created_ip) BETWEEN 1 AND 64),
    user_agent TEXT NOT NULL CHECK (char_length(user_agent) <= 512),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX password_reset_tokens_account_index ON password_reset_tokens(account_id);
CREATE INDEX password_reset_tokens_expiry_index ON password_reset_tokens(expires_at) WHERE used_at IS NULL;
