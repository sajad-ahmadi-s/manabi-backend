# Production deployment and secrets checklist

The included Docker Compose file is for local development. A production
deployment must provide TLS termination, a managed PostgreSQL instance, private
object storage or a durable mounted volume, and an external secret store.

## Required settings

Set these values through the deployment platform, never in a committed file:

```dotenv
APP_ENV=production
DATABASE_URL=postgres://user:password@db.internal:5432/azmoon_saz?sslmode=verify-full
APP_JWT_SIGNING_KEY=<random value with at least 32 bytes>
APP_ALLOWED_ORIGINS=https://app.example.com
APP_SECURE_COOKIES=true
APP_REFRESH_COOKIE_SAME_SITE=lax
APP_FILE_STORAGE_DIRECTORY=/var/lib/azmoon-saz/files
APP_SMTP_HOST=smtp.example.com
APP_SMTP_PORT=587
APP_SMTP_USERNAME=<secret>
APP_SMTP_PASSWORD=<secret>
APP_SMTP_FROM=no-reply@example.com
```

Generate signing material with a password manager or secret-store generator;
never reuse the development JWT key. Rotate secrets by deploying a controlled
key transition and invalidate sessions when required by the incident policy.

## Release order

1. Build and scan the immutable API image.
2. Take and verify a PostgreSQL backup using
   `docs/scripts/verify_postgres_backup.sh`.
3. Apply forward migrations from a one-shot release job.
4. Start the API with the production secret set and a private `/metrics`
   route.
5. Verify `/healthz`, `/readyz`, authentication, file access, and result
   release with a non-production account.
6. Promote traffic only after the smoke checks and monitoring alerts are green.

Keep database backups encrypted, restrict their retention access, and test a
restore on a schedule. Do not expose PostgreSQL or `/metrics` directly to the
public internet.
