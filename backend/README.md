# backend

Go rewrite scaffold for the desktop backend.

Current status:

- `config` parity: aligned with Python env vars and `data/` / `config/` layout.
- `sqlite` parity: points at the same SQLite database file used by the Python backend.
- `system bootstrap`: runtime directory creation, schema bootstrap, default role/user seeding.
- `health` route: `GET /health`
- `auth` routes:
  - `GET /api/v1/auth/bootstrap-status`
  - `POST /api/v1/auth/bootstrap-admin`
  - `POST /api/v1/auth/login`
  - `POST /api/v1/auth/register`
  - `POST /api/v1/auth/change-password`
- `audit` route:
  - `GET /api/v1/audit-logs`
- `archive rules` route:
  - `GET /api/v1/archive-rules`
- `projects` routes:
  - `GET /api/v1/projects`
  - `POST /api/v1/projects`
  - `GET /api/v1/projects/{project_id}`
  - `GET /api/v1/projects/{project_id}/stages`
  - `GET /api/v1/projects/{project_id}/files/{file_id}/download`

Not yet ported:

- archive workflows
- duplicate task pipeline
- file upload / parsing / report generation

Known issue on the current macOS host:

- `go build` succeeds
- produced binary cannot start because the installed local Go 1.18 toolchain emits a Mach-O rejected by `dyld` (`missing LC_UUID`)
- continue after upgrading Go on the build host
