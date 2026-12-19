---
service: template
id: TPL
port: 8081
db: yes
covers: [services/template/**]
---
# template

## Purpose
The skeleton of a service with a database: configuration, HTTP server, health check, migrations, Dockerfiles, hot reload.
It is not deployed for its own sake. To create a service, follow `Creating a service` in [AGENTS.md](../../AGENTS.md#creating-a-service).

## Boundaries
- Owns: nothing; the database holds a placeholder migration only.
- Does not know any other service.

## Interfaces
- Published through the gateway: none.
- Internal (`/internal/v1/*`): none.
- `GET /healthz` in `internal/api/api.go`: see [../../docs/shared.md](../../docs/shared.md#service-startup-and-health).

## Dependencies
- Calls: none.
- Called by: none.

## Invariants
- none

## Failure behavior
- Database unavailable at start -> the service does not start.
- Database unavailable later -> `/healthz` answers `503`.
- `APP_ENV=prod` with `CHANGE_ME` in a secret variable -> the service does not start.

## Code map
- `cmd/template/main.go`: wiring, migrations at startup, the `healthcheck` argument.
- `internal/api/api.go`: routes.
- `internal/service/service.go`: business logic.
- `internal/repo/repo.go`, `internal/repo/db.go`: queries, pool, migrations.
- `internal/migrations/0001_init.sql`: placeholder migration.
- `internal/config/config.go`: configuration.
- `internal/platform/*`: copied shared code, see [../../docs/shared.md](../../docs/shared.md#copied-code).

## Topics
- none
