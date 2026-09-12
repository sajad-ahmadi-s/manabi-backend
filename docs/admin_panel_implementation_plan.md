# Azmoon Saz Internal Admin Panel — Implementation Plan

## Goal

Add a QOR5-powered staff-only web administration application without changing
the public/mobile API or granting staff privileges to organizer/student accounts.

## Design Decisions

1. Run the panel as `cmd/admin` on its own listener (default `:8081`).
2. Keep staff identities in `admin_users`; do not extend `accounts.role`.
3. Use QOR5 for the browser UI and a GORM connection only inside the admin
   process. The API remains on its existing pgx repository implementation.
4. Manage schema exclusively through SQL migrations. QOR5/GORM auto-migration
   is deliberately disabled.
5. Require an explicit initial staff email/password only when the staff table
   is empty. Production must use a distinct strong session-signing secret.
6. Expose sensitive operational data read-only by default. Use explicit,
   audited handlers for the small set of permitted mutations.

## Project Structure

```text
cmd/
├── api/                         # Existing mobile/public API process
└── admin/                       # New internal QOR5 web application
internal/
├── admin/
│   ├── application.go            # Database, QOR5, and HTTP wiring
│   ├── models.go                 # Admin and read-model mappings
│   ├── resources.go              # QOR5 resources and mutation policies
│   └── security.go               # Staff context, guard, and audit support
├── config/                       # Existing config plus admin-specific loader
└── ...
migrations/
└── 000008_admin_users.*.sql      # Staff login table and update trigger
```

## Implementation Phases

- [x] Validate QOR5 can mount on the standard library HTTP stack and select a
  separate staff identity boundary.
- [x] Add the staff schema and secure bootstrap/session configuration.
- [x] Build the `cmd/admin` process, QOR5 login, TOTP, lockout, and active
  staff guard.
- [x] Add read-only resources for accounts, exams, attempts, result releases,
  and audit history.
- [x] Add super-admin-only, audited controls for account status and
  subscriptions. No raw table delete is permitted.
- [x] Add an organizer profile view with its subscription state, plan limits,
  exam count, and a confirmed standard-subscription renewal action.
- [x] Replace the default visual treatment with a responsive Azmoon Saz theme
  and the complete QOR5 profile menu.
- [x] Document local launch, run formatting/static checks, tests, migration,
  and the authenticated smoke-test procedure.

## Deliberately Deferred

- [ ] Persian/RTL styling, per the current request.
- [ ] Result-release and descriptive-marking mutations: their public backend
  workflows are not yet implemented, so the panel must not bypass them with
  direct database writes.
- [ ] Staff-user self-service provisioning and password-reset email delivery.
- [x] Execute an authenticated smoke test with an isolated temporary database
  and discard its bootstrap credential with the database afterward.
