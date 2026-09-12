CREATE TABLE admin_users (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    account CITEXT NOT NULL UNIQUE,
    password TEXT NOT NULL,
    pass_updated_at TEXT NOT NULL,
    display_name TEXT NOT NULL CHECK (char_length(display_name) BETWEEN 1 AND 120),
    role TEXT NOT NULL CHECK (role IN ('admin', 'super_admin')),
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    login_retry_count INTEGER NOT NULL DEFAULT 0 CHECK (login_retry_count >= 0),
    locked BOOLEAN NOT NULL DEFAULT FALSE,
    locked_at TIMESTAMPTZ,
    reset_password_token TEXT,
    reset_password_token_created_at TIMESTAMPTZ,
    reset_password_token_expired_at TIMESTAMPTZ,
    totp_secret TEXT NOT NULL DEFAULT '',
    is_totp_setup BOOLEAN NOT NULL DEFAULT FALSE,
    last_used_totp_code TEXT NOT NULL DEFAULT '',
    last_totp_code_used_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (account = lower(account::text)),
    CHECK (char_length(account::text) BETWEEN 3 AND 254)
);

CREATE UNIQUE INDEX admin_users_reset_password_token_index
    ON admin_users (reset_password_token)
    WHERE reset_password_token <> '';

CREATE OR REPLACE FUNCTION set_admin_users_updated_at()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    NEW.updated_at = now();
    RETURN NEW;
END;
$$;

CREATE TRIGGER admin_users_set_updated_at
BEFORE UPDATE ON admin_users
FOR EACH ROW EXECUTE FUNCTION set_admin_users_updated_at();
