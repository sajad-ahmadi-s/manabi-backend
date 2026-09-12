CREATE EXTENSION IF NOT EXISTS citext;
CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE accounts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    email CITEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    role TEXT NOT NULL CHECK (role IN ('organizer', 'student')),
    display_name TEXT NOT NULL CHECK (char_length(display_name) BETWEEN 1 AND 120),
    email_verified_at TIMESTAMPTZ,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (email = lower(email::text)),
    CHECK (char_length(email::text) BETWEEN 3 AND 254)
);

CREATE TABLE refresh_tokens (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id UUID NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    family_id UUID NOT NULL,
    token_hash BYTEA NOT NULL UNIQUE,
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ,
    replaced_by_id UUID REFERENCES refresh_tokens(id),
    created_ip TEXT NOT NULL CHECK (char_length(created_ip) BETWEEN 1 AND 64),
    user_agent TEXT NOT NULL CHECK (char_length(user_agent) <= 512),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX refresh_tokens_account_id_index ON refresh_tokens(account_id);
CREATE INDEX refresh_tokens_family_id_index ON refresh_tokens(family_id) WHERE revoked_at IS NULL;
CREATE INDEX refresh_tokens_expiry_index ON refresh_tokens(expires_at) WHERE revoked_at IS NULL;

CREATE TABLE audit_events (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    actor_id UUID REFERENCES accounts(id) ON DELETE SET NULL,
    event_type TEXT NOT NULL CHECK (char_length(event_type) BETWEEN 3 AND 100),
    subject_type TEXT NOT NULL CHECK (char_length(subject_type) BETWEEN 3 AND 100),
    subject_id UUID,
    request_id TEXT NOT NULL CHECK (char_length(request_id) BETWEEN 8 AND 128),
    source_ip TEXT NOT NULL CHECK (char_length(source_ip) BETWEEN 1 AND 64),
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX audit_events_actor_id_created_at_index ON audit_events(actor_id, created_at DESC);
CREATE INDEX audit_events_subject_index ON audit_events(subject_type, subject_id, created_at DESC);
