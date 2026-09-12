# Internal Admin Panel

The QOR5 panel is a separate staff-only process. It runs on port `8081` and
uses the same PostgreSQL database as the mobile API. It does not accept
organizer or student credentials.

## Initial Super Admin

The first staff account is always created as a `super_admin`; there is no role
environment variable to set. Bootstrap credentials are used only when the
`admin_users` table is empty. Later startups ignore them, protecting the
existing staff access model.

The password must be 12–72 bytes and include at least one letter and one
digit. Use a unique password that has not been exposed or reused elsewhere.

After the first successful startup, remove the bootstrap email and password
from your shell or `.env`. Keep `APP_ADMIN_SESSION_SECRET` unchanged: changing
it signs every admin user out.

## Run Locally with Docker PostgreSQL

Run these commands from the backend root. This approach runs PostgreSQL in
Docker and the admin panel directly on your Mac.

1. Create your local environment file once, then start PostgreSQL.

   ```bash
   cp .env.example .env
   docker compose --env-file .env -f deploy/docker-compose.yml up -d postgres
   ```

2. Set the host database address and apply migrations. The following example
   uses `5433`; replace it with the value of `POSTGRES_HOST_PORT` in `.env`
   (`5432` is the default).

   ```bash
   export DATABASE_URL='postgres://azmoon_saz:azmoon_saz@localhost:5433/azmoon_saz?sslmode=disable'
   make migrate-up
   ```

3. On the first run only, define the bootstrap super-admin credentials and a
   stable admin session secret. `APP_SECURE_COOKIES=false` is correct for
   `http://localhost` development. Save the generated session secret in your
   password manager and reuse that exact value on later starts.

   ```bash
   export APP_ADMIN_BOOTSTRAP_EMAIL='admin@example.com'
   export APP_ADMIN_BOOTSTRAP_PASSWORD='ChangeThisAdminPassword2026'
   export APP_ADMIN_SESSION_SECRET="$(openssl rand -base64 48)"
   export APP_SECURE_COOKIES=false
   ```

4. Start the panel.

   ```bash
   make admin
   ```

5. Open [http://localhost:8081](http://localhost:8081), sign in using the
   bootstrap credentials, and enroll in TOTP when prompted.

For later local starts, set the database URL, the same session secret, and
the cookie setting again. Do not set the bootstrap pair again.

```bash
export DATABASE_URL='postgres://azmoon_saz:azmoon_saz@localhost:5433/azmoon_saz?sslmode=disable'
export APP_ADMIN_SESSION_SECRET='the-same-secret-generated-on-first-run'
export APP_SECURE_COOKIES=false
make admin
```

The mobile API does not need to be running for the admin panel to work; both
processes access PostgreSQL independently.

## Run Entirely in Docker

Run these commands from the backend root. This starts PostgreSQL and the admin
panel in Docker. The migration command still runs on the host because the
application image deliberately contains only the API and admin binaries.

1. Create `.env` if it does not already exist. Set a stable admin session
   secret and, only for an empty `admin_users` table, bootstrap credentials.

   ```bash
   cp .env.example .env
   ```

   Add or replace these values in `.env`:

   ```dotenv
   APP_SECURE_COOKIES=false
   APP_ADMIN_SESSION_SECRET=replace-with-a-long-random-value
   APP_ADMIN_BOOTSTRAP_EMAIL=admin@example.com
   APP_ADMIN_BOOTSTRAP_PASSWORD=ChangeThisAdminPassword2026
   ```

2. Start PostgreSQL and apply every migration. The command below uses `5433`;
   replace it with the `POSTGRES_HOST_PORT` value in `.env` (`5432` is the
   default).

   ```bash
   docker compose --env-file .env -f deploy/docker-compose.yml up -d postgres
   export DATABASE_URL='postgres://azmoon_saz:azmoon_saz@localhost:5433/azmoon_saz?sslmode=disable'
   make migrate-up
   ```

3. Build and start the admin container.

   ```bash
   make docker-admin
   ```

4. Open [http://localhost:8081](http://localhost:8081) and complete the first
   sign-in and TOTP enrollment.

`make docker-admin` keeps the container logs attached to your terminal. Press
`Ctrl+C` to stop it. To run it in the background, use:

```bash
docker compose --env-file .env -f deploy/docker-compose.yml --profile admin up -d --build admin
```

The admin is in its own Compose profile, so the existing `make docker-up` API
workflow does not start it accidentally.

## Grant a Standard Subscription

Sign in as a `super_admin`, open **Subscriptions**, then select **Grant
standard subscription**. Choose an active organizer by name and email, then
confirm.

For an organizer-specific view, open **Accounts**, use the row action menu for
an organizer, and select **Organizer profile**. The profile shows the account,
current subscription state and limits, and total exams. Select **Grant standard
subscription** there to renew or replace the subscription after a confirmation.
This action is shown only for organizer accounts and only to super admins.

The panel creates or atomically replaces that organizer's subscription with:

- active status, starting immediately and ending after 365 days;
- 10 active exams;
- 1,000 main participants per exam;
- 10 publications; and
- 1 GiB of storage.

There is no raw `New` subscription form: organizers, limits, dates, and status
are never entered manually. The grant is recorded in `audit_events`.

## Access Model

- `super_admin` can provision/deactivate staff accounts, change mobile-account
  display names or active state, and grant/update subscriptions.
- `admin` can sign in and inspect the panel, but cannot alter those resources.
- Accounts, exams, attempts, result releases, and audit events are read-only
  unless an explicit audited workflow exists.
- Existing organizer and student accounts cannot sign in to this panel.

Subscription and account changes write an `audit_events` record with staff
identity in the event metadata. The staff user is intentionally not stored in
`actor_id`, because that column correctly references only public accounts.
